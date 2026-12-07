package ifrs

import (
	"context"
	"database/sql"
	"os"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/db/mysql"
	"go.laravel.com/db/postgres"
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

func TestVerifyCompatLedgerChainStoredDecimal(t *testing.T) {
	url := os.Getenv("IFRS_TEST_DATABASE_URL")
	scheme, _, _ := strings.Cut(url, ":")
	var driver db.Driver
	var dialect string
	switch scheme {
	case "mysql", "mariadb":
		driver, dialect = mysql.Driver, "mysql"
	case "postgres", "postgresql":
		driver, dialect = postgres.Driver, "postgres"
	default:
		t.Skip("requires a dedicated PostgreSQL or MySQL test database")
	}
	pool, _, err := driver.Open(db.Config{URL: url})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	conn, err := pool.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	_, err = conn.ExecContext(t.Context(), `
		CREATE TEMPORARY TABLE ifrs_ledgers (
			id BIGINT PRIMARY KEY, entity_id BIGINT, transaction_id BIGINT, currency_id BIGINT,
			vat_id BIGINT, post_account BIGINT, folio_account BIGINT, line_item_id BIGINT,
			posting_date TIMESTAMP, entry_type CHAR(1), amount DECIMAL(20,4), created_at TIMESTAMP, hash CHAR(64)
		)`)
	if err != nil {
		t.Fatal(err)
	}
	// The amount is halfway between two binary64 values. This hash was captured
	// from PHP with precision=-1, which rounds the tie to 9007199254740992.
	_, err = conn.ExecContext(t.Context(), `
		INSERT INTO ifrs_ledgers VALUES (
			1, 1, 2, 3, NULL, 4, 5, NULL, '2024-01-02 00:00:00', 'D', 9007199254740993.0000,
			'2024-01-02 03:04:05', '0ada56cc4954c5b2ee19a665c716fd892f22736e4eda99f204accdb8d103c04a'
		)`)
	if err != nil {
		t.Fatal(err)
	}
	verify := func() CompatChainReport {
		t.Helper()
		report, err := VerifyCompatLedgerChain(t.Context(), conn, dialect, CompatHashOptions{Precision: -1}, "test-key", 1, 1)
		if err != nil {
			t.Fatal(err)
		}
		return report
	}
	if report := verify(); report.Checked != 1 || report.MismatchID != 0 {
		t.Fatalf("stored decimal: %+v", report)
	}
	if _, err := conn.ExecContext(t.Context(), "UPDATE ifrs_ledgers SET amount = 9007199254740993.0001 WHERE id = 1"); err != nil {
		t.Fatal(err)
	}
	if report := verify(); report.Checked != 1 || report.MismatchID != 1 {
		t.Fatalf("changed decimal: %+v", report)
	}
}

func TestVerifyCompatLedgerChainStrict(t *testing.T) {
	for _, tc := range []struct {
		name      string
		change    string
		anchor    string
		wantError bool
	}{
		{"valid", "", "both", false},
		{"valid count only", "", "count", false},
		{"valid hash only", "", "hash", false},
		{"missing anchor", "", "", true},
		{"wrong hash", "", "wrong hash", true},
		{"wrong count", "", "wrong count", true},
		{"leading gap", "DELETE FROM ifrs_ledgers WHERE id = 1", "both", true},
		{"interior gap", "DELETE FROM ifrs_ledgers WHERE id = 2", "both", true},
		{"gap with recomputed hash", "gap with recomputed hash", "count", true},
		{"tail truncation", "DELETE FROM ifrs_ledgers WHERE id = 3", "both", true},
		{"all rows removed", "DELETE FROM ifrs_ledgers", "both", true},
		{"unverified zero predecessor", "UPDATE ifrs_ledgers SET id = 0 WHERE id = 1", "both", true},
		{"unverified negative predecessor", "UPDATE ifrs_ledgers SET id = -1 WHERE id = 1", "both", true},
		{"hash mismatch", "UPDATE ifrs_ledgers SET amount = 9 WHERE id = 2", "both", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			database, err := sql.Open("sqlite", ":memory:")
			if err != nil {
				t.Fatal(err)
			}
			defer database.Close()
			_, err = database.Exec(`CREATE TABLE ifrs_ledgers (
				id INTEGER, entity_id INTEGER, transaction_id INTEGER, currency_id INTEGER,
				vat_id INTEGER, post_account INTEGER, folio_account INTEGER, line_item_id INTEGER,
				posting_date TEXT, entry_type TEXT, amount NUMERIC, created_at TEXT, hash TEXT
			)`)
			if err != nil {
				t.Fatal(err)
			}
			date := time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)
			previous := "test-key"
			for id := int64(1); id <= 3; id++ {
				row := CompatLedgerRow{EntityID: 1, TransactionID: id, CurrencyID: 1, PostAccount: 2, FolioAccount: 3, PostingDate: date, EntryType: "D", Amount: "1", CreatedAt: date}
				hash, err := CompatLedgerHash(CompatHashOptions{}, previous, row)
				if err != nil {
					t.Fatal(err)
				}
				_, err = database.Exec(`INSERT INTO ifrs_ledgers VALUES (?, 1, ?, 1, NULL, 2, 3, NULL, ?, 'D', 1, ?, ?)`, id, id, date.Format("2006-01-02 15:04:05"), date.Format("2006-01-02 15:04:05"), hash)
				if err != nil {
					t.Fatal(err)
				}
				previous = hash
			}
			count := int64(3)
			var anchor CompatChainAnchor
			switch tc.anchor {
			case "both":
				anchor = CompatChainAnchor{ExpectedHeadHash: previous, ExpectedRowCount: &count}
			case "count":
				anchor.ExpectedRowCount = &count
			case "hash":
				anchor.ExpectedHeadHash = previous
			case "wrong hash":
				anchor.ExpectedHeadHash = "wrong"
			case "wrong count":
				count++
				anchor.ExpectedRowCount = &count
			}
			if tc.change == "gap with recomputed hash" {
				row := CompatLedgerRow{EntityID: 1, TransactionID: 3, CurrencyID: 1, PostAccount: 2, FolioAccount: 3, PostingDate: date, EntryType: "D", Amount: "1", CreatedAt: date}
				hash, err := CompatLedgerHash(CompatHashOptions{}, "test-key", row)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = database.Exec("DELETE FROM ifrs_ledgers WHERE id = 2"); err != nil {
					t.Fatal(err)
				}
				if _, err = database.Exec("UPDATE ifrs_ledgers SET hash = ? WHERE id = 3", hash); err != nil {
					t.Fatal(err)
				}
				count = 2
			} else if tc.change != "" {
				if _, err := database.Exec(tc.change); err != nil {
					t.Fatal(err)
				}
			}
			report, err := VerifyCompatLedgerChainStrict(t.Context(), database, "sqlite", CompatHashOptions{}, "test-key", 1, anchor)
			if (err != nil) != tc.wantError {
				t.Fatalf("report %+v, error %v; want error %v", report, err, tc.wantError)
			}
		})
	}
	zero := int64(0)
	database, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if _, err = database.Exec(`CREATE TABLE ifrs_ledgers (
		id INTEGER, entity_id INTEGER, transaction_id INTEGER, currency_id INTEGER,
		vat_id INTEGER, post_account INTEGER, folio_account INTEGER, line_item_id INTEGER,
		posting_date TEXT, entry_type TEXT, amount NUMERIC, created_at TEXT, hash TEXT
	)`); err != nil {
		t.Fatal(err)
	}
	if _, err = VerifyCompatLedgerChainStrict(t.Context(), database, "sqlite", CompatHashOptions{}, "test-key", 1, CompatChainAnchor{ExpectedRowCount: &zero}); err != nil {
		t.Fatalf("anchored empty ledger: %v", err)
	}
}
