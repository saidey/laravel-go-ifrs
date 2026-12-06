package ifrs

import (
	"context"
	"fmt"
	"math"

	"go.laravel.com/db"
)

func negateAmount(a Amount) (Amount, error) {
	if a == Amount(math.MinInt64) {
		return 0, ErrOverflow
	}
	return -a, nil
}

func (l *Ledger) loadAccountsAndBalances(tx context.Context, from, to string) (Entity, []Account, map[int64]Amount, error) {
	entity, err := l.lockEntity(tx, true)
	if err != nil {
		return Entity{}, nil, nil, err
	}
	accounts, balances, err := l.loadAccountsAndEntryBalances(tx, from, to)
	if err != nil {
		return Entity{}, nil, nil, err
	}
	return entity, accounts, balances, nil
}

func (l *Ledger) loadPeriodReportBalances(tx context.Context, asAt string) (Entity, []Account, map[int64]Amount, error) {
	entity, err := l.lockEntity(tx, true)
	if err != nil {
		return Entity{}, nil, nil, err
	}
	period, err := l.periodForDate(tx, asAt)
	if err != nil {
		return Entity{}, nil, nil, err
	}
	accounts, balances, err := l.loadAccountsAndEntryBalances(tx, period.Start, asAt)
	if err != nil {
		return Entity{}, nil, nil, err
	}
	opening, err := sumPeriodBalances(tx, l.entityID, period.ID, 0)
	if err != nil {
		return Entity{}, nil, nil, err
	}
	if err := addBalances(balances, opening); err != nil {
		return Entity{}, nil, nil, err
	}
	return entity, accounts, balances, nil
}

func (l *Ledger) loadAccountsAndEntryBalances(tx context.Context, from, to string) ([]Account, map[int64]Amount, error) {
	var accounts []Account
	if err := db.Table("ifrs_accounts").WhereEq("entity_id", l.entityID).OrderBy("code").OrderBy("id").GetInto(tx, &accounts); err != nil {
		return nil, nil, err
	}
	accountSet := make(map[int64]struct{}, len(accounts))
	for _, account := range accounts {
		accountSet[account.ID] = struct{}{}
	}
	query := db.Table("ifrs_entries as e").Join("ifrs_journals as j", "e.journal_id", "=", "j.id").
		WhereEq("e.entity_id", l.entityID).WhereEq("j.entity_id", l.entityID)
	if from != "" {
		query = query.Where("j.date", ">=", from)
	}
	var lines []Line
	err := query.Where("j.date", "<=", to).Select("e.account_id", "e.debit", "e.credit").OrderBy("e.id").GetInto(tx, &lines)
	if err != nil {
		return nil, nil, err
	}
	balances := make(map[int64]Amount)
	for _, line := range lines {
		if line.Debit < 0 || line.Credit < 0 || (line.Debit == 0) == (line.Credit == 0) {
			return nil, nil, ErrIntegrity
		}
		if _, ok := accountSet[line.AccountID]; !ok {
			return nil, nil, ErrIntegrity
		}
		negCredit, err := negateAmount(line.Credit)
		if err != nil {
			return nil, nil, err
		}
		delta, err := line.Debit.Add(negCredit)
		if err != nil {
			return nil, nil, err
		}
		balance, err := balances[line.AccountID].Add(delta)
		if err != nil {
			return nil, nil, err
		}
		balances[line.AccountID] = balance
	}
	return accounts, balances, nil
}

func (l *Ledger) loadCategories(tx context.Context) (map[int64]Category, error) {
	var list []Category
	if err := db.Table("ifrs_categories").WhereEq("entity_id", l.entityID).OrderBy("id").GetInto(tx, &list); err != nil {
		return nil, err
	}
	categories := make(map[int64]Category, len(list))
	for _, cat := range list {
		categories[cat.ID] = cat
	}
	return categories, nil
}

type categoryKey struct {
	id   int64
	name string
}

func buildSectionGroups(
	orderedSections []StatementSection,
	accounts []Account,
	categories map[int64]Category,
	balances map[int64]Amount,
) ([]StatementSectionGroup, map[StatementSection]Amount, error) {
	groups := make([]StatementSectionGroup, len(orderedSections))
	totals := make(map[StatementSection]Amount, len(orderedSections))
	sectionIdx := make(map[StatementSection]int, len(orderedSections))
	catIdx := make([]map[categoryKey]int, len(orderedSections))
	for i, sec := range orderedSections {
		groups[i] = StatementSectionGroup{
			Section:    sec,
			Name:       sec.Label(),
			Categories: []StatementCategory{},
		}
		totals[sec] = 0
		sectionIdx[sec] = i
		catIdx[i] = make(map[categoryKey]int)
	}

	for _, account := range accounts {
		bal := balances[account.ID]
		if bal == 0 {
			continue
		}
		sec, ok := account.Type.StatementSection()
		if !ok {
			return nil, nil, ErrIntegrity
		}
		sIdx, wanted := sectionIdx[sec]
		if !wanted {
			continue
		}

		var catID int64
		var catName string
		if account.CategoryID != nil {
			cat, ok := categories[*account.CategoryID]
			if !ok {
				return nil, nil, ErrIntegrity
			}
			catID = cat.ID
			catName = cat.Name
		} else {
			catID = 0
			catName = account.Type.Label()
		}

		key := categoryKey{id: catID, name: catName}
		cIdx, exists := catIdx[sIdx][key]
		if !exists {
			cIdx = len(groups[sIdx].Categories)
			catIdx[sIdx][key] = cIdx
			groups[sIdx].Categories = append(groups[sIdx].Categories, StatementCategory{
				ID:       catID,
				Name:     catName,
				Accounts: []StatementAccount{},
			})
		}

		groups[sIdx].Categories[cIdx].Accounts = append(groups[sIdx].Categories[cIdx].Accounts, StatementAccount{
			Account: account,
			Balance: bal,
		})
		catTotal, err := groups[sIdx].Categories[cIdx].Total.Add(bal)
		if err != nil {
			return nil, nil, err
		}
		groups[sIdx].Categories[cIdx].Total = catTotal

		secTotal, err := groups[sIdx].Total.Add(bal)
		if err != nil {
			return nil, nil, err
		}
		groups[sIdx].Total = secTotal
		totals[sec] = secTotal
	}

	return groups, totals, nil
}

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
		entity, accounts, balances, err := l.loadPeriodReportBalances(tx, asOf)
		if err != nil {
			return err
		}
		report.Currency = entity.Currency
		for _, account := range accounts {
			balance := balances[account.ID]
			delete(balances, account.ID)
			row := TrialBalanceRow{Account: account}
			if balance >= 0 {
				row.Debit = balance
			} else {
				neg, err := negateAmount(balance)
				if err != nil {
					return err
				}
				row.Credit = neg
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

// IncomeStatement returns revenues, expenses, and profit subtotals over [from, to]
// inclusive in the entity's reporting currency, including soft-deleted accounts
// and entries. Section totals follow Eloquent IFRS debit-minus-credit sign conventions.
func (l *Ledger) IncomeStatement(ctx context.Context, from, to string) (IncomeStatement, error) {
	if !dateValid(from) || !dateValid(to) || from > to {
		return IncomeStatement{}, ErrInvalid
	}
	report := IncomeStatement{EntityID: l.entityID, From: from, To: to}
	err := db.Transaction(ctx, func(tx context.Context) error {
		entity, accounts, balances, err := l.loadAccountsAndBalances(tx, from, to)
		if err != nil {
			return err
		}
		categories, err := l.loadCategories(tx)
		if err != nil {
			return err
		}
		report.Currency = entity.Currency

		ordered := []StatementSection{
			OperatingRevenues,
			NonOperatingRevenues,
			OperatingExpenses,
			NonOperatingExpenses,
		}
		groups, totals, err := buildSectionGroups(ordered, accounts, categories, balances)
		if err != nil {
			return err
		}
		report.Sections = groups
		report.Totals = totals

		opRevPlusExp, err := totals[OperatingRevenues].Add(totals[OperatingExpenses])
		if err != nil {
			return err
		}
		grossProfit, err := negateAmount(opRevPlusExp)
		if err != nil {
			return err
		}
		negNonOpRev, err := negateAmount(totals[NonOperatingRevenues])
		if err != nil {
			return err
		}
		totalRevenue, err := grossProfit.Add(negNonOpRev)
		if err != nil {
			return err
		}
		negNonOpExp, err := negateAmount(totals[NonOperatingExpenses])
		if err != nil {
			return err
		}
		netProfit, err := totalRevenue.Add(negNonOpExp)
		if err != nil {
			return err
		}
		report.Results = IncomeStatementResults{
			GrossProfit:  grossProfit,
			TotalRevenue: totalRevenue,
			NetProfit:    netProfit,
		}
		return nil
	})
	if err != nil {
		return IncomeStatement{}, err
	}
	return report, nil
}

// BalanceSheet returns assets, liabilities, equity (including the period's
// income-statement result), and reconciliation balances as of asAt (inclusive)
// for the reporting period covering asAt: opening balances for that period plus
// posted entries from the period start through asAt, in the entity's reporting
// currency, including soft-deleted accounts and entries.
func (l *Ledger) BalanceSheet(ctx context.Context, asAt string) (BalanceSheet, error) {
	if !dateValid(asAt) {
		return BalanceSheet{}, ErrInvalid
	}
	report := BalanceSheet{EntityID: l.entityID, AsAt: asAt}
	err := db.Transaction(ctx, func(tx context.Context) error {
		entity, accounts, balances, err := l.loadPeriodReportBalances(tx, asAt)
		if err != nil {
			return err
		}
		categories, err := l.loadCategories(tx)
		if err != nil {
			return err
		}
		report.Currency = entity.Currency

		ordered := []StatementSection{
			Assets,
			Liabilities,
			StatementEquity,
			StatementReconciliation,
		}
		groups, totals, err := buildSectionGroups(ordered, accounts, categories, balances)
		if err != nil {
			return err
		}

		var netProfit Amount
		for _, account := range accounts {
			sec, ok := account.Type.StatementSection()
			if !ok {
				return ErrIntegrity
			}
			switch sec {
			case OperatingRevenues, NonOperatingRevenues, OperatingExpenses, NonOperatingExpenses:
				netProfit, err = netProfit.Add(balances[account.ID])
				if err != nil {
					return err
				}
			}
		}

		// Append current result to Equity categories, matching Eloquent IFRS.
		groups[2].Categories = append(groups[2].Categories, StatementCategory{
			ID:       0,
			Name:     "Net Profit",
			Total:    netProfit,
			Accounts: []StatementAccount{},
		})

		liabPlusRec, err := totals[Liabilities].Add(totals[StatementReconciliation])
		if err != nil {
			return err
		}
		netAssets, err := totals[Assets].Add(liabPlusRec)
		if err != nil {
			return err
		}
		rawEquity, err := totals[StatementEquity].Add(netProfit)
		if err != nil {
			return err
		}
		totalEquity, err := negateAmount(rawEquity)
		if err != nil {
			return err
		}
		diff, err := netAssets.Add(rawEquity)
		if err != nil {
			return err
		}
		if diff != 0 {
			return fmt.Errorf("%w: balance sheet", ErrIntegrity)
		}

		report.Sections = groups
		report.Totals = totals
		report.Results = BalanceSheetResults{
			NetAssets:   netAssets,
			NetProfit:   netProfit,
			TotalEquity: totalEquity,
			Balanced:    true,
		}
		return nil
	})
	if err != nil {
		return BalanceSheet{}, err
	}
	return report, nil
}
