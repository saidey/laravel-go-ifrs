package ifrs

import (
	"context"
	"go.laravel.com/db"
	"go.laravel.com/schema"
)

// Migrations returns fresh migration definitions for Laravel's migrator.
// Registration is automatic when New() is in laravel.Options.Packages.
func Migrations() []db.Migration {
	return []db.Migration{{Name: "2026_12_03_000001_create_go_ifrs_tables", Run: createTables}, {Name: "2026_12_06_000002_create_categories", Run: createCategories}}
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
	if err := schema.Create(ctx, "ifrs_categories", func(t *schema.Blueprint) {
		t.ID()
		t.ForeignID("entity_id").References("ifrs_entities", "id")
		t.String("name").Length(200)
		t.String("type").Length(32)
		t.Unique("entity_id", "id")
	}); err != nil {
		return err
	}
	return schema.Alter(ctx, "ifrs_accounts", func(t *schema.Blueprint) {
		t.ForeignID("category_id").Nullable().References("ifrs_categories", "id")
	})
}
