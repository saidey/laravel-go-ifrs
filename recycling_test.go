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
	if err := db.Table("ifrs_entities").Select("id", "name", "currency", "deleted_at").WhereEq("name", "Existing").FirstInto(ctx, &entity); err != nil || entity.DeletedAt != nil {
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

func TestRecyclingGuardParity(t *testing.T) {
	ctx := database(t, false)
	b := setup(t, ctx)

	unusedAcct, err := b.ledger.CreateAccount(ctx, "1010", "Petty Cash", ifrs.Bank)
	if err != nil {
		t.Fatal(err)
	}
	balancedAcct, err := b.ledger.CreateAccount(ctx, "1020", "Clearing", ifrs.Bank)
	if err != nil {
		t.Fatal(err)
	}
	openingBalanceAcct, err := b.ledger.CreateAccount(ctx, "1030", "Opening Only", ifrs.Bank)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.ledger.CreateBalance(ctx, ifrs.Balance{
		AccountID:   openingBalanceAcct.ID,
		PeriodID:    b.period.ID,
		BalanceType: ifrs.BalanceDebit,
		Amount:      amount(t, "100"),
	}); err != nil {
		t.Fatal(err)
	}
	postedJournalID, err := b.ledger.Post(ctx, b.sale(t, "guard-posted"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.ledger.Post(ctx, ifrs.Journal{
		Reference: "guard-balanced",
		Date:      "2026-12-03",
		Narration: "Zero net balance",
		Lines: []ifrs.Line{
			{AccountID: balancedAcct.ID, Debit: amount(t, "50")},
			{AccountID: balancedAcct.ID, Credit: amount(t, "50")},
		},
	}); err != nil {
		t.Fatal(err)
	}
	var entryRow struct {
		ID int64 `json:"id"`
	}
	if err := db.Table("ifrs_entries").WhereEq("entity_id", b.entity.ID).WhereEq("journal_id", postedJournalID).Select("id").FirstInto(ctx, &entryRow); err != nil {
		t.Fatal(err)
	}
	unpostedJournalID, err := db.Table("ifrs_journals").InsertGetID(ctx, db.Values{
		"entity_id": b.entity.ID,
		"period_id": b.period.ID,
		"reference": "guard-unposted",
		"date":      "2026-12-03",
		"narration": "Draft",
	})
	if err != nil {
		t.Fatal(err)
	}
	cat, err := b.ledger.CreateCategory(ctx, "Cash", ifrs.Bank)
	if err != nil {
		t.Fatal(err)
	}
	sparePeriod, err := b.ledger.OpenPeriod(ctx, "2027-01-01", "2028-01-01")
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name    string
		obj     ifrs.Recyclable
		wantErr error
	}{
		{name: "account without entries allowed", obj: ifrs.Recyclable{Type: ifrs.RecyclableAccount, ID: unusedAcct.ID}},
		{name: "account with balance refused", obj: ifrs.Recyclable{Type: ifrs.RecyclableAccount, ID: b.bank.ID}, wantErr: ifrs.ErrHangingTransactions},
		{name: "account with opening balance refused", obj: ifrs.Recyclable{Type: ifrs.RecyclableAccount, ID: openingBalanceAcct.ID}, wantErr: ifrs.ErrHangingTransactions},
		{name: "account with zero-net entries refused", obj: ifrs.Recyclable{Type: ifrs.RecyclableAccount, ID: balancedAcct.ID}, wantErr: ifrs.ErrHangingTransactions},
		{name: "unposted journal allowed", obj: ifrs.Recyclable{Type: ifrs.RecyclableJournal, ID: unpostedJournalID}},
		{name: "posted journal refused", obj: ifrs.Recyclable{Type: ifrs.RecyclableJournal, ID: postedJournalID}, wantErr: ifrs.ErrPostedTransaction},
		{name: "posted entry refused", obj: ifrs.Recyclable{Type: ifrs.RecyclableEntry, ID: entryRow.ID}, wantErr: ifrs.ErrPostedTransaction},
		{name: "category allowed", obj: ifrs.Recyclable{Type: ifrs.RecyclableCategory, ID: cat.ID}},
		{name: "period allowed", obj: ifrs.Recyclable{Type: ifrs.RecyclablePeriod, ID: sparePeriod.ID}},
	}

	for _, tc := range cases {
		t.Run(tc.name+"/delete", func(t *testing.T) {
			err := b.ledger.Delete(ctx, tc.obj, nil)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("Delete(%+v) = %v, want %v", tc.obj, err, tc.wantErr)
			}
		})
		t.Run(tc.name+"/destroy", func(t *testing.T) {
			err := b.ledger.Destroy(ctx, tc.obj, nil)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("Destroy(%+v) = %v, want %v", tc.obj, err, tc.wantErr)
			}
		})
	}
}

func TestRecyclingRoundTripAndDestroy(t *testing.T) {
	ctx := database(t, false)
	b := setup(t, ctx)
	cat, err := b.ledger.CreateCategory(ctx, "Operating Bank", ifrs.Bank)
	if err != nil {
		t.Fatal(err)
	}
	acct, err := b.ledger.CreateAccount(ctx, "1050", "Savings", ifrs.Bank)
	if err != nil {
		t.Fatal(err)
	}
	userID := int64(42)

	// Delete -> hidden by default -> restore round-trip (account).
	if err := b.ledger.Delete(ctx, ifrs.Recyclable{Type: ifrs.RecyclableAccount, ID: acct.ID}, &userID); err != nil {
		t.Fatal(err)
	}
	var recycled ifrs.RecycledObject
	if err := db.Table("ifrs_recycled_objects").
		WhereEq("entity_id", b.entity.ID).
		WhereEq("recyclable_type", string(ifrs.RecyclableAccount)).
		WhereEq("recyclable_id", acct.ID).
		FirstInto(ctx, &recycled); err != nil {
		t.Fatal(err)
	}
	if recycled.UserID == nil || *recycled.UserID != userID || recycled.DestroyedAt != nil || recycled.DeletedAt != nil {
		t.Fatalf("unexpected recycled row: %+v", recycled)
	}
	if err := b.ledger.AssignCategory(ctx, acct.ID, cat.ID); !errors.Is(err, ifrs.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for deleted account, got %v", err)
	}
	if err := b.ledger.Restore(ctx, ifrs.Recyclable{Type: ifrs.RecyclableAccount, ID: acct.ID}); err != nil {
		t.Fatal(err)
	}
	if err := db.Table("ifrs_recycled_objects").WhereEq("entity_id", b.entity.ID).WhereEq("id", recycled.ID).FirstInto(ctx, &recycled); err != nil {
		t.Fatal(err)
	}
	if recycled.DeletedAt == nil {
		t.Fatal("expected recycled row to be marked deleted after restore")
	}
	if err := b.ledger.AssignCategory(ctx, acct.ID, cat.ID); err != nil {
		t.Fatalf("AssignCategory after restore: %v", err)
	}

	// Entity delete -> restore round-trip.
	if err := b.ledger.Delete(ctx, ifrs.Recyclable{Type: ifrs.RecyclableEntity, ID: b.entity.ID}, nil); err != nil {
		t.Fatal(err)
	}
	if err := b.ledger.AssignCategory(ctx, acct.ID, 0); !errors.Is(err, ifrs.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for deleted entity, got %v", err)
	}
	if err := b.ledger.Restore(ctx, ifrs.Recyclable{Type: ifrs.RecyclableEntity, ID: b.entity.ID}); err != nil {
		t.Fatal(err)
	}
	if err := b.ledger.AssignCategory(ctx, acct.ID, 0); err != nil {
		t.Fatalf("AssignCategory after entity restore: %v", err)
	}

	// Destroy keeps the row in the database, sets destroyed_at, and blocks restore.
	if err := b.ledger.Destroy(ctx, ifrs.Recyclable{Type: ifrs.RecyclableAccount, ID: acct.ID}, &userID); err != nil {
		t.Fatal(err)
	}
	var destroyedRow ifrs.Account
	if err := db.Table("ifrs_accounts").WhereEq("entity_id", b.entity.ID).WhereEq("id", acct.ID).FirstInto(ctx, &destroyedRow); err != nil {
		t.Fatalf("destroyed account should not be physically removed: %v", err)
	}
	if destroyedRow.DeletedAt == nil {
		t.Fatal("expected deleted_at to be set on destroyed account")
	}
	var destroyedRecycled ifrs.RecycledObject
	if err := db.Table("ifrs_recycled_objects").
		WhereEq("entity_id", b.entity.ID).
		WhereEq("recyclable_type", string(ifrs.RecyclableAccount)).
		WhereEq("recyclable_id", acct.ID).
		WhereNull("deleted_at").
		OrderByDesc("id").
		FirstInto(ctx, &destroyedRecycled); err != nil {
		t.Fatal(err)
	}
	if destroyedRecycled.DestroyedAt == nil {
		t.Fatal("expected destroyed_at to be set on recycled object")
	}
	if err := b.ledger.Restore(ctx, ifrs.Recyclable{Type: ifrs.RecyclableAccount, ID: acct.ID}); !errors.Is(err, ifrs.ErrDestroyed) {
		t.Fatalf("expected ErrDestroyed, got %v", err)
	}
}

func TestRecyclingEntityIsolation(t *testing.T) {
	ctx := database(t, false)
	a := setup(t, ctx)
	bEntity, err := ifrs.CreateEntity(ctx, "Other Entity", "EUR")
	if err != nil {
		t.Fatal(err)
	}
	bLedger := ifrs.ForEntity(bEntity.ID)
	bAcct, err := bLedger.CreateAccount(ctx, "1000", "Other Bank", ifrs.Bank)
	if err != nil {
		t.Fatal(err)
	}
	bCat, err := bLedger.CreateCategory(ctx, "Other Cat", ifrs.Bank)
	if err != nil {
		t.Fatal(err)
	}
	bPeriod, err := bLedger.OpenPeriod(ctx, "2026-01-01", "2027-01-01")
	if err != nil {
		t.Fatal(err)
	}

	targets := []ifrs.Recyclable{
		{Type: ifrs.RecyclableEntity, ID: bEntity.ID},
		{Type: ifrs.RecyclableAccount, ID: bAcct.ID},
		{Type: ifrs.RecyclableCategory, ID: bCat.ID},
		{Type: ifrs.RecyclablePeriod, ID: bPeriod.ID},
	}
	for _, target := range targets {
		if err := a.ledger.Delete(ctx, target, nil); !errors.Is(err, ifrs.ErrNotFound) {
			t.Fatalf("entity A Delete(%+v) = %v, want ErrNotFound", target, err)
		}
		if err := a.ledger.Destroy(ctx, target, nil); !errors.Is(err, ifrs.ErrNotFound) {
			t.Fatalf("entity A Destroy(%+v) = %v, want ErrNotFound", target, err)
		}
	}

	if err := bLedger.Delete(ctx, ifrs.Recyclable{Type: ifrs.RecyclableAccount, ID: bAcct.ID}, nil); err != nil {
		t.Fatal(err)
	}
	if err := a.ledger.Restore(ctx, ifrs.Recyclable{Type: ifrs.RecyclableAccount, ID: bAcct.ID}); !errors.Is(err, ifrs.ErrNotFound) {
		t.Fatalf("entity A Restore(B's account) = %v, want ErrNotFound", err)
	}
	var acct ifrs.Account
	if err := db.Table("ifrs_accounts").WhereEq("entity_id", bEntity.ID).WhereEq("id", bAcct.ID).FirstInto(ctx, &acct); err != nil {
		t.Fatal(err)
	}
	if acct.DeletedAt == nil {
		t.Fatal("entity A restore should not have modified entity B's account")
	}
}

func TestRecyclingAtomicity(t *testing.T) {
	ctx := database(t, true)
	b := setup(t, ctx)
	acct, err := b.ledger.CreateAccount(ctx, "1090", "Atomic", ifrs.Bank)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := db.Exec(ctx, "CREATE TRIGGER fail_recycled_insert BEFORE INSERT ON ifrs_recycled_objects BEGIN SELECT RAISE(ABORT, 'insert failed'); END;"); err != nil {
		t.Fatal(err)
	}
	if err := b.ledger.Delete(ctx, ifrs.Recyclable{Type: ifrs.RecyclableAccount, ID: acct.ID}, nil); err == nil {
		t.Fatal("expected Delete to fail when recycled_objects insert fails")
	}
	var row ifrs.Account
	if err := db.Table("ifrs_accounts").WhereEq("entity_id", b.entity.ID).WhereEq("id", acct.ID).FirstInto(ctx, &row); err != nil {
		t.Fatal(err)
	}
	if row.DeletedAt != nil {
		t.Fatal("soft delete was not rolled back after recycled_objects insert failure")
	}
	if err := b.ledger.Destroy(ctx, ifrs.Recyclable{Type: ifrs.RecyclableAccount, ID: acct.ID}, nil); err == nil {
		t.Fatal("expected Destroy to fail when recycled_objects insert fails")
	}
	if err := db.Table("ifrs_accounts").WhereEq("entity_id", b.entity.ID).WhereEq("id", acct.ID).FirstInto(ctx, &row); err != nil {
		t.Fatal(err)
	}
	if row.DeletedAt != nil {
		t.Fatal("destroy soft delete was not rolled back after recycled_objects insert failure")
	}
	if _, err := db.Exec(ctx, "DROP TRIGGER fail_recycled_insert"); err != nil {
		t.Fatal(err)
	}

	// Verify Restore rolls back if marking the recycled row fails.
	if err := b.ledger.Delete(ctx, ifrs.Recyclable{Type: ifrs.RecyclableAccount, ID: acct.ID}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, "CREATE TRIGGER fail_recycled_update BEFORE UPDATE ON ifrs_recycled_objects BEGIN SELECT RAISE(ABORT, 'update failed'); END;"); err != nil {
		t.Fatal(err)
	}
	if err := b.ledger.Restore(ctx, ifrs.Recyclable{Type: ifrs.RecyclableAccount, ID: acct.ID}); err == nil {
		t.Fatal("expected Restore to fail when recycled_objects update fails")
	}
	if err := db.Table("ifrs_accounts").WhereEq("entity_id", b.entity.ID).WhereEq("id", acct.ID).FirstInto(ctx, &row); err != nil {
		t.Fatal(err)
	}
	if row.DeletedAt == nil {
		t.Fatal("restore was not rolled back after recycled_objects update failure")
	}
}
