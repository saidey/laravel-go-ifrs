package ifrs

import (
	"context"
	"fmt"
	"math"

	"go.laravel.com/db"
)

// TrialBalance returns closing net balances as of asOf (inclusive) for the
// reporting period covering asOf: opening balances for that period plus posted
// entries from the period start through asOf.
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
		period, err := l.periodForDate(tx, asOf)
		if err != nil {
			return err
		}
		var accounts []Account
		if err := db.Table("ifrs_accounts").WhereEq("entity_id", l.entityID).OrderBy("code").GetInto(tx, &accounts); err != nil {
			return err
		}
		balances, err := sumPeriodBalances(tx, l.entityID, period.ID, 0)
		if err != nil {
			return err
		}
		entries, err := sumEntries(tx, l.entityID, period.Start, asOf, 0)
		if err != nil {
			return err
		}
		if err := addBalances(balances, entries); err != nil {
			return err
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
