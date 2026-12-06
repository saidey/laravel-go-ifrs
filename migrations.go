package ifrs

import (
	"context"
	"go.laravel.com/db"
	"go.laravel.com/schema"
	"slices"
)

// Migrations returns fresh migration definitions for Laravel's migrator.
// Registration is automatic when New() is in laravel.Options.Packages.
func Migrations() []db.Migration {
	return []db.Migration{
		{Name: "2026_12_03_000001_create_go_ifrs_tables", Run: createTables},
		{Name: "2026_12_06_000002_create_categories", Run: createCategories},
		{Name: "2026_12_06_000003_add_recycling", Run: addRecycling},
		{Name: "2026_12_06_000004_create_currencies_and_exchange_rates", Run: createCurrenciesAndExchangeRates},
		{Name: "2026_12_06_000005_add_fx_posting_columns", Run: addFXPostingColumns},
		{Name: "2026_12_06_000006_create_vats", Run: createVats},
		{Name: "2026_12_06_000007_create_balances", Run: createBalances},
		{Name: "2026_12_06_000008_reporting_period_lifecycle", Run: updateReportingPeriods},
		{Name: "2026_12_06_000009_create_assignments", Run: createAssignments},
		{Name: "2026_12_06_000010_create_closing_rates_and_transactions", Run: createClosingRatesAndTransactions},
		{Name: "2026_12_06_000011_add_assignment_forex_account", Run: addAssignmentForexAccount},
	}
}

func createTables(ctx context.Context) error {
	if err := schema.Create(ctx, "ifrs_entities", func(t *schema.Blueprint) {
		t.ID()
		t.String("name").Length(200)
		t.String("currency").Length(3)
	}); err != nil {
		return err
	}
	if err := schema.Create(ctx, "ifrs_accounts", func(t *schema.Blueprint) {
		t.ID()
		t.ForeignID("entity_id").References("ifrs_entities", "id")
		t.String("code").Length(50)
		t.String("name").Length(200)
		t.String("type").Length(32)
		t.Unique("entity_id", "code")
		t.Unique("entity_id", "id")
	}); err != nil {
		return err
	}
	if err := schema.Create(ctx, "ifrs_periods", func(t *schema.Blueprint) {
		t.ID()
		t.ForeignID("entity_id").References("ifrs_entities", "id")
		t.String("start").Length(10)
		t.String("end").Length(10)
		t.Boolean("closed").Default(false)
		t.Unique("entity_id", "id")
		t.Index("entity_id", "start", "end")
	}); err != nil {
		return err
	}
	if err := schema.Create(ctx, "ifrs_journals", func(t *schema.Blueprint) {
		t.ID()
		t.ForeignID("entity_id").References("ifrs_entities", "id")
		t.ForeignID("period_id")
		t.String("reference").Length(100)
		t.String("date").Length(10)
		t.Text("narration")
		t.Unique("entity_id", "reference")
		t.Unique("entity_id", "id")
		t.Index("entity_id", "date")
		t.Foreign("entity_id", "period_id").References("ifrs_periods", "entity_id", "id")
	}); err != nil {
		return err
	}
	return schema.Create(ctx, "ifrs_entries", func(t *schema.Blueprint) {
		t.ID()
		t.ForeignID("entity_id").References("ifrs_entities", "id")
		t.ForeignID("journal_id")
		t.ForeignID("account_id")
		// Store scaled integers, so SQLite never coerces money to floating point.
		t.BigInteger("debit")
		t.BigInteger("credit")
		t.Check("ifrs_entries_one_side", "(debit > 0 AND credit = 0) OR (credit > 0 AND debit = 0)")
		t.Index("entity_id", "account_id")
		t.Foreign("entity_id", "journal_id").References("ifrs_journals", "entity_id", "id")
		t.Foreign("entity_id", "account_id").References("ifrs_accounts", "entity_id", "id")
	})
}

func createCategories(ctx context.Context) error {
	exists, err := schema.HasTable(ctx, "ifrs_categories")
	if err != nil {
		return err
	}
	if !exists {
		if err := schema.Create(ctx, "ifrs_categories", func(t *schema.Blueprint) {
			t.ID()
			t.ForeignID("entity_id").References("ifrs_entities", "id")
			t.String("name").Length(200)
			t.String("type").Length(32)
		}); err != nil {
			return err
		}
	}
	exists, err = schema.HasUnique(ctx, "ifrs_categories", "entity_id", "id")
	if err != nil {
		return err
	}
	if !exists {
		if err := schema.Alter(ctx, "ifrs_categories", func(t *schema.Blueprint) { t.Unique("entity_id", "id") }); err != nil {
			return err
		}
	}
	exists, err = schema.HasColumn(ctx, "ifrs_accounts", "category_id")
	if err != nil {
		return err
	}
	if !exists {
		if err := schema.Alter(ctx, "ifrs_accounts", func(t *schema.Blueprint) { t.ForeignID("category_id").Nullable() }); err != nil {
			return err
		}
	}
	exists, err = schema.HasIndex(ctx, "ifrs_accounts", "entity_id", "category_id")
	if err != nil {
		return err
	}
	if !exists {
		if err := schema.Alter(ctx, "ifrs_accounts", func(t *schema.Blueprint) { t.Index("entity_id", "category_id") }); err != nil {
			return err
		}
	}
	hasFK, err := hasForeignKey(ctx, "ifrs_accounts", []string{"entity_id", "category_id"}, "ifrs_categories", []string{"entity_id", "id"})
	if err != nil {
		return err
	}
	if hasFK {
		return nil
	}
	return schema.Alter(ctx, "ifrs_accounts", func(t *schema.Blueprint) {
		t.Foreign("entity_id", "category_id").References("ifrs_categories", "entity_id", "id")
	})
}

// addRecycling can resume after a partially applied DDL migration.
func addRecycling(ctx context.Context) error {
	for _, table := range []string{"ifrs_entities", "ifrs_accounts", "ifrs_categories", "ifrs_periods", "ifrs_journals", "ifrs_entries"} {
		exists, err := schema.HasColumn(ctx, table, "deleted_at")
		if err != nil {
			return err
		}
		if !exists {
			if err := schema.Alter(ctx, table, func(t *schema.Blueprint) { t.Timestamp("deleted_at").Nullable() }); err != nil {
				return err
			}
		}
	}
	exists, err := schema.HasTable(ctx, "ifrs_recycled_objects")
	if err != nil {
		return err
	}
	if !exists {
		if err := schema.Create(ctx, "ifrs_recycled_objects", func(t *schema.Blueprint) {
			t.ID()
			t.ForeignID("entity_id").References("ifrs_entities", "id")
			t.ForeignID("user_id").Nullable()
			t.String("recyclable_type").Length(300)
			t.BigInteger("recyclable_id")
			t.DateTime("destroyed_at").Nullable()
			t.Timestamp("created_at").Nullable()
			t.Timestamp("updated_at").Nullable()
			t.Timestamp("deleted_at").Nullable()
		}); err != nil {
			return err
		}
	}
	exists, err = schema.HasIndex(ctx, "ifrs_recycled_objects", "entity_id", "recyclable_type", "recyclable_id")
	if err != nil {
		return err
	}
	if !exists {
		return schema.Alter(ctx, "ifrs_recycled_objects", func(t *schema.Blueprint) {
			t.Index("entity_id", "recyclable_type", "recyclable_id").Name("ifrs_recycled_lookup_index")
		})
	}
	return nil
}

func createCurrenciesAndExchangeRates(ctx context.Context) error {
	exists, err := schema.HasTable(ctx, "ifrs_currencies")
	if err != nil {
		return err
	}
	if !exists {
		if err := schema.Create(ctx, "ifrs_currencies", func(t *schema.Blueprint) {
			t.ID()
			t.ForeignID("entity_id").References("ifrs_entities", "id")
			t.String("code").Length(3)
			t.String("name").Length(200)
		}); err != nil {
			return err
		}
	}
	exists, err = schema.HasUnique(ctx, "ifrs_currencies", "entity_id", "code")
	if err != nil {
		return err
	}
	if !exists {
		if err := schema.Alter(ctx, "ifrs_currencies", func(t *schema.Blueprint) { t.Unique("entity_id", "code") }); err != nil {
			return err
		}
	}
	exists, err = schema.HasUnique(ctx, "ifrs_currencies", "entity_id", "id")
	if err != nil {
		return err
	}
	if !exists {
		if err := schema.Alter(ctx, "ifrs_currencies", func(t *schema.Blueprint) { t.Unique("entity_id", "id") }); err != nil {
			return err
		}
	}
	exists, err = schema.HasTable(ctx, "ifrs_exchange_rates")
	if err != nil {
		return err
	}
	if !exists {
		if err := schema.Create(ctx, "ifrs_exchange_rates", func(t *schema.Blueprint) {
			t.ID()
			t.ForeignID("entity_id").References("ifrs_entities", "id")
			t.ForeignID("currency_id")
			t.String("valid_from").Length(10)
			t.String("valid_to").Length(10).Nullable()
			// Store scaled integers (hundred-millionths), so SQLite never coerces rates to floating point.
			t.BigInteger("rate")
			t.Check("ifrs_exchange_rates_positive", "rate > 0")
		}); err != nil {
			return err
		}
	}
	exists, err = schema.HasIndex(ctx, "ifrs_exchange_rates", "entity_id", "currency_id", "valid_from")
	if err != nil {
		return err
	}
	if !exists {
		if err := schema.Alter(ctx, "ifrs_exchange_rates", func(t *schema.Blueprint) { t.Index("entity_id", "currency_id", "valid_from") }); err != nil {
			return err
		}
	}
	return ensureCompositeFK(ctx, "ifrs_exchange_rates", []string{"entity_id", "currency_id"}, "ifrs_currencies", []string{"entity_id", "id"})
}

func addFXPostingColumns(ctx context.Context) error {
	if err := ensureUnique(ctx, "ifrs_exchange_rates", "entity_id", "id"); err != nil {
		return err
	}
	if err := ensureNullableForeignID(ctx, "ifrs_accounts", "currency_id"); err != nil {
		return err
	}
	if err := ensureIndex(ctx, "ifrs_accounts", "entity_id", "currency_id"); err != nil {
		return err
	}
	if err := ensureCompositeFK(ctx, "ifrs_accounts", []string{"entity_id", "currency_id"}, "ifrs_currencies", []string{"entity_id", "id"}); err != nil {
		return err
	}
	if err := ensureNullableForeignID(ctx, "ifrs_journals", "currency_id"); err != nil {
		return err
	}
	if err := ensureNullableForeignID(ctx, "ifrs_journals", "exchange_rate_id"); err != nil {
		return err
	}
	if err := ensureIndex(ctx, "ifrs_journals", "entity_id", "currency_id"); err != nil {
		return err
	}
	if err := ensureIndex(ctx, "ifrs_journals", "entity_id", "exchange_rate_id"); err != nil {
		return err
	}
	if err := ensureCompositeFK(ctx, "ifrs_journals", []string{"entity_id", "currency_id"}, "ifrs_currencies", []string{"entity_id", "id"}); err != nil {
		return err
	}
	if err := ensureCompositeFK(ctx, "ifrs_journals", []string{"entity_id", "exchange_rate_id"}, "ifrs_exchange_rates", []string{"entity_id", "id"}); err != nil {
		return err
	}
	for _, col := range []string{"foreign_debit", "foreign_credit"} {
		exists, err := schema.HasColumn(ctx, "ifrs_entries", col)
		if err != nil {
			return err
		}
		if !exists {
			if err := schema.Alter(ctx, "ifrs_entries", func(t *schema.Blueprint) { t.BigInteger(col).Nullable() }); err != nil {
				return err
			}
		}
	}
	_, err := db.Exec(ctx, "UPDATE ifrs_entries SET foreign_debit = debit, foreign_credit = credit WHERE foreign_debit IS NULL OR foreign_credit IS NULL")
	return err
}

func hasForeignKey(ctx context.Context, table string, columns []string, foreignTable string, foreignColumns []string) (bool, error) {
	keys, err := db.From(ctx).Schema().ForeignKeys(ctx, table)
	if err != nil {
		return false, err
	}
	for _, key := range keys {
		if slices.Equal(key.Columns, columns) && key.ForeignTable == foreignTable && slices.Equal(key.ForeignColumns, foreignColumns) {
			return true, nil
		}
	}
	return false, nil
}

func ensureUnique(ctx context.Context, table string, columns ...string) error {
	exists, err := schema.HasUnique(ctx, table, columns...)
	if err != nil || exists {
		return err
	}
	return schema.Alter(ctx, table, func(t *schema.Blueprint) { t.Unique(columns...) })
}

func ensureIndex(ctx context.Context, table string, columns ...string) error {
	exists, err := schema.HasIndex(ctx, table, columns...)
	if err != nil || exists {
		return err
	}
	return schema.Alter(ctx, table, func(t *schema.Blueprint) { t.Index(columns...) })
}
func ensureNullableForeignID(ctx context.Context, table, column string) error {
	exists, err := schema.HasColumn(ctx, table, column)
	if err != nil || exists {
		return err
	}
	return schema.Alter(ctx, table, func(t *schema.Blueprint) { t.ForeignID(column).Nullable() })
}

func ensureCompositeFK(ctx context.Context, table string, columns []string, refTable string, refColumns []string) error {
	return ensureForeignKey(ctx, table, columns, refTable, refColumns)
}

func ensureForeignKey(ctx context.Context, table string, columns []string, foreignTable string, foreignColumns []string) error {
	exists, err := hasForeignKey(ctx, table, columns, foreignTable, foreignColumns)
	if err != nil || exists {
		return err
	}
	return schema.Alter(ctx, table, func(t *schema.Blueprint) {
		t.Foreign(columns...).References(foreignTable, foreignColumns...)
	})
}

func createVats(ctx context.Context) error {
	exists, err := schema.HasTable(ctx, "ifrs_vats")
	if err != nil {
		return err
	}
	if !exists {
		if err := schema.Create(ctx, "ifrs_vats", func(t *schema.Blueprint) {
			t.ID()
			t.ForeignID("entity_id").References("ifrs_entities", "id")
			t.ForeignID("account_id").Nullable()
			t.String("code").Length(50)
			t.String("name").Length(200)
			// Store scaled integers (ten-thousandths of a percent), matching decimal(13,4).
			t.BigInteger("rate")
			t.Unique("entity_id", "code")
			t.Unique("entity_id", "id")
			t.Index("entity_id", "account_id")
			t.Foreign("entity_id", "account_id").References("ifrs_accounts", "entity_id", "id")
		}); err != nil {
			return err
		}
	}
	if err := ensureUnique(ctx, "ifrs_entries", "entity_id", "id"); err != nil {
		return err
	}
	exists, err = schema.HasTable(ctx, "ifrs_applied_vats")
	if err != nil {
		return err
	}
	if !exists {
		if err := schema.Create(ctx, "ifrs_applied_vats", func(t *schema.Blueprint) {
			t.ID()
			t.ForeignID("entity_id").References("ifrs_entities", "id")
			t.ForeignID("entry_id")
			t.ForeignID("vat_id")
			t.BigInteger("amount")
			t.Index("entity_id", "entry_id")
			t.Index("entity_id", "vat_id")
			t.Foreign("entity_id", "entry_id").References("ifrs_entries", "entity_id", "id")
			t.Foreign("entity_id", "vat_id").References("ifrs_vats", "entity_id", "id")
		}); err != nil {
			return err
		}
	}
	for _, col := range []string{"vat_id", "folio_account_id", "line_entry_id"} {
		if err := ensureNullableForeignID(ctx, "ifrs_entries", col); err != nil {
			return err
		}
		if err := ensureIndex(ctx, "ifrs_entries", "entity_id", col); err != nil {
			return err
		}
	}
	for _, fk := range []struct {
		cols  []string
		table string
	}{
		{[]string{"entity_id", "vat_id"}, "ifrs_vats"},
		{[]string{"entity_id", "folio_account_id"}, "ifrs_accounts"},
		{[]string{"entity_id", "line_entry_id"}, "ifrs_entries"},
	} {
		if err := ensureForeignKey(ctx, "ifrs_entries", fk.cols, fk.table, []string{"entity_id", "id"}); err != nil {
			return err
		}
	}
	return nil
}

func createBalances(ctx context.Context) error {
	exists, err := schema.HasTable(ctx, "ifrs_balances")
	if err != nil {
		return err
	}
	if !exists {
		if err := schema.Create(ctx, "ifrs_balances", func(t *schema.Blueprint) {
			t.ID()
			t.ForeignID("entity_id").References("ifrs_entities", "id")
			t.ForeignID("account_id")
			t.ForeignID("period_id")
			t.String("transaction_type").Length(16)
			t.String("date").Length(10)
			t.String("reference").Length(100)
			t.String("balance_type").Length(1)
			// Store scaled integers, so SQLite never coerces money to floating point.
			t.BigInteger("amount")
			t.Check("ifrs_balances_type", "balance_type IN ('D', 'C')")
			t.Check("ifrs_balances_amount", "amount >= 0")
			t.Index("entity_id", "period_id", "account_id")
			t.Foreign("entity_id", "account_id").References("ifrs_accounts", "entity_id", "id")
			t.Foreign("entity_id", "period_id").References("ifrs_periods", "entity_id", "id")
		}); err != nil {
			return err
		}
		return nil
	}
	exists, err = schema.HasIndex(ctx, "ifrs_balances", "entity_id", "period_id", "account_id")
	if err != nil {
		return err
	}
	if !exists {
		if err := schema.Alter(ctx, "ifrs_balances", func(t *schema.Blueprint) {
			t.Index("entity_id", "period_id", "account_id")
		}); err != nil {
			return err
		}
	}
	keys, err := db.From(ctx).Schema().ForeignKeys(ctx, "ifrs_balances")
	if err != nil {
		return err
	}
	hasAccountFK := false
	hasPeriodFK := false
	for _, key := range keys {
		if slices.Equal(key.Columns, []string{"entity_id", "account_id"}) && key.ForeignTable == "ifrs_accounts" && slices.Equal(key.ForeignColumns, []string{"entity_id", "id"}) {
			hasAccountFK = true
		}
		if slices.Equal(key.Columns, []string{"entity_id", "period_id"}) && key.ForeignTable == "ifrs_periods" && slices.Equal(key.ForeignColumns, []string{"entity_id", "id"}) {
			hasPeriodFK = true
		}
	}
	if !hasAccountFK {
		if err := schema.Alter(ctx, "ifrs_balances", func(t *schema.Blueprint) {
			t.Foreign("entity_id", "account_id").References("ifrs_accounts", "entity_id", "id")
		}); err != nil {
			return err
		}
	}
	if !hasPeriodFK {
		if err := schema.Alter(ctx, "ifrs_balances", func(t *schema.Blueprint) {
			t.Foreign("entity_id", "period_id").References("ifrs_periods", "entity_id", "id")
		}); err != nil {
			return err
		}
	}
	return nil
}

func updateReportingPeriods(ctx context.Context) error {
	exists, err := schema.HasColumn(ctx, "ifrs_entities", "year_start")
	if err != nil {
		return err
	}
	if !exists {
		if err := schema.Alter(ctx, "ifrs_entities", func(t *schema.Blueprint) {
			t.Integer("year_start").Default(1)
		}); err != nil {
			return err
		}
	}

	type periodCol struct {
		name string
		add  func(*schema.Blueprint)
	}
	cols := []periodCol{
		{"calendar_year", func(t *schema.Blueprint) { t.Integer("calendar_year").Nullable() }},
		{"period_count", func(t *schema.Blueprint) { t.Integer("period_count").Default(0) }},
		{"status", func(t *schema.Blueprint) { t.String("status").Length(16).Default(string(PeriodOpen)) }},
		{"closing_date", func(t *schema.Blueprint) { t.String("closing_date").Length(10).Nullable() }},
	}
	for _, col := range cols {
		exists, err = schema.HasColumn(ctx, "ifrs_periods", col.name)
		if err != nil {
			return err
		}
		if !exists {
			if err := schema.Alter(ctx, "ifrs_periods", col.add); err != nil {
				return err
			}
		}
	}

	if _, err := db.Table("ifrs_periods").
		WhereEq("closed", true).
		WhereEq("status", string(PeriodOpen)).
		Update(ctx, db.Values{"status": string(PeriodClosed)}); err != nil {
		return err
	}

	var periods []Period
	if err := db.Table("ifrs_periods").OrderBy("entity_id").OrderBy("id").GetInto(ctx, &periods); err != nil {
		return err
	}
	maxCount := make(map[int64]int)
	for _, p := range periods {
		if p.PeriodCount > maxCount[p.EntityID] {
			maxCount[p.EntityID] = p.PeriodCount
		}
	}
	for _, p := range periods {
		if p.PeriodCount == 0 {
			next := maxCount[p.EntityID] + 1
			maxCount[p.EntityID] = next
			if _, err := db.Table("ifrs_periods").WhereEq("id", p.ID).Update(ctx, db.Values{"period_count": next}); err != nil {
				return err
			}
		}
	}

	exists, err = schema.HasUnique(ctx, "ifrs_periods", "entity_id", "calendar_year")
	if err != nil {
		return err
	}
	if !exists {
		return schema.Alter(ctx, "ifrs_periods", func(t *schema.Blueprint) {
			t.Unique("entity_id", "calendar_year")
		})
	}
	return nil
}

func createAssignments(ctx context.Context) error {
	for _, col := range []struct {
		name string
		add  func(*schema.Blueprint)
	}{
		{"type", func(t *schema.Blueprint) { t.String("type").Length(16).Nullable() }},
		{"main_account_id", func(t *schema.Blueprint) { t.ForeignID("main_account_id").Nullable() }},
	} {
		exists, err := schema.HasColumn(ctx, "ifrs_journals", col.name)
		if err != nil {
			return err
		}
		if !exists {
			if err := schema.Alter(ctx, "ifrs_journals", col.add); err != nil {
				return err
			}
		}
	}
	exists, err := schema.HasIndex(ctx, "ifrs_journals", "entity_id", "main_account_id")
	if err != nil {
		return err
	}
	if !exists {
		if err := schema.Alter(ctx, "ifrs_journals", func(t *schema.Blueprint) { t.Index("entity_id", "main_account_id") }); err != nil {
			return err
		}
	}
	hasJournalMainFK, err := hasForeignKey(ctx, "ifrs_journals", []string{"entity_id", "main_account_id"}, "ifrs_accounts", []string{"entity_id", "id"})
	if err != nil {
		return err
	}
	if !hasJournalMainFK {
		if err := schema.Alter(ctx, "ifrs_journals", func(t *schema.Blueprint) {
			t.Foreign("entity_id", "main_account_id").References("ifrs_accounts", "entity_id", "id")
		}); err != nil {
			return err
		}
	}

	exists, err = schema.HasTable(ctx, "ifrs_assignments")
	if err != nil {
		return err
	}
	if !exists {
		if err := schema.Create(ctx, "ifrs_assignments", func(t *schema.Blueprint) {
			t.ID()
			t.ForeignID("entity_id").References("ifrs_entities", "id")
			t.ForeignID("transaction_id")
			t.ForeignID("cleared_id")
			t.String("cleared_type").Length(32)
			t.String("date").Length(10)
			// Store scaled integers, so SQLite never coerces money to floating point.
			t.BigInteger("amount")
			t.Check("ifrs_assignments_amount", "amount > 0")
			t.Check("ifrs_assignments_cleared_type", "cleared_type = '"+ClearedTransaction+"'")
		}); err != nil {
			return err
		}
	}
	for _, cols := range [][]string{{"entity_id", "transaction_id"}, {"entity_id", "cleared_id"}} {
		idxExists, err := schema.HasIndex(ctx, "ifrs_assignments", cols...)
		if err != nil {
			return err
		}
		if !idxExists {
			if err := schema.Alter(ctx, "ifrs_assignments", func(t *schema.Blueprint) { t.Index(cols...) }); err != nil {
				return err
			}
		}
		fkExists, err := hasForeignKey(ctx, "ifrs_assignments", cols, "ifrs_journals", []string{"entity_id", "id"})
		if err != nil {
			return err
		}
		if !fkExists {
			if err := schema.Alter(ctx, "ifrs_assignments", func(t *schema.Blueprint) {
				t.Foreign(cols...).References("ifrs_journals", "entity_id", "id")
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

func createClosingRatesAndTransactions(ctx context.Context) error {
	exists, err := schema.HasTable(ctx, "ifrs_closing_rates")
	if err != nil {
		return err
	}
	if !exists {
		if err := schema.Create(ctx, "ifrs_closing_rates", func(t *schema.Blueprint) {
			t.ID()
			t.ForeignID("entity_id").References("ifrs_entities", "id")
			t.ForeignID("period_id")
			t.ForeignID("exchange_rate_id")
		}); err != nil {
			return err
		}
	}
	for _, ref := range []struct {
		cols     []string
		refTable string
		refCols  []string
	}{
		{[]string{"entity_id", "period_id"}, "ifrs_periods", []string{"entity_id", "id"}},
		{[]string{"entity_id", "exchange_rate_id"}, "ifrs_exchange_rates", []string{"entity_id", "id"}},
	} {
		if err := ensureIndex(ctx, "ifrs_closing_rates", ref.cols...); err != nil {
			return err
		}
		if err := ensureCompositeFK(ctx, "ifrs_closing_rates", ref.cols, ref.refTable, ref.refCols); err != nil {
			return err
		}
	}

	exists, err = schema.HasTable(ctx, "ifrs_closing_transactions")
	if err != nil {
		return err
	}
	if !exists {
		if err := schema.Create(ctx, "ifrs_closing_transactions", func(t *schema.Blueprint) {
			t.ID()
			t.ForeignID("entity_id").References("ifrs_entities", "id")
			t.ForeignID("period_id")
			t.ForeignID("transaction_id")
			t.ForeignID("currency_id")
		}); err != nil {
			return err
		}
	}
	for _, ref := range []struct {
		cols     []string
		refTable string
		refCols  []string
	}{
		{[]string{"entity_id", "period_id"}, "ifrs_periods", []string{"entity_id", "id"}},
		{[]string{"entity_id", "transaction_id"}, "ifrs_journals", []string{"entity_id", "id"}},
		{[]string{"entity_id", "currency_id"}, "ifrs_currencies", []string{"entity_id", "id"}},
	} {
		if err := ensureIndex(ctx, "ifrs_closing_transactions", ref.cols...); err != nil {
			return err
		}
		if err := ensureCompositeFK(ctx, "ifrs_closing_transactions", ref.cols, ref.refTable, ref.refCols); err != nil {
			return err
		}
	}
	return nil
}

func addAssignmentForexAccount(ctx context.Context) error {
	if err := ensureNullableForeignID(ctx, "ifrs_assignments", "forex_account_id"); err != nil {
		return err
	}
	if err := ensureIndex(ctx, "ifrs_assignments", "entity_id", "forex_account_id"); err != nil {
		return err
	}
	return ensureCompositeFK(ctx, "ifrs_assignments", []string{"entity_id", "forex_account_id"}, "ifrs_accounts", []string{"entity_id", "id"})
}
