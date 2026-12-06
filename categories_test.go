package ifrs_test

import (
	"context"
	"errors"
	ifrs "github.com/saidey/laravel-go-ifrs"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"path/filepath"
	"testing"
)

func TestCategoryAssignment(t *testing.T) {
	ctx := database(t, true)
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
		{"absent main", ifrs.CashSale, 999999, ifrs.ErrLineAccount},
	} {
		t.Run(tt.name, func(t *testing.T) {
			j.Reference = tt.name
			j.Type = tt.kind
			j.MainAccountID = tt.main
			if _, err := b.ledger.Post(ctx, j); !errors.Is(err, tt.want) {
				t.Fatalf("error = %v, want %v", err, tt.want)
			}
		})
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
