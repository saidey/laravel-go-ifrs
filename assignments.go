package ifrs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math/big"

	"go.laravel.com/db"
)

type journalHeader struct {
	ID             int64   `db:"id"`
	EntityID       int64   `db:"entity_id"`
	Type           *string `db:"type"`
	MainAccountID  *int64  `db:"main_account_id"`
	CurrencyID     *int64  `db:"currency_id"`
	ExchangeRateID *int64  `db:"exchange_rate_id"`
}

type journalEntryRow struct {
	AccountID     int64   `db:"account_id"`
	Debit         Amount  `db:"debit"`
	Credit        Amount  `db:"credit"`
	ForeignDebit  *Amount `db:"foreign_debit"`
	ForeignCredit *Amount `db:"foreign_credit"`
}

type journalAssignmentInfo struct {
	ID                  int64
	Type                TransactionType
	MainAccountID       int64
	Credited            bool
	Amount              Amount
	LocalAmount         Amount
	Compound            bool
	CurrencyID          *int64
	CurrencyCode        string
	IsReportingCurrency bool
	Rate                Rate
}

func (l *Ledger) loadJournalForAssignment(tx context.Context, entity Entity, journalID int64) (journalAssignmentInfo, error) {
	var header journalHeader
	err := l.scope("ifrs_journals").WhereEq("id", journalID).
		Select("id", "entity_id", "type", "main_account_id", "currency_id", "exchange_rate_id").FirstInto(tx, &header)
	if errors.Is(err, sql.ErrNoRows) {
		return journalAssignmentInfo{}, ErrNotFound
	}
	if err != nil {
		return journalAssignmentInfo{}, err
	}

	var entries []journalEntryRow
	err = l.scope("ifrs_entries").WhereEq("journal_id", journalID).
		Select("account_id", "debit", "credit", "foreign_debit", "foreign_credit").GetInto(tx, &entries)
	if err != nil {
		return journalAssignmentInfo{}, err
	}
	if len(entries) == 0 {
		return journalAssignmentInfo{}, ErrUnpostedAssignment
	}

	info := journalAssignmentInfo{
		ID:                  header.ID,
		CurrencyCode:        entity.Currency,
		IsReportingCurrency: true,
		Rate:                reportingCurrencyRate,
	}
	if header.CurrencyID != nil {
		var currency Currency
		err := l.scope("ifrs_currencies").WhereEq("id", *header.CurrencyID).FirstInto(tx, &currency)
		if errors.Is(err, sql.ErrNoRows) {
			return journalAssignmentInfo{}, ErrIntegrity
		}
		if err != nil {
			return journalAssignmentInfo{}, err
		}
		cid := currency.ID
		info.CurrencyID = &cid
		info.CurrencyCode = currency.Code
		info.IsReportingCurrency = currency.Code == entity.Currency
		if header.ExchangeRateID != nil {
			var er ExchangeRate
			err := l.scope("ifrs_exchange_rates").WhereEq("id", *header.ExchangeRateID).FirstInto(tx, &er)
			if errors.Is(err, sql.ErrNoRows) {
				return journalAssignmentInfo{}, ErrIntegrity
			}
			if err != nil {
				return journalAssignmentInfo{}, err
			}
			info.Rate = er.Rate
		} else if !info.IsReportingCurrency {
			return journalAssignmentInfo{}, ErrExchangeRateMissing
		}
	}

	if header.Type == nil || *header.Type == "" || header.MainAccountID == nil || *header.MainAccountID <= 0 {
		return info, nil
	}
	info.Type = TransactionType(*header.Type)
	info.MainAccountID = *header.MainAccountID

	type resolvedEntry struct {
		debit  Amount
		credit Amount
		local  Amount
	}
	var mainEntries []resolvedEntry
	for _, entry := range entries {
		if entry.Debit < 0 || entry.Credit < 0 || (entry.Debit == 0) == (entry.Credit == 0) {
			return journalAssignmentInfo{}, ErrIntegrity
		}
		d, c := entry.Debit, entry.Credit
		if entry.ForeignDebit != nil && entry.ForeignCredit != nil {
			fd, fc := *entry.ForeignDebit, *entry.ForeignCredit
			if fd < 0 || fc < 0 || (fd == 0) == (fc == 0) || (entry.Debit > 0) != (fd > 0) {
				return journalAssignmentInfo{}, ErrIntegrity
			}
			d, c = fd, fc
		}
		if entry.AccountID == info.MainAccountID {
			mainEntries = append(mainEntries, resolvedEntry{debit: d, credit: c, local: entry.Debit + entry.Credit})
		}
	}
	if len(mainEntries) == 0 {
		return journalAssignmentInfo{}, ErrUnpostedAssignment
	}
	if len(mainEntries) > 1 {
		info.Compound = true
		return info, nil
	}
	info.LocalAmount = mainEntries[0].local
	if mainEntries[0].debit > 0 {
		info.Amount = mainEntries[0].debit
		info.Credited = false
	} else {
		info.Amount = mainEntries[0].credit
		info.Credited = true
	}
	return info, nil
}

func (l *Ledger) sumAssignments(tx context.Context, column string, journalID int64) (Amount, error) {
	type amountRow struct {
		Amount Amount `db:"amount"`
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
		var err error
		total, err = total.Add(row.Amount)
		if err != nil {
			return 0, err
		}
	}
	return total, nil
}

// Assign allocates part or all of a clearing transaction (receipt, payment, credit/debit note,
// or journal entry) against a clearable transaction (invoice, bill, or journal entry) in their
// shared currency. When their exchange rates differ, it posts the realised forex gain or loss
// to ForexAccountID on req.Date in the entity's reporting currency.
func (l *Ledger) Assign(ctx context.Context, req AssignmentRequest) (Assignment, error) {
	if req.TransactionID <= 0 || req.ClearedID <= 0 || !dateValid(req.Date) || req.ForexAccountID < 0 {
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

		txn, err := l.loadJournalForAssignment(tx, entity, req.TransactionID)
		if err != nil {
			return err
		}
		cleared, err := l.loadJournalForAssignment(tx, entity, req.ClearedID)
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
		sameCurrency := (txn.IsReportingCurrency && cleared.IsReportingCurrency) ||
			(!txn.IsReportingCurrency && !cleared.IsReportingCurrency && txn.CurrencyID != nil && cleared.CurrencyID != nil && *txn.CurrencyID == *cleared.CurrencyID)
		if !sameCurrency {
			return ErrInvalidClearanceCurrency
		}
		if req.Currency != "" && req.Currency != txn.CurrencyCode {
			return ErrInvalidClearanceCurrency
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

		txnShare := cumulativeCarryingAmount(txn.LocalAmount, txn.Amount, assigned+req.Amount) - cumulativeCarryingAmount(txn.LocalAmount, txn.Amount, assigned)
		clearedShare := cumulativeCarryingAmount(cleared.LocalAmount, cleared.Amount, clearedSum+req.Amount) - cumulativeCarryingAmount(cleared.LocalAmount, cleared.Amount, clearedSum)
		forexDifference := txnShare - clearedShare
		if (txn.Rate != cleared.Rate || forexDifference != 0) && req.ForexAccountID == 0 {
			return ErrMissingForexAccount
		}
		var forexAccountValue any
		var forexAccountPtr *int64
		if req.ForexAccountID > 0 {
			exists, err := l.scope("ifrs_accounts").WhereEq("id", req.ForexAccountID).Exists(tx)
			if err != nil {
				return err
			}
			if !exists {
				return ErrNotFound
			}
			faID := req.ForexAccountID
			forexAccountValue = faID
			forexAccountPtr = &faID
		}

		id, err := db.Table("ifrs_assignments").InsertGetID(tx, db.Values{
			"entity_id":        l.entityID,
			"transaction_id":   txn.ID,
			"cleared_id":       cleared.ID,
			"cleared_type":     ClearedTransaction,
			"date":             req.Date,
			"amount":           req.Amount,
			"forex_account_id": forexAccountValue,
		})
		if err != nil {
			return err
		}
		if forexDifference != 0 {
			if err := l.postRealisedForex(tx, id, req.Date, forexDifference, txn, req.ForexAccountID); err != nil {
				return err
			}
		}
		assignment = Assignment{
			ID:             id,
			EntityID:       l.entityID,
			TransactionID:  txn.ID,
			ClearedID:      cleared.ID,
			ClearedType:    ClearedTransaction,
			Date:           req.Date,
			Amount:         req.Amount,
			ForexAccountID: forexAccountPtr,
		}
		return nil
	})
	if err != nil {
		return Assignment{}, err
	}
	return assignment, nil
}

// cumulativeCarryingAmount apportions the posted local amount cumulatively.
func cumulativeCarryingAmount(local, foreign, cleared Amount) Amount {
	if cleared >= foreign {
		return local
	}
	n := new(big.Int).Mul(big.NewInt(int64(local)), big.NewInt(int64(cleared)))
	n.Add(n, big.NewInt(int64(foreign)/2))
	n.Quo(n, big.NewInt(int64(foreign)))
	return Amount(n.Int64())
}

func (l *Ledger) postRealisedForex(tx context.Context, assignmentID int64, date string, difference Amount, txn journalAssignmentInfo, forexAccountID int64) error {
	forexAmount := difference
	if forexAmount < 0 {
		forexAmount = -forexAmount
	}

	period, err := l.periodForDate(tx, date)
	if err != nil {
		return err
	}
	if effectivePeriodStatus(period) == PeriodClosed {
		return ErrPeriodClosed
	}

	mainCredit := (txn.Credited && difference < 0) || (!txn.Credited && difference > 0)
	var mainDebit, mainCred, forexDebit, forexCred int64
	if mainCredit {
		mainCred = int64(forexAmount)
		forexDebit = int64(forexAmount)
	} else {
		mainDebit = int64(forexAmount)
		forexCred = int64(forexAmount)
	}

	journalID, err := db.Table("ifrs_journals").InsertGetID(tx, db.Values{
		"entity_id":   l.entityID,
		"period_id":   period.ID,
		"currency_id": txn.CurrencyID,
		"reference":   fmt.Sprintf("FX-ASSIGN-%d", assignmentID),
		"date":        date,
		"narration":   fmt.Sprintf("Realised forex on assignment %d", assignmentID),
	})
	if err != nil {
		return err
	}
	return db.Table("ifrs_entries").Insert(tx,
		db.Values{
			"entity_id":      l.entityID,
			"journal_id":     journalID,
			"account_id":     txn.MainAccountID,
			"debit":          mainDebit,
			"credit":         mainCred,
			"foreign_debit":  0,
			"foreign_credit": 0,
		},
		db.Values{
			"entity_id":      l.entityID,
			"journal_id":     journalID,
			"account_id":     forexAccountID,
			"debit":          forexDebit,
			"credit":         forexCred,
			"foreign_debit":  0,
			"foreign_credit": 0,
		},
	)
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
		entity, err := l.lock(tx)
		if err != nil {
			return err
		}
		info, err := l.loadJournalForAssignment(tx, entity, transactionID)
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
