package ifrs_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	ifrs "github.com/saidey/laravel-go-ifrs"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
)

func TestRecyclingUpgradeAndRetry(t *testing.T) {
	conn, err := db.Open(db.Config{URL: "sqlite:" + filepath.ToSlash(filepath.Join(t.TempDir(), "upgrade.sqlite"))}, sqlite.Driver)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx := conn.Context(context.Background())
	migrations := ifrs.Migrations()
	if _, err := (db.Migrator{DB: conn, Migrations: migrations[:2]}).Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, "INSERT INTO ifrs_entities (name, currency) VALUES (?, ?)", "Existing", "USD"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := migrations[2].Run(ctx); err != nil {
			t.Fatalf("run %d: %v", i, err)
		}
	}
	var entity ifrs.Entity
	if err := db.Table("ifrs_entities").WhereEq("name", "Existing").FirstInto(ctx, &entity); err != nil || entity.DeletedAt != nil {
		t.Fatalf("existing entity: %+v %v", entity, err)
	}
}

func TestRecyclingReadVisibility(t *testing.T) {
	ctx := database(t, false)
	b := setup(t, ctx)
	if _, err := b.ledger.Post(ctx, b.sale(t, "history")); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, "UPDATE ifrs_accounts SET deleted_at = CURRENT_TIMESTAMP WHERE id = ?", b.bank.ID); err != nil {
		t.Fatal(err)
	}
	if err := b.ledger.AssignCategory(ctx, b.bank.ID, 0); !errors.Is(err, ifrs.ErrNotFound) {
		t.Fatalf("deleted account: %v", err)
	}
	if _, err := db.Exec(ctx, "UPDATE ifrs_entities SET deleted_at = CURRENT_TIMESTAMP WHERE id = ?", b.entity.ID); err != nil {
		t.Fatal(err)
	}
	report, err := b.ledger.TrialBalance(ctx, "2026-12-31")
	if err != nil || len(report.Rows) != 2 || report.TotalDebit == 0 || report.TotalDebit != report.TotalCredit {
		t.Fatalf("financial history: %+v %v", report, err)
	}
}

func TestRecyclingMigrationDatabase(t *testing.T) {
	ctx := database(t, false)
	for i := 0; i < 2; i++ {
		if err := ifrs.Migrations()[2].Run(ctx); err != nil {
			t.Fatalf("run %d: %v", i, err)
		}
	}
	b := setup(t, ctx)
	if _, err := db.Exec(ctx, "INSERT INTO ifrs_recycled_objects (entity_id, recyclable_type, recyclable_id) VALUES (?, ?, ?)", b.entity.ID, "account", b.bank.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, "INSERT INTO ifrs_recycled_objects (entity_id, recyclable_type, recyclable_id) VALUES (?, ?, ?)", int64(99999999), "account", b.bank.ID); err == nil {
		t.Fatal("missing entity accepted")
	}
}
