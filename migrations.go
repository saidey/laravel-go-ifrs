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
	return []db.Migration{{Name: "2026_12_03_000001_create_go_ifrs_tables", Run: createTables}, {Name: "2026_12_06_000002_create_categories", Run: createCategories}, {Name: "2026_12_06_000003_add_recycling", Run: addRecycling}}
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
	keys, err := db.From(ctx).Schema().ForeignKeys(ctx, "ifrs_accounts")
	if err != nil {
		return err
	}
	for _, key := range keys {
		if slices.Equal(key.Columns, []string{"entity_id", "category_id"}) && key.ForeignTable == "ifrs_categories" && slices.Equal(key.ForeignColumns, []string{"entity_id", "id"}) {
			return nil
		}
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
