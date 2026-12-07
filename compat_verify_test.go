package ifrs

import (
	"context"
	"database/sql"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func TestVerifyCompatLedgerChain(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	migrations, err := CompatMigrations("sqlite", CompatOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, migration := range migrations {
		if _, err = db.Exec(migration); err != nil {
			t.Fatal(err)
		}
	}
	date := time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)
	previous := "app-key"
	opts := CompatHashOptions{Precision: -1}
	for i, amount := range []string{"1.00", "2.1250", "1234567890123.1234", "0.00001", "5.000"} {
		id := int64(i + 1)
		row := CompatLedgerRow{EntityID: 1, TransactionID: id, CurrencyID: 1, PostAccount: 2, FolioAccount: 3, PostingDate: date, EntryType: "D", Amount: amount, CreatedAt: date}
		hash, err := CompatLedgerHash(opts, previous, row)
		if err != nil {
			t.Fatal(err)
		}
		_, err = db.Exec(`INSERT INTO ifrs_ledgers (id, entity_id, transaction_id, currency_id, post_account, folio_account, posting_date, entry_type, amount, created_at, hash) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, id, row.EntityID, row.TransactionID, row.CurrencyID, row.PostAccount, row.FolioAccount, date.Format("2006-01-02 15:04:05"), row.EntryType, row.Amount, date.Format("2006-01-02 15:04:05"), hash)
		if err != nil {
			t.Fatal(err)
		}
		previous = hash
	}
	check := func(start, size int64) CompatChainReport {
		t.Helper()
		report, err := VerifyCompatLedgerChain(context.Background(), db, "sqlite", opts, "app-key", start, size)
		if err != nil {
			t.Fatal(err)
		}
		return report
	}
	report := check(1, 2)
	if report.Checked != 5 || report.MismatchID != 0 || len(report.Gaps) != 0 {
		t.Fatalf("valid chain: %+v", report)
	}
	tx, err := db.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	report, err = VerifyCompatLedgerChain(context.Background(), tx, "sqlite", opts, "app-key", 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	if err = tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if report.Checked != 5 || report.MismatchID != 0 || len(report.Gaps) != 0 {
		t.Fatalf("transaction chain: %+v", report)
	}
	if _, err = db.Exec("DELETE FROM ifrs_ledgers WHERE id = 4"); err != nil {
		t.Fatal(err)
	}
	gapRow := CompatLedgerRow{EntityID: 1, TransactionID: 5, CurrencyID: 1, PostAccount: 2, FolioAccount: 3, PostingDate: date, EntryType: "D", Amount: "5", CreatedAt: date}
	gapHash, err := CompatLedgerHash(opts, "app-key", gapRow)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("UPDATE ifrs_ledgers SET hash = ? WHERE id = 5", gapHash); err != nil {
		t.Fatal(err)
	}
	report = check(1, 2)
	if report.Checked != 4 || report.MismatchID != 0 || len(report.Gaps) != 1 || report.Gaps[0] != (CompatChainGap{4, 4}) {
		t.Fatalf("gap chain: %+v", report)
	}
	report = check(2, 1)
	if report.Checked != 3 || report.MismatchID != 0 {
		t.Fatalf("starting within chain: %+v", report)
	}
	if _, err = db.Exec("UPDATE ifrs_ledgers SET amount = 99 WHERE id = 2"); err != nil {
		t.Fatal(err)
	}
	report = check(1, 2)
	if report.Checked != 4 || report.MismatchID != 2 || report.ExpectedHash == "" || report.StoredHash == "" || report.ExpectedHash == report.StoredHash {
		t.Fatalf("tampered chain: %+v", report)
	}
	if _, err = db.Exec("DELETE FROM ifrs_ledgers WHERE id < 5"); err != nil {
		t.Fatal(err)
	}
	report = check(1, 1)
	if report.Checked != 1 || report.MismatchID != 0 || len(report.Gaps) != 1 || report.Gaps[0] != (CompatChainGap{1, 4}) {
		t.Fatalf("leading gap: %+v", report)
	}
	if _, err = db.Exec("UPDATE ifrs_ledgers SET id = 12 WHERE id = 5"); err != nil {
		t.Fatal(err)
	}
	report = check(10, 1)
	if report.Checked != 1 || report.MismatchID != 0 || len(report.Gaps) != 1 || report.Gaps[0] != (CompatChainGap{10, 11}) {
		t.Fatalf("leading gap from requested start: %+v", report)
	}
}

func TestVerifyCompatLedgerRowsValidation(t *testing.T) {
	row := CompatLedgerStoredRow{ID: 2, CompatLedgerRow: CompatLedgerRow{Amount: "1.00"}}
	report, err := VerifyCompatLedgerRows([]CompatLedgerStoredRow{row, row}, CompatHashOptions{}, "key", nil)
	if err == nil || report.Checked != 1 {
		t.Fatal("expected unordered IDs to fail")
	}
}
