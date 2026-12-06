package ifrs

import (
	"context"
	"fmt"
	"math"

	"go.laravel.com/db"
)

// TrialBalance returns cumulative net balances through asOf (inclusive).
// It performs integer arithmetic in Go, avoiding lossy SQL SUM conversions.
// A single transaction and the entity lock give the report a consistent view
// relative to all writes made through this library.
func (l *Ledger) TrialBalance(ctx context.Context, asOf string) (TrialBalance, error) {
	if !dateValid(asOf) {
		return TrialBalance{}, ErrInvalid
	}
	report := TrialBalance{EntityID: l.entityID, AsOf: asOf, Rows: []TrialBalanceRow{}}
	err := db.Transaction(ctx, func(tx context.Context) error {
		entity, err := l.lockEntity(tx, true)
		if err != nil {
			return err
		}
		report.Currency = entity.Currency
		var accounts []Account
		if err := db.Table("ifrs_accounts").WhereEq("entity_id", l.entityID).OrderBy("code").GetInto(tx, &accounts); err != nil {
			return err
		}
		var lines []Line
		err = db.Table("ifrs_entries as e").Join("ifrs_journals as j", "e.journal_id", "=", "j.id").
			WhereEq("e.entity_id", l.entityID).WhereEq("j.entity_id", l.entityID).
			Where("j.date", "<=", asOf).Select("e.account_id", "e.debit", "e.credit").OrderBy("e.id").GetInto(tx, &lines)
		if err != nil {
			return err
		}
		balances := make(map[int64]Amount)
		for _, line := range lines {
			if line.Debit < 0 || line.Credit < 0 || (line.Debit == 0) == (line.Credit == 0) {
				return ErrIntegrity
			}
			balance, err := balances[line.AccountID].Add(line.Debit - line.Credit)
			if err != nil {
				return err
			}
			balances[line.AccountID] = balance
		}
		for _, account := range accounts {
			balance := balances[account.ID]
			delete(balances, account.ID)
			row := TrialBalanceRow{Account: account}
			if balance >= 0 {
				row.Debit = balance
			} else {
				if balance == Amount(math.MinInt64) {
					return ErrOverflow
				}
				row.Credit = -balance
			}
			report.TotalDebit, err = report.TotalDebit.Add(row.Debit)
			if err != nil {
				return err
			}
			report.TotalCredit, err = report.TotalCredit.Add(row.Credit)
			if err != nil {
				return err
			}
			report.Rows = append(report.Rows, row)
		}
		if len(balances) != 0 || report.TotalDebit != report.TotalCredit {
			return fmt.Errorf("%w: trial balance", ErrIntegrity)
		}
		return nil
	})
	if err != nil {
		return TrialBalance{}, err
	}
	return report, nil
}
