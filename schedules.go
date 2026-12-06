package ifrs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

// ErrInvalidAccountType is returned when an account or account type is not
// supported by a schedule report (only RECEIVABLE and PAYABLE are valid).
var ErrInvalidAccountType = errors.New("ifrs: schedule account type must be RECEIVABLE or PAYABLE")

// ScheduleItemSource identifies whether an AccountScheduleItem originates from
// a posted journal or a period opening balance.
type ScheduleItemSource string

const (
	ScheduleSourceTransaction ScheduleItemSource = "transaction"
	ScheduleSourceBalance     ScheduleItemSource = "balance"
)

// AccountScheduleItem represents an outstanding clearable transaction or
// opening balance on a receivable or payable account as of AsAt.
type AccountScheduleItem struct {
	Source          ScheduleItemSource `json:"source"`
	ID              int64              `json:"id"`
	TransactionType TransactionType    `json:"transaction_type"`
	Date            string             `json:"date"`
	Reference       string             `json:"reference"`
	Narration       string             `json:"narration,omitempty"`
	OriginalAmount  Amount             `json:"original_amount"`
	ClearedAmount   Amount             `json:"cleared_amount"`
	UnclearedAmount Amount             `json:"uncleared_amount"`
	Age             int                `json:"age"`
}

// AccountScheduleBalances holds aggregate totals and average age for an AccountSchedule.
type AccountScheduleBalances struct {
	OriginalAmount  Amount `json:"original_amount"`
	AmountCleared   Amount `json:"amount_cleared"`
	UnclearedAmount Amount `json:"uncleared_amount"`
	TotalAge        int    `json:"total_age"`
	AverageAge      int    `json:"average_age"`
}

// AccountSchedule lists outstanding transactions and opening balances for a
// receivable or payable account as of AsAt in the entity's reporting currency.
type AccountSchedule struct {
	EntityID     int64                   `json:"entity_id"`
	Currency     string                  `json:"currency"`
	Account      Account                 `json:"account"`
	AsAt         string                  `json:"as_at"`
	Balances     AccountScheduleBalances `json:"balances"`
	Transactions []AccountScheduleItem   `json:"transactions"`
}

// AgingBracket defines an age bucket for AgingSchedule.
// UpperBound is an exclusive upper bound in days (age < *UpperBound).
// A nil UpperBound matches all remaining ages (the final catch-all bucket).
type AgingBracket struct {
	Name       string `json:"name"`
	UpperBound *int   `json:"upper_bound"`
}

// AgingAccount holds an account with non-zero outstanding balances and its
// bucketed amounts.
type AgingAccount struct {
	Account  Account           `json:"account"`
	Balances map[string]Amount `json:"balances"`
	Total    Amount            `json:"total"`
}

// AgingSchedule summarizes outstanding balances by age bracket for all accounts
// of AccountType (RECEIVABLE or PAYABLE) as of AsAt in the entity's reporting currency.
type AgingSchedule struct {
	EntityID    int64             `json:"entity_id"`
	Currency    string            `json:"currency"`
	AccountType AccountType       `json:"account_type"`
	AsAt        string            `json:"as_at"`
	Brackets    []AgingBracket    `json:"brackets"`
	Accounts    []AgingAccount    `json:"accounts"`
	Balances    map[string]Amount `json:"balances"`
	Total       Amount            `json:"total"`
}

// DefaultAgingBrackets returns a fresh copy of the default Eloquent IFRS
// aging schedule brackets.
func DefaultAgingBrackets() []AgingBracket {
	b30 := 30
	b90 := 90
	b180 := 180
	b270 := 270
	b365 := 365
	return []AgingBracket{
		{Name: "current", UpperBound: &b30},
		{Name: "31 - 90 days", UpperBound: &b90},
		{Name: "91 - 180 days", UpperBound: &b180},
		{Name: "181 - 270 days", UpperBound: &b270},
		{Name: "271 - 365 days", UpperBound: &b365},
		{Name: "365+ (bad debts)", UpperBound: nil},
	}
}

func validateScheduleAccountType(t AccountType) error {
	if t != Receivable && t != Payable {
		return ErrInvalidAccountType
	}
	return nil
}

func scheduleSideParams(t AccountType) (entryCol string, txnTypes []TransactionType, balSide BalanceType) {
	if t == Receivable {
		return "debit", []TransactionType{ClientInvoice, JournalEntry}, BalanceDebit
	}
	return "credit", []TransactionType{SupplierBill, JournalEntry}, BalanceCredit
}

func normalizeAgingBrackets(brackets []AgingBracket) ([]AgingBracket, error) {
	if len(brackets) == 0 {
		return DefaultAgingBrackets(), nil
	}
	out := make([]AgingBracket, len(brackets))
	seen := make(map[string]struct{}, len(brackets))
	prevBound := 0
	for i, b := range brackets {
		if b.Name == "" {
			return nil, ErrInvalid
		}
		if _, dup := seen[b.Name]; dup {
			return nil, ErrInvalid
		}
		seen[b.Name] = struct{}{}

		isLast := i == len(brackets)-1
		if !isLast {
			if b.UpperBound == nil || *b.UpperBound <= prevBound {
				return nil, ErrInvalid
			}
			v := *b.UpperBound
			prevBound = v
			out[i] = AgingBracket{Name: b.Name, UpperBound: &v}
		} else {
			if b.UpperBound != nil {
				if *b.UpperBound <= prevBound {
					return nil, ErrInvalid
				}
				v := *b.UpperBound
				out[i] = AgingBracket{Name: b.Name, UpperBound: &v}
			} else {
				out[i] = AgingBracket{Name: b.Name, UpperBound: nil}
			}
		}
	}
	return out, nil
}

func matchAgingBracket(age int, brackets []AgingBracket) string {
	for i, b := range brackets {
		if i == len(brackets)-1 || b.UpperBound == nil {
			return b.Name
		}
		if age < *b.UpperBound {
			return b.Name
		}
	}
	return brackets[len(brackets)-1].Name
}

func calendarAgeDays(itemDate, asAt string) (int, error) {
	from, err := time.Parse(time.DateOnly, itemDate)
	if err != nil {
		return 0, fmt.Errorf("%w: invalid date %q", ErrIntegrity, itemDate)
	}
	to, err := time.Parse(time.DateOnly, asAt)
	if err != nil {
		return 0, fmt.Errorf("%w: invalid date %q", ErrInvalid, asAt)
	}
	if from.After(to) {
		return 0, fmt.Errorf("%w: item date %s after asAt %s", ErrIntegrity, itemDate, asAt)
	}
	return int(to.Sub(from).Hours() / 24), nil
}

func (l *Ledger) clearedByTransactionSubquery(asAt, periodStart string, accountType AccountType, accountID int64) *db.Query {
	q := db.Table("ifrs_assignments as assignment").
		JoinOn("ifrs_journals as cleared", func(q *db.Query) *db.Query {
			return q.WhereColumn("cleared.id", "=", "assignment.cleared_id").WhereColumn("cleared.entity_id", "=", "assignment.entity_id")
		}).
		JoinOn("ifrs_accounts as account", func(q *db.Query) *db.Query {
			return q.WhereColumn("account.id", "=", "cleared.main_account_id").WhereColumn("account.entity_id", "=", "cleared.entity_id").WhereEq("account.type", string(accountType))
		}).
		Select("assignment.cleared_id").SelectRaw("SUM(assignment.amount) AS cleared_amount").
		WhereEq("assignment.entity_id", l.entityID).WhereEq("assignment.cleared_type", ClearedTransaction).
		Where("assignment.date", "<=", asAt).Where("cleared.date", ">=", periodStart).Where("cleared.date", "<=", asAt).
		GroupBy("assignment.cleared_id")
	if accountID > 0 {
		q = q.WhereEq("cleared.main_account_id", accountID)
	}
	return q
}

type scheduleCarrying struct {
	original Amount
	foreign  Amount
}

func (l *Ledger) scheduleClearances(tx context.Context, asAt string, carrying map[int64]scheduleCarrying, ids []int64) (map[int64]Amount, error) {
	type clearanceRow struct {
		ID     int64  `db:"cleared_id"`
		Date   string `db:"date"`
		Amount Amount `db:"amount"`
	}
	query := db.Table("ifrs_assignments").WhereEq("entity_id", l.entityID).
		WhereEq("cleared_type", ClearedTransaction).WhereIn("cleared_id", ids).
		Select("cleared_id", "date", "amount").OrderBy("cleared_id").OrderBy("id")
	allocated := make(map[int64]Amount)
	var lastID int64
	var cumulative Amount
	for row, err := range query.Cursor[clearanceRow](tx) {
		if err != nil {
			return nil, err
		}
		if row.ID != lastID {
			lastID, cumulative = row.ID, 0
		}
		amounts := carrying[row.ID]
		before := cumulativeCarryingAmount(amounts.original, amounts.foreign, cumulative)
		cumulative += row.Amount
		if row.Date <= asAt {
			allocated[row.ID] += cumulativeCarryingAmount(amounts.original, amounts.foreign, cumulative) - before
		}
	}
	return allocated, nil
}

// AccountSchedule returns the outstanding clearable transactions and opening
// balances for accountID as of asAt (inclusive) in the entity's reporting
// currency. Only RECEIVABLE and PAYABLE accounts are supported.
func (l *Ledger) AccountSchedule(ctx context.Context, accountID int64, asAt string) (AccountSchedule, error) {
	if accountID <= 0 || !dateValid(asAt) {
		return AccountSchedule{}, ErrInvalid
	}

	report := AccountSchedule{
		EntityID:     l.entityID,
		AsAt:         asAt,
		Transactions: []AccountScheduleItem{},
	}

	err := db.Transaction(ctx, func(tx context.Context) error {
		entity, err := l.lock(tx)
		if err != nil {
			return err
		}
		report.Currency = entity.Currency

		var account Account
		err = l.scope("ifrs_accounts").WhereEq("id", accountID).FirstInto(tx, &account)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if err := validateScheduleAccountType(account.Type); err != nil {
			return err
		}
		report.Account = account

		period, err := l.periodForDate(tx, asAt)
		if err != nil {
			return err
		}

		entryCol, txnTypes, balSide := scheduleSideParams(account.Type)

		type balanceRow struct {
			ID              int64  `db:"id"`
			TransactionType string `db:"transaction_type"`
			Date            string `db:"date"`
			Reference       string `db:"reference"`
			Amount          Amount `db:"amount"`
		}
		var balRows []balanceRow
		err = db.Table("ifrs_balances").
			WhereEq("entity_id", l.entityID).
			WhereEq("account_id", account.ID).
			WhereEq("period_id", period.ID).
			WhereEq("balance_type", string(balSide)).
			Where("amount", ">", 0).
			Select("id", "transaction_type", "date", "reference", "amount").
			OrderBy("date").
			OrderBy("id").
			GetInto(tx, &balRows)
		if err != nil {
			return err
		}

		for _, row := range balRows {
			age, err := calendarAgeDays(row.Date, asAt)
			if err != nil {
				return err
			}
			item := AccountScheduleItem{
				Source:          ScheduleSourceBalance,
				ID:              row.ID,
				TransactionType: TransactionType(row.TransactionType),
				Date:            row.Date,
				Reference:       row.Reference,
				OriginalAmount:  row.Amount,
				ClearedAmount:   0,
				UnclearedAmount: row.Amount,
				Age:             age,
			}
			if err := addScheduleItem(&report, item); err != nil {
				return err
			}
		}

		type txnRow struct {
			ID              int64  `db:"id"`
			TransactionType string `db:"type"`
			Date            string `db:"date"`
			Reference       string `db:"reference"`
			Narration       string `db:"narration"`
			OriginalAmount  Amount `db:"original_amount"`
			ClearedAmount   Amount `db:"cleared_amount"`
			ForeignAmount   Amount `db:"foreign_amount"`
			Rate            Rate   `db:"rate"`
		}

		typeStrs := make([]string, len(txnTypes))
		for i, t := range txnTypes {
			typeStrs[i] = string(t)
		}

		hasClosing, err := schema.HasTable(tx, "ifrs_closing_transactions")
		if err != nil {
			return err
		}
		clearedSub := l.clearedByTransactionSubquery(asAt, period.Start, account.Type, account.ID)
		var txnRows []txnRow
		query := db.Table("ifrs_journals as j").
			JoinOn("ifrs_entries as e", func(q *db.Query) *db.Query {
				return q.WhereColumn("e.journal_id", "=", "j.id").
					WhereColumn("e.entity_id", "=", "j.entity_id").
					WhereEq("e.account_id", account.ID).
					WhereNull("e.deleted_at")
			}).
			LeftJoinSub(clearedSub, "a", "a.cleared_id", "=", "j.id").
			LeftJoin("ifrs_exchange_rates as er", "er.id", "=", "j.exchange_rate_id").
			WhereEq("j.entity_id", l.entityID).
			WhereNull("j.deleted_at").
			WhereEq("j.main_account_id", account.ID).
			WhereIn("j.type", typeStrs).
			Where("j.date", ">=", period.Start).
			Where("j.date", "<=", asAt).
			Where("e."+entryCol, ">", 0).
			WhereRaw("COALESCE(e.foreign_"+entryCol+", e."+entryCol+") > COALESCE(a.cleared_amount, 0)").
			Select("j.id", "j.type", "j.date", "j.reference", "j.narration").
			SelectRaw("e." + entryCol + " AS original_amount").
			SelectRaw("COALESCE(a.cleared_amount, 0) AS cleared_amount").
			SelectRaw("COALESCE(e.foreign_" + entryCol + ", e." + entryCol + ") AS foreign_amount").
			SelectRaw("COALESCE(er.rate, 100000000) AS rate").
			OrderBy("j.date").
			OrderBy("j.id")
		if hasClosing {
			query = query.WhereRaw("NOT EXISTS (SELECT 1 FROM ifrs_closing_transactions ct WHERE ct.entity_id = j.entity_id AND ct.transaction_id = j.id)")
		}
		err = query.GetInto(tx, &txnRows)
		if err != nil {
			return err
		}

		allocated := make(map[int64]Amount)
		for start := 0; start < len(txnRows); start += 1000 {
			end := min(start+1000, len(txnRows))
			ids := make([]int64, 0, end-start)
			carrying := make(map[int64]scheduleCarrying, end-start)
			for _, row := range txnRows[start:end] {
				ids = append(ids, row.ID)
				carrying[row.ID] = scheduleCarrying{row.OriginalAmount, row.ForeignAmount}
			}
			page, err := l.scheduleClearances(tx, asAt, carrying, ids)
			if err != nil {
				return err
			}
			for id, value := range page {
				allocated[id] = value
			}
		}
		for _, row := range txnRows {
			cleared := allocated[row.ID]
			uncleared := row.OriginalAmount - cleared
			if uncleared <= 0 {
				continue
			}
			age, err := calendarAgeDays(row.Date, asAt)
			if err != nil {
				return err
			}
			item := AccountScheduleItem{
				Source:          ScheduleSourceTransaction,
				ID:              row.ID,
				TransactionType: TransactionType(row.TransactionType),
				Date:            row.Date,
				Reference:       row.Reference,
				Narration:       row.Narration,
				OriginalAmount:  row.OriginalAmount,
				ClearedAmount:   cleared,
				UnclearedAmount: uncleared,
				Age:             age,
			}
			if err := addScheduleItem(&report, item); err != nil {
				return err
			}
		}

		if n := len(report.Transactions); n > 0 {
			report.Balances.AverageAge = (report.Balances.TotalAge*2 + n) / (2 * n)
		}
		return nil
	})
	if err != nil {
		return AccountSchedule{}, err
	}
	return report, nil
}

func addScheduleItem(report *AccountSchedule, item AccountScheduleItem) error {
	var err error
	report.Balances.OriginalAmount, err = report.Balances.OriginalAmount.Add(item.OriginalAmount)
	if err != nil {
		return err
	}
	report.Balances.AmountCleared, err = report.Balances.AmountCleared.Add(item.ClearedAmount)
	if err != nil {
		return err
	}
	report.Balances.UnclearedAmount, err = report.Balances.UnclearedAmount.Add(item.UnclearedAmount)
	if err != nil {
		return err
	}
	report.Balances.TotalAge += item.Age
	report.Transactions = append(report.Transactions, item)
	return nil
}

// AgingSchedule returns outstanding balances for all accounts of accountType
// (RECEIVABLE or PAYABLE) as of asAt (inclusive), bucketed into brackets in
// the entity's reporting currency. Passing nil or empty brackets uses
// DefaultAgingBrackets().
func (l *Ledger) AgingSchedule(ctx context.Context, accountType AccountType, asAt string, brackets []AgingBracket) (AgingSchedule, error) {
	if err := validateScheduleAccountType(accountType); err != nil {
		return AgingSchedule{}, err
	}
	if !dateValid(asAt) {
		return AgingSchedule{}, ErrInvalid
	}
	normBrackets, err := normalizeAgingBrackets(brackets)
	if err != nil {
		return AgingSchedule{}, err
	}

	report := AgingSchedule{
		EntityID:    l.entityID,
		AccountType: accountType,
		AsAt:        asAt,
		Brackets:    normBrackets,
		Accounts:    []AgingAccount{},
		Balances:    make(map[string]Amount, len(normBrackets)),
	}
	for _, b := range normBrackets {
		report.Balances[b.Name] = 0
	}

	err = db.Transaction(ctx, func(tx context.Context) error {
		entity, err := l.lock(tx)
		if err != nil {
			return err
		}
		report.Currency = entity.Currency

		period, err := l.periodForDate(tx, asAt)
		if err != nil {
			return err
		}

		entryCol, txnTypes, balSide := scheduleSideParams(accountType)
		typeStrs := make([]string, len(txnTypes))
		for i, t := range txnTypes {
			typeStrs[i] = string(t)
		}

		type bucketRow struct {
			AccountID       int64  `db:"account_id"`
			Date            string `db:"date"`
			UnclearedAmount Amount `db:"uncleared_amount"`
		}

		balanceQuery := db.Table("ifrs_balances as b").
			JoinOn("ifrs_accounts as acc", func(q *db.Query) *db.Query {
				return q.WhereColumn("acc.id", "=", "b.account_id").
					WhereColumn("acc.entity_id", "=", "b.entity_id").
					WhereNull("acc.deleted_at").
					WhereEq("acc.type", string(accountType))
			}).
			WhereEq("b.entity_id", l.entityID).
			WhereEq("b.period_id", period.ID).
			WhereEq("b.balance_type", string(balSide)).
			Where("b.amount", ">", 0).
			Select("b.account_id", "b.date").
			SelectRaw("SUM(b.amount) AS uncleared_amount").
			GroupBy("b.account_id", "b.date").
			OrderBy("b.account_id").
			OrderBy("b.date").
			Limit(1000)

		hasClosing, err := schema.HasTable(tx, "ifrs_closing_transactions")
		if err != nil {
			return err
		}
		type agingTxnRow struct {
			JournalID      int64  `db:"journal_id"`
			EntryID        int64  `db:"entry_id"`
			AccountID      int64  `db:"account_id"`
			Date           string `db:"date"`
			OriginalAmount Amount `db:"original_amount"`
			ForeignAmount  Amount `db:"foreign_amount"`
			ClearedAmount  Amount `db:"cleared_amount"`
			Rate           Rate   `db:"rate"`
		}
		query := db.Table("ifrs_journals as j").
			JoinOn("ifrs_accounts as acc", func(q *db.Query) *db.Query {
				return q.WhereColumn("acc.id", "=", "j.main_account_id").
					WhereColumn("acc.entity_id", "=", "j.entity_id").
					WhereNull("acc.deleted_at").
					WhereEq("acc.type", string(accountType))
			}).
			JoinOn("ifrs_entries as e", func(q *db.Query) *db.Query {
				return q.WhereColumn("e.journal_id", "=", "j.id").
					WhereColumn("e.entity_id", "=", "j.entity_id").
					WhereColumn("e.account_id", "=", "j.main_account_id").
					WhereNull("e.deleted_at")
			}).
			WhereEq("j.entity_id", l.entityID).
			WhereNull("j.deleted_at").
			WhereIn("j.type", typeStrs).
			Where("j.date", ">=", period.Start).
			Where("j.date", "<=", asAt).
			Where("e."+entryCol, ">", 0).
			SelectRaw("j.main_account_id AS account_id").
			SelectRaw("j.id AS journal_id, e.id AS entry_id").
			Select("j.date").
			SelectRaw("e." + entryCol + " AS original_amount").
			SelectRaw("COALESCE(e.foreign_" + entryCol + ", e." + entryCol + ") AS foreign_amount").
			OrderBy("j.main_account_id").
			OrderBy("j.id").
			OrderBy("e.id").
			Limit(1000)
		if hasClosing {
			query = query.WhereRaw("NOT EXISTS (SELECT 1 FROM ifrs_closing_transactions ct WHERE ct.entity_id = j.entity_id AND ct.transaction_id = j.id)")
		}
		perAccount := make(map[int64]*AgingAccount)
		accumulate := func(row bucketRow) error {
			if row.UnclearedAmount <= 0 {
				return nil
			}
			age, err := calendarAgeDays(row.Date, asAt)
			if err != nil {
				return err
			}
			bracket := matchAgingBracket(age, normBrackets)

			accEntry, ok := perAccount[row.AccountID]
			if !ok {
				m := make(map[string]Amount, len(normBrackets))
				for _, b := range normBrackets {
					m[b.Name] = 0
				}
				accEntry = &AgingAccount{Balances: m}
				perAccount[row.AccountID] = accEntry
			}
			accEntry.Balances[bracket], err = accEntry.Balances[bracket].Add(row.UnclearedAmount)
			if err != nil {
				return err
			}
			accEntry.Total, err = accEntry.Total.Add(row.UnclearedAmount)
			if err != nil {
				return err
			}
			report.Balances[bracket], err = report.Balances[bracket].Add(row.UnclearedAmount)
			if err != nil {
				return err
			}
			report.Total, err = report.Total.Add(row.UnclearedAmount)
			if err != nil {
				return err
			}
			return nil
		}

		var lastBalance bucketRow
		for {
			page := balanceQuery
			if lastBalance.AccountID != 0 {
				page = page.WhereRaw("(b.account_id > ? OR (b.account_id = ? AND b.date > ?))", lastBalance.AccountID, lastBalance.AccountID, lastBalance.Date)
			}
			var rows []bucketRow
			if err := page.GetInto(tx, &rows); err != nil {
				return err
			}
			for _, row := range rows {
				if err := accumulate(row); err != nil {
					return err
				}
			}
			if len(rows) < 1000 {
				break
			}
			lastBalance = rows[len(rows)-1]
		}
		hasClearances, err := l.scope("ifrs_assignments").WhereEq("cleared_type", ClearedTransaction).
			Exists(tx)
		if err != nil {
			return err
		}
		var last agingTxnRow
		for {
			page := query
			if last.EntryID != 0 {
				page = page.WhereRaw("(j.main_account_id > ? OR (j.main_account_id = ? AND j.id > ?) OR (j.main_account_id = ? AND j.id = ? AND e.id > ?))", last.AccountID, last.AccountID, last.JournalID, last.AccountID, last.JournalID, last.EntryID)
			}
			var rows []agingTxnRow
			if err := page.GetInto(tx, &rows); err != nil {
				return err
			}
			if len(rows) == 0 {
				break
			}
			ids := make([]int64, 0, len(rows))
			carrying := make(map[int64]scheduleCarrying, len(rows))
			for _, row := range rows {
				ids = append(ids, row.JournalID)
				carrying[row.JournalID] = scheduleCarrying{row.OriginalAmount, row.ForeignAmount}
			}
			var allocated map[int64]Amount
			if hasClearances {
				allocated, err = l.scheduleClearances(tx, asAt, carrying, ids)
				if err != nil {
					return err
				}
			}
			for _, row := range rows {
				uncleared := row.OriginalAmount - allocated[row.JournalID]
				if err := accumulate(bucketRow{AccountID: row.AccountID, Date: row.Date, UnclearedAmount: uncleared}); err != nil {
					return err
				}
			}
			if len(rows) < 1000 {
				break
			}
			last = rows[len(rows)-1]
		}

		if len(perAccount) == 0 {
			return nil
		}

		var accounts []Account
		if err := l.scope("ifrs_accounts").
			WhereEq("type", string(accountType)).
			OrderBy("code").
			OrderBy("id").
			GetInto(tx, &accounts); err != nil {
			return err
		}
		for _, acc := range accounts {
			entry := perAccount[acc.ID]
			if entry == nil || entry.Total <= 0 {
				continue
			}
			entry.Account = acc
			report.Accounts = append(report.Accounts, *entry)
		}
		// Keep deterministic order even if GetInto order varies.
		sort.Slice(report.Accounts, func(i, j int) bool {
			if report.Accounts[i].Account.Code != report.Accounts[j].Account.Code {
				return report.Accounts[i].Account.Code < report.Accounts[j].Account.Code
			}
			return report.Accounts[i].Account.ID < report.Accounts[j].Account.ID
		})
		return nil
	})
	if err != nil {
		return AgingSchedule{}, err
	}
	return report, nil
}
