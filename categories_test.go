package ifrs_test

import (
	"context"
	"errors"
	ifrs "github.com/saidey/laravel-go-ifrs"
	"go.laravel.com/db"
	"go.laravel.com/db/mysql"
	"go.laravel.com/db/sqlite"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCategoryAssignment(t *testing.T) {
	ctx := database(t, false)
	b := setup(t, ctx)
	other := setup(t, ctx)
	category, err := b.ledger.CreateCategory(ctx, "Banks", ifrs.Bank)
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := other.ledger.CreateCategory(ctx, "Other", ifrs.Bank)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, "UPDATE ifrs_accounts SET category_id = ? WHERE id = ?", foreign.ID, b.bank.ID); err == nil {
		t.Fatal("cross-entity update succeeded")
	}
	if err := b.ledger.AssignCategory(ctx, b.bank.ID, category.ID); err != nil {
		t.Fatal(err)
	}
	var got ifrs.Account
	if err := db.Table("ifrs_accounts").WhereEq("id", b.bank.ID).FirstInto(ctx, &got); err != nil || got.CategoryID == nil || *got.CategoryID != category.ID {
		t.Fatalf("assigned account = %+v, %v", got, err)
	}
	for _, tt := range []struct {
		account, category int64
		want              error
	}{{b.revenue.ID, category.ID, ifrs.ErrCategoryType}, {b.bank.ID, foreign.ID, ifrs.ErrNotFound}, {other.bank.ID, category.ID, ifrs.ErrNotFound}} {
		if err := b.ledger.AssignCategory(ctx, tt.account, tt.category); !errors.Is(err, tt.want) {
			t.Errorf("assignment error = %v, want %v", err, tt.want)
		}
	}
	if err := b.ledger.AssignCategory(ctx, b.bank.ID, 0); err != nil {
		t.Fatal(err)
	}
	got = ifrs.Account{}
	if err := db.Table("ifrs_accounts").WhereEq("id", b.bank.ID).FirstInto(ctx, &got); err != nil || got.CategoryID != nil {
		t.Fatalf("cleared account = %+v, %v", got, err)
	}
	if _, err := b.ledger.CreateCategory(ctx, "invalid", ifrs.AccountType("bad")); !errors.Is(err, ifrs.ErrInvalid) {
		t.Fatalf("invalid type: %v", err)
	}
}

func TestTypedPostingRejectsAccountTypes(t *testing.T) {
	ctx := database(t, true)
	b := setup(t, ctx)
	j := b.sale(t, "typed")
	j.Type = ifrs.CashSale
	j.MainAccountID = b.bank.ID
	if _, err := b.ledger.Post(ctx, j); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name string
		kind ifrs.TransactionType
		main int64
		want error
	}{
		{"main", ifrs.ClientInvoice, b.bank.ID, ifrs.ErrMainAccount},
		{"line", ifrs.CashPurchase, b.bank.ID, ifrs.ErrLineAccount},
		{"unknown", ifrs.TransactionType("bad"), b.bank.ID, ifrs.ErrInvalid},
		{"missing main", ifrs.CashSale, 0, ifrs.ErrInvalid},
		{"absent main", ifrs.CashSale, 999999, ifrs.ErrMissingMainAccount},
	} {
		t.Run(tt.name, func(t *testing.T) {
			j.Reference = tt.name
			j.Type = tt.kind
			j.MainAccountID = tt.main
			_, err := b.ledger.Post(ctx, j)
			if !errors.Is(err, tt.want) {
				t.Fatalf("error = %v, want %v", err, tt.want)
			}
			if tt.name == "main" && (!strings.Contains(err.Error(), "line 1") || !strings.Contains(err.Error(), "RECEIVABLE")) {
				t.Fatalf("main details: %v", err)
			}
			if tt.name == "line" && (!strings.Contains(err.Error(), "line 2") || !strings.Contains(err.Error(), "OPERATING_EXPENSE")) {
				t.Fatalf("line details: %v", err)
			}
		})
	}
	j.Type = ifrs.CashSale
	j.MainAccountID = b.bank.ID
	j.Lines = append(j.Lines, j.Lines[0])
	j.Lines[0].Debit = 0
	j.Lines[0].Credit = 0
	// Keep the journal balanced and each line valid while duplicating the main account.
	j.Lines[0].Debit = 1
	j.Lines[2].Debit--
	if _, err := b.ledger.Post(ctx, j); !errors.Is(err, ifrs.ErrDuplicateMainAccount) {
		t.Fatalf("duplicate main: %v", err)
	}
	if n := count(t, ctx, "ifrs_journals", b.entity.ID); n != 1 {
		t.Fatalf("journals = %d", n)
	}
	if n := count(t, ctx, "ifrs_entries", b.entity.ID); n != 2 {
		t.Fatalf("entries = %d", n)
	}
}

func TestCategoriesMigrationUpgradesExistingBooks(t *testing.T) {
	conn, err := db.Open(db.Config{URL: "sqlite:" + filepath.ToSlash(filepath.Join(t.TempDir(), "upgrade.sqlite"))}, sqlite.Driver)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx := conn.Context(context.Background())
	migrations := ifrs.Migrations()
	if _, err := (db.Migrator{DB: conn, Migrations: migrations[:1]}).Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	b := setup(t, ctx)
	if _, err := (db.Migrator{DB: conn, Migrations: migrations}).Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	category, err := b.ledger.CreateCategory(ctx, "Banks", ifrs.Bank)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.ledger.AssignCategory(ctx, b.bank.ID, category.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ledger.Post(ctx, b.sale(t, "after-upgrade")); err != nil {
		t.Fatal(err)
	}
}

func TestMySQLCategoryMigrationRetry(t *testing.T) {
	url := os.Getenv("IFRS_TEST_MYSQL_RETRY_URL")
	if url == "" {
		t.Skip("requires a dedicated empty MySQL database")
	}
	conn, err := db.Open(db.Config{URL: url}, mysql.Driver)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx := conn.Context(context.Background())
	migrations := ifrs.Migrations()
	if _, err := (db.Migrator{DB: conn, Migrations: migrations[:1]}).Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	b, other := setup(t, ctx), setup(t, ctx)
	for _, statement := range []string{
		"CREATE TABLE ifrs_categories (id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY, entity_id BIGINT UNSIGNED NOT NULL, name VARCHAR(200) NOT NULL, type VARCHAR(32) NOT NULL, CONSTRAINT ifrs_categories_entity_fk FOREIGN KEY (entity_id) REFERENCES ifrs_entities(id))",
		"CREATE UNIQUE INDEX ifrs_categories_entity_id_id_unique ON ifrs_categories (entity_id, id)",
		"ALTER TABLE ifrs_accounts ADD COLUMN category_id BIGINT UNSIGNED NULL",
	} {
		if _, err := db.Exec(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	result, err := db.Exec(ctx, "INSERT INTO ifrs_categories (entity_id, name, type) VALUES (?, ?, ?)", other.entity.ID, "Other", "BANK")
	if err != nil {
		t.Fatal(err)
	}
	categoryID, err := result.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, "UPDATE ifrs_accounts SET category_id = ? WHERE id = ?", categoryID, b.bank.ID); err != nil {
		t.Fatal(err)
	}
	if err := migrations[1].Run(ctx); err == nil {
		t.Fatal("expected foreign key creation to fail for invalid existing data")
	}
	if _, err := db.Exec(ctx, "UPDATE ifrs_accounts SET category_id = NULL WHERE id = ?", b.bank.ID); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := migrations[1].Run(ctx); err != nil {
			t.Fatalf("retry %d: %v", i, err)
		}
	}
	if _, err := db.Exec(ctx, "UPDATE ifrs_accounts SET category_id = ? WHERE id = ?", categoryID, b.bank.ID); err == nil {
		t.Fatal("cross-entity update succeeded after retry")
	}
}
