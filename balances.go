package ifrs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.laravel.com/db"
)

func (t TransactionType) validForBalance() bool {
	switch t {
	case ClientInvoice, SupplierBill, JournalEntry:
		return true
	}
	return false
}

// CreateBalance records an opening balance for a balance-sheet account in the
// given reporting period, in the entity's reporting currency.
func (l *Ledger) CreateBalance(ctx context.Context, balance Balance) (Balance, error) {
	if balance.AccountID <= 0 || balance.PeriodID <= 0 {
		return Balance{}, ErrInvalid
	}
	if balance.Amount < 0 {
		return Balance{}, ErrNegativeAmount
	}
	if !balance.BalanceType.valid() {
		return Balance{}, ErrInvalidBalanceType
	}
	if balance.TransactionType == "" {
		balance.TransactionType = JournalEntry
	}
	if !balance.TransactionType.validForBalance() {
		return Balance{}, ErrInvalidBalanceTransaction
	}
	if balance.Date != "" && !dateValid(balance.Date) {
		return Balance{}, ErrInvalid
	}
	if balance.Reference != "" && (!utf8.ValidString(balance.Reference) || utf8.RuneCountInString(balance.Reference) > 100) {
		return Balance{}, ErrInvalid
	}

	var created Balance
	err := db.Transaction(ctx, func(tx context.Context) error {
		if _, err := l.lock(tx); err != nil {
			return err
		}
		var account Account
		err := l.scope("ifrs_accounts").WhereEq("id", balance.AccountID).FirstInto(tx, &account)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: account %d", ErrNotFound, balance.AccountID)
		}
		if err != nil {
			return err
		}
		if account.Type.isIncomeStatement() {
			return ErrInvalidAccountClassBalance
		}
		var period Period
		err = l.scope("ifrs_periods").WhereEq("id", balance.PeriodID).FirstInto(tx, &period)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: period %d", ErrNotFound, balance.PeriodID)
		}
		if err != nil {
			return err
		}
		if balance.Date == "" {
			balance.Date = period.Start
		} else if balance.Date > period.Start {
			return ErrInvalidBalanceDate
		}

		id, err := db.Table("ifrs_balances").InsertGetID(tx, db.Values{
			"entity_id":        l.entityID,
			"account_id":       balance.AccountID,
			"period_id":        balance.PeriodID,
			"transaction_type": string(balance.TransactionType),
			"date":             balance.Date,
			"reference":        balance.Reference,
			"balance_type":     string(balance.BalanceType),
			"amount":           int64(balance.Amount),
		})
		if err != nil {
			return err
		}
		created = balance
		created.ID = id
		created.EntityID = l.entityID
		return nil
	})
	if err != nil {
		return Balance{}, err
	}
	return created, nil
}

// OpeningBalance returns the net opening balance for accountID in the reporting
// period starting in year, in the entity's reporting currency. Debits are
// positive and credits are negative.
func (l *Ledger) OpeningBalance(ctx context.Context, accountID int64, year int) (Amount, error) {
	if accountID <= 0 || year < 1 || year > 9998 {
		return 0, ErrInvalid
	}
	var total Amount
	err := db.Transaction(ctx, func(tx context.Context) error {
		if _, err := l.lock(tx); err != nil {
			return err
		}
		if err := l.requireAccount(tx, accountID); err != nil {
			return err
		}
		period, err := l.periodForYear(tx, year)
		if err != nil {
			return err
		}
		balances, err := sumPeriodBalances(tx, l.entityID, period.ID, accountID)
		if err != nil {
			return err
		}
		total = balances[accountID]
		return nil
	})
	if err != nil {
		return 0, err
	}
	return total, nil
}

// CurrentBalance returns the net posted ledger movement for accountID over
// [from, to] (both inclusive), in the entity's reporting currency. Debits are
// positive and credits are negative.
func (l *Ledger) CurrentBalance(ctx context.Context, accountID int64, from, to string) (Amount, error) {
	if accountID <= 0 || !dateValid(from) || !dateValid(to) || from > to {
		return 0, ErrInvalid
	}
	var total Amount
	err := db.Transaction(ctx, func(tx context.Context) error {
		if _, err := l.lock(tx); err != nil {
			return err
		}
		if err := l.requireAccount(tx, accountID); err != nil {
			return err
		}
		balances, err := sumEntries(tx, l.entityID, from, to, accountID)
		if err != nil {
			return err
		}
		total = balances[accountID]
		return nil
	})
	if err != nil {
		return 0, err
	}
	return total, nil
}

// ClosingBalance returns the account's closing balance as of date (inclusive)
// within the reporting period covering date: OpeningBalance for that period
// plus CurrentBalance from the period start through date.
func (l *Ledger) ClosingBalance(ctx context.Context, accountID int64, date string) (Amount, error) {
	if accountID <= 0 || !dateValid(date) {
		return 0, ErrInvalid
	}
	var total Amount
	err := db.Transaction(ctx, func(tx context.Context) error {
		if _, err := l.lock(tx); err != nil {
			return err
		}
		if err := l.requireAccount(tx, accountID); err != nil {
			return err
		}
		period, err := l.periodForDate(tx, date)
		if err != nil {
			return err
		}
		opening, err := sumPeriodBalances(tx, l.entityID, period.ID, accountID)
		if err != nil {
			return err
		}
		current, err := sumEntries(tx, l.entityID, period.Start, date, accountID)
		if err != nil {
			return err
		}
		total, err = opening[accountID].Add(current[accountID])
		return err
	})
	if err != nil {
		return 0, err
	}
	return total, nil
}

func (l *Ledger) requireAccount(tx context.Context, accountID int64) error {
	exists, err := l.scope("ifrs_accounts").WhereEq("id", accountID).Exists(tx)
	if err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("%w: account %d", ErrNotFound, accountID)
	}
	return nil
}

func (l *Ledger) periodForDate(tx context.Context, date string) (Period, error) {
	var period Period
	err := l.scope("ifrs_periods").Where("start", "<=", date).Where("end", ">", date).FirstInto(tx, &period)
	if errors.Is(err, sql.ErrNoRows) {
		return Period{}, ErrPeriodMissing
	}
	return period, err
}

func (l *Ledger) periodForYear(tx context.Context, year int) (Period, error) {
	startFrom := fmt.Sprintf("%04d-01-01", year)
	startTo := fmt.Sprintf("%04d-01-01", year+1)
	var period Period
	err := l.scope("ifrs_periods").Where("start", ">=", startFrom).Where("start", "<", startTo).OrderBy("start").FirstInto(tx, &period)
	if errors.Is(err, sql.ErrNoRows) {
		return Period{}, ErrPeriodMissing
	}
	return period, err
}

func sumPeriodBalances(tx context.Context, entityID, periodID, accountID int64) (map[int64]Amount, error) {
	q := db.Table("ifrs_balances").WhereEq("entity_id", entityID).WhereEq("period_id", periodID)
	if accountID > 0 {
		q = q.WhereEq("account_id", accountID)
	}
	var rows []Balance
	if err := q.Select("account_id", "balance_type", "amount").OrderBy("id").GetInto(tx, &rows); err != nil {
		return nil, err
	}
	balances := make(map[int64]Amount)
	for _, row := range rows {
		if !row.BalanceType.valid() || row.Amount < 0 {
			return nil, ErrIntegrity
		}
		signed := row.Amount
		if row.BalanceType == BalanceCredit {
			if row.Amount == Amount(math.MinInt64) {
				return nil, ErrOverflow
			}
			signed = -row.Amount
		}
		sum, err := balances[row.AccountID].Add(signed)
		if err != nil {
			return nil, err
		}
		balances[row.AccountID] = sum
	}
	return balances, nil
}

type entrySumRow struct {
	AccountID int64  `db:"account_id"`
	Debit     string `db:"debit"`
	Credit    string `db:"credit"`
}

func parseAggregatedAmount(s string) (Amount, error) {
	if strings.ContainsAny(s, ".eE") {
		return 0, ErrOverflow
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		if errors.Is(err, strconv.ErrRange) {
			return 0, ErrOverflow
		}
		return 0, fmt.Errorf("%w: %v", ErrIntegrity, err)
	}
	return Amount(v), nil
}

func sumEntries(tx context.Context, entityID int64, from, to string, accountID int64) (map[int64]Amount, error) {
	q := db.Table("ifrs_entries as e").Join("ifrs_journals as j", "e.journal_id", "=", "j.id").
		WhereEq("e.entity_id", entityID).WhereEq("j.entity_id", entityID)
	if accountID > 0 {
		q = q.WhereEq("e.account_id", accountID)
	}
	if from != "" {
		q = q.Where("j.date", ">=", from)
	}
	var rows []entrySumRow
	err := q.Where("j.date", "<=", to).
		Select("e.account_id").
		SelectRaw("COALESCE(SUM(e.debit), 0) AS debit, COALESCE(SUM(e.credit), 0) AS credit").
		GroupBy("e.account_id").
		GetInto(tx, &rows)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "integer overflow") {
			return nil, ErrOverflow
		}
		return nil, err
	}
	balances := make(map[int64]Amount, len(rows))
	for _, row := range rows {
		debit, err := parseAggregatedAmount(row.Debit)
		if err != nil {
			return nil, err
		}
		credit, err := parseAggregatedAmount(row.Credit)
		if err != nil {
			return nil, err
		}
		if debit < 0 || credit < 0 {
			return nil, ErrIntegrity
		}
		negCredit, err := negateAmount(credit)
		if err != nil {
			return nil, err
		}
		net, err := debit.Add(negCredit)
		if err != nil {
			return nil, err
		}
		balances[row.AccountID] = net
	}
	return balances, nil
}

func addBalances(dst, src map[int64]Amount) error {
	for accountID, amount := range src {
		sum, err := dst[accountID].Add(amount)
		if err != nil {
			return err
		}
		dst[accountID] = sum
	}
	return nil
}
