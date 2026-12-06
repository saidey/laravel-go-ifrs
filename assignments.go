package ifrs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"go.laravel.com/db"
	"go.laravel.com/numeric"
)

type journalHeader struct {
	ID            int64   `db:"id"`
	EntityID      int64   `db:"entity_id"`
	Type          *string `db:"type"`
	MainAccountID *int64  `db:"main_account_id"`
}

type journalEntryRow struct {
	AccountID int64  `db:"account_id"`
	Debit     Amount `db:"debit"`
	Credit    Amount `db:"credit"`
}

type journalAssignmentInfo struct {
	ID            int64
	Type          TransactionType
	MainAccountID int64
	Credited      bool
	Amount        Amount
	Compound      bool
}

func (l *Ledger) loadJournalForAssignment(tx context.Context, journalID int64) (journalAssignmentInfo, error) {
	var header journalHeader
	err := l.scope("ifrs_journals").WhereEq("id", journalID).
		Select("id", "entity_id", "type", "main_account_id").FirstInto(tx, &header)
	if errors.Is(err, sql.ErrNoRows) {
		return journalAssignmentInfo{}, ErrNotFound
	}
	if err != nil {
		return journalAssignmentInfo{}, err
	}

	var entries []journalEntryRow
	err = l.scope("ifrs_entries").WhereEq("journal_id", journalID).
		Select("account_id", "debit", "credit").GetInto(tx, &entries)
	if err != nil {
		return journalAssignmentInfo{}, err
	}
	if len(entries) == 0 {
		return journalAssignmentInfo{}, ErrUnpostedAssignment
	}

	info := journalAssignmentInfo{ID: header.ID}
	if header.Type == nil || *header.Type == "" || header.MainAccountID == nil || *header.MainAccountID <= 0 {
		return info, nil
	}
	info.Type = TransactionType(*header.Type)
	info.MainAccountID = *header.MainAccountID

	var mainEntries []journalEntryRow
	for _, entry := range entries {
		if entry.Debit < 0 || entry.Credit < 0 || (entry.Debit == 0) == (entry.Credit == 0) {
			return journalAssignmentInfo{}, ErrIntegrity
		}
		if entry.AccountID == info.MainAccountID {
			mainEntries = append(mainEntries, entry)
		}
	}
	if len(mainEntries) == 0 {
		return journalAssignmentInfo{}, ErrUnpostedAssignment
	}
	if len(mainEntries) > 1 {
		info.Compound = true
		return info, nil
	}
	if mainEntries[0].Debit > 0 {
		info.Amount = mainEntries[0].Debit
		info.Credited = false
	} else {
		info.Amount = mainEntries[0].Credit
		info.Credited = true
	}
	return info, nil
}

func (l *Ledger) sumAssignments(tx context.Context, column string, journalID int64) (Amount, error) {
	type amountRow struct {
		Amount numeric.Decimal `db:"amount"`
	}
	query := l.scope("ifrs_assignments").WhereEq(column, journalID)
	if column == "cleared_id" {
		query = query.WhereEq("cleared_type", ClearedTransaction)
	}
	var rows []amountRow
	if err := query.Select("amount").GetInto(tx, &rows); err != nil {
		return 0, err
	}
	var total Amount
	for _, row := range rows {
		amt, err := ParseAmount(row.Amount.String())
		if err != nil {
			return 0, fmt.Errorf("%w: %v", ErrIntegrity, err)
		}
		total, err = total.Add(amt)
		if err != nil {
			return 0, err
		}
	}
	return total, nil
}

// Assign allocates part or all of a clearing transaction (receipt, payment, credit/debit note,
// or journal entry) against a clearable transaction (invoice, bill, or journal entry) in the
// entity's reporting currency. Realized FX is not supported in this slice.
func (l *Ledger) Assign(ctx context.Context, req AssignmentRequest) (Assignment, error) {
	if req.TransactionID <= 0 || req.ClearedID <= 0 || !dateValid(req.Date) {
		return Assignment{}, ErrInvalid
	}
	if req.Amount < 0 {
		return Assignment{}, ErrNegativeAmount
	}
	if req.Amount == 0 {
		return Assignment{}, ErrInvalid
	}
	if req.ClearedType != "" && req.ClearedType != ClearedTransaction {
		return Assignment{}, ErrUnclearableTransaction
	}
	if req.TransactionID == req.ClearedID {
		return Assignment{}, ErrSelfClearance
	}

	var assignment Assignment
	err := db.Transaction(ctx, func(tx context.Context) error {
		entity, err := l.lock(tx)
		if err != nil {
			return err
		}
		if req.Currency != "" && req.Currency != entity.Currency {
			return ErrInvalidClearanceCurrency
		}

		txn, err := l.loadJournalForAssignment(tx, req.TransactionID)
		if err != nil {
			return err
		}
		cleared, err := l.loadJournalForAssignment(tx, req.ClearedID)
		if err != nil {
			return err
		}

		if !txn.Type.assignable() {
			return ErrUnassignableTransaction
		}
		if !cleared.Type.clearable() {
			return ErrUnclearableTransaction
		}
		if txn.Compound || cleared.Compound {
			return ErrInvalidTransaction
		}
		if txn.MainAccountID != cleared.MainAccountID {
			return ErrInvalidClearanceAccount
		}
		if txn.Credited == cleared.Credited {
			return ErrInvalidClearanceEntry
		}

		clearedHasAssignments, err := l.scope("ifrs_assignments").WhereEq("transaction_id", cleared.ID).Exists(tx)
		if err != nil {
			return err
		}
		if clearedHasAssignments {
			return ErrMixedAssignment
		}
		txnHasClearances, err := l.scope("ifrs_assignments").WhereEq("cleared_id", txn.ID).WhereEq("cleared_type", ClearedTransaction).Exists(tx)
		if err != nil {
			return err
		}
		if txnHasClearances {
			return ErrMixedAssignment
		}

		assigned, err := l.sumAssignments(tx, "transaction_id", txn.ID)
		if err != nil {
			return err
		}
		if txn.Amount-assigned < req.Amount {
			return ErrInsufficientBalance
		}

		clearedSum, err := l.sumAssignments(tx, "cleared_id", cleared.ID)
		if err != nil {
			return err
		}
		if cleared.Amount-clearedSum < req.Amount {
			return ErrOverClearance
		}

		decimalAmount, err := numeric.Parse(req.Amount.String())
		if err != nil {
			return err
		}
		id, err := db.Table("ifrs_assignments").InsertGetID(tx, db.Values{
			"entity_id":      l.entityID,
			"transaction_id": txn.ID,
			"cleared_id":     cleared.ID,
			"cleared_type":   ClearedTransaction,
			"date":           req.Date,
			"amount":         decimalAmount,
		})
		if err != nil {
			return err
		}
		assignment = Assignment{
			ID:            id,
			EntityID:      l.entityID,
			TransactionID: txn.ID,
			ClearedID:     cleared.ID,
			ClearedType:   ClearedTransaction,
			Date:          req.Date,
			Amount:        req.Amount,
		}
		return nil
	})
	if err != nil {
		return Assignment{}, err
	}
	return assignment, nil
}

// ClearedAmount returns the total amount cleared on transactionID by assignments.
func (l *Ledger) ClearedAmount(ctx context.Context, transactionID int64) (Amount, error) {
	if transactionID <= 0 {
		return 0, ErrInvalid
	}
	var total Amount
	err := db.Transaction(ctx, func(tx context.Context) error {
		if _, err := l.lock(tx); err != nil {
			return err
		}
		exists, err := l.scope("ifrs_journals").WhereEq("id", transactionID).Exists(tx)
		if err != nil {
			return err
		}
		if !exists {
			return ErrNotFound
		}
		total, err = l.sumAssignments(tx, "cleared_id", transactionID)
		return err
	})
	if err != nil {
		return 0, err
	}
	return total, nil
}

// Outstanding returns the remaining uncleared amount (for clearable transactions)
// or remaining assignable balance (for clearing transactions).
func (l *Ledger) Outstanding(ctx context.Context, transactionID int64) (Amount, error) {
	if transactionID <= 0 {
		return 0, ErrInvalid
	}
	var outstanding Amount
	err := db.Transaction(ctx, func(tx context.Context) error {
		if _, err := l.lock(tx); err != nil {
			return err
		}
		info, err := l.loadJournalForAssignment(tx, transactionID)
		if err != nil {
			return err
		}
		if info.Compound {
			return ErrInvalidTransaction
		}
		assigned, err := l.sumAssignments(tx, "transaction_id", transactionID)
		if err != nil {
			return err
		}
		cleared, err := l.sumAssignments(tx, "cleared_id", transactionID)
		if err != nil {
			return err
		}
		outstanding = info.Amount - assigned - cleared
		return nil
	})
	if err != nil {
		return 0, err
	}
	return outstanding, nil
}
