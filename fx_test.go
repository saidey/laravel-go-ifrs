package ifrs_test

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"

	ifrs "github.com/saidey/laravel-go-ifrs"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
)

func parseRate(t testing.TB, s string) ifrs.Rate {
	t.Helper()
	r, err := ifrs.ParseRate(s)
	if err != nil {
		t.Fatalf("ParseRate(%q): %v", s, err)
	}
	return r
}

func TestCurrencyAndExchangeRateIsolation(t *testing.T) {
	ctx := database(t, false)
	a := setup(t, ctx)
	b := setup(t, ctx)

	eurA, err := a.ledger.CreateCurrency(ctx, "EUR", "Euro")
	if err != nil {
		t.Fatal(err)
	}
	eurB, err := b.ledger.CreateCurrency(ctx, "EUR", "Euro")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.ledger.CreateCurrency(ctx, "EUR", "Duplicate Euro"); !errors.Is(err, ifrs.ErrDuplicateCurrency) {
		t.Fatalf("duplicate currency error = %v, want %v", err, ifrs.ErrDuplicateCurrency)
	}
	if _, err := db.Exec(ctx, "INSERT INTO ifrs_currencies (entity_id, code, name) VALUES (?, ?, ?)", a.entity.ID, "EUR", "Direct Duplicate"); err == nil {
		t.Fatal("DB allowed duplicate (entity_id, code)")
	}
	if _, err := db.Exec(ctx, "INSERT INTO ifrs_exchange_rates (entity_id, currency_id, valid_from, valid_to, rate) VALUES (?, ?, ?, NULL, ?)", a.entity.ID, eurB.ID, "2026-01-01", 110000000); err == nil {
		t.Fatal("DB allowed cross-entity currency reference in ifrs_exchange_rates")
	}
	if _, err := db.Exec(ctx, "INSERT INTO ifrs_exchange_rates (entity_id, currency_id, valid_from, valid_to, rate) VALUES (?, ?, ?, NULL, ?)", a.entity.ID, eurA.ID, "2026-01-01", 0); err == nil {
		t.Fatal("DB allowed non-positive rate")
	}
	if _, err := a.ledger.CreateExchangeRate(ctx, eurB.ID, "2026-01-01", "", parseRate(t, "1.10")); !errors.Is(err, ifrs.ErrNotFound) {
		t.Fatalf("cross-entity CreateExchangeRate = %v, want %v", err, ifrs.ErrNotFound)
	}
	if _, err := a.ledger.ExchangeRateForDate(ctx, eurB.ID, "2026-01-15"); !errors.Is(err, ifrs.ErrNotFound) {
		t.Fatalf("cross-entity ExchangeRateForDate = %v, want %v", err, ifrs.ErrNotFound)
	}
}

func TestExchangeRateLookupAndBoundaries(t *testing.T) {
	ctx := database(t, true)
	b := setup(t, ctx)

	usd, err := b.ledger.CreateCurrency(ctx, "USD", "US Dollar")
	if err != nil {
		t.Fatal(err)
	}
	eur, err := b.ledger.CreateCurrency(ctx, "EUR", "Euro")
	if err != nil {
		t.Fatal(err)
	}

	gotUSD, err := b.ledger.ExchangeRateForDate(ctx, usd.ID, "2026-01-15")
	if err != nil {
		t.Fatal(err)
	}
	if gotUSD != parseRate(t, "1") {
		t.Fatalf("reporting currency rate = %s, want 1.00000000", gotUSD)
	}

	rJan := parseRate(t, "1.08500000")
	rFeb := parseRate(t, "1.12000000")
	rMar := parseRate(t, "1.15000000")
	if _, err := b.ledger.CreateExchangeRate(ctx, eur.ID, "2026-01-01", "2026-01-31", rJan); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ledger.CreateExchangeRate(ctx, eur.ID, "2026-02-10", "2026-02-20", rFeb); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ledger.CreateExchangeRate(ctx, eur.ID, "2026-03-01", "", rMar); err != nil {
		t.Fatal(err)
	}

	for _, tt := range []struct {
		date string
		want ifrs.Rate
		err  error
	}{
		{"2025-12-31", 0, ifrs.ErrExchangeRateMissing},
		{"2026-01-01", rJan, nil},
		{"2026-01-15", rJan, nil},
		{"2026-01-31", rJan, nil},
		{"2026-02-01", 0, ifrs.ErrExchangeRateMissing},
		{"2026-02-09", 0, ifrs.ErrExchangeRateMissing},
		{"2026-02-10", rFeb, nil},
		{"2026-02-20", rFeb, nil},
		{"2026-02-28", 0, ifrs.ErrExchangeRateMissing},
		{"2026-03-01", rMar, nil},
		{"2030-12-31", rMar, nil},
	} {
		got, err := b.ledger.ExchangeRateForDate(ctx, eur.ID, tt.date)
		if !errors.Is(err, tt.err) {
			t.Errorf("date %s: error = %v, want %v", tt.date, err, tt.err)
			continue
		}
		if err == nil && got != tt.want {
			t.Errorf("date %s: rate = %s, want %s", tt.date, got, tt.want)
		}
	}

	// Verify latest valid_from <= date precedence when an older open-ended row exists in storage.
	gbp, err := b.ledger.CreateCurrency(ctx, "GBP", "Pound Sterling")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, "INSERT INTO ifrs_exchange_rates (entity_id, currency_id, valid_from, valid_to, rate) VALUES (?, ?, ?, NULL, ?)", b.entity.ID, gbp.ID, "2026-01-01", int64(parseRate(t, "1.25"))); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, "INSERT INTO ifrs_exchange_rates (entity_id, currency_id, valid_from, valid_to, rate) VALUES (?, ?, ?, ?, ?)", b.entity.ID, gbp.ID, "2026-02-01", "2026-02-15", int64(parseRate(t, "1.30"))); err != nil {
		t.Fatal(err)
	}
	if got, err := b.ledger.ExchangeRateForDate(ctx, gbp.ID, "2026-02-10"); err != nil || got != parseRate(t, "1.30") {
		t.Fatalf("precedence inside override = %s, %v; want 1.30000000", got, err)
	}
	if got, err := b.ledger.ExchangeRateForDate(ctx, gbp.ID, "2026-02-20"); err != nil || got != parseRate(t, "1.25") {
		t.Fatalf("precedence after bounded override = %s, %v; want 1.25000000", got, err)
	}
}

func TestExchangeRateOverlapAndValidation(t *testing.T) {
	ctx := database(t, true)
	b := setup(t, ctx)
	other := setup(t, ctx)

	eur, err := b.ledger.CreateCurrency(ctx, "EUR", "Euro")
	if err != nil {
		t.Fatal(err)
	}
	jpy, err := b.ledger.CreateCurrency(ctx, "JPY", "Yen")
	if err != nil {
		t.Fatal(err)
	}
	otherEUR, err := other.ledger.CreateCurrency(ctx, "EUR", "Euro")
	if err != nil {
		t.Fatal(err)
	}

	if _, err := b.ledger.CreateExchangeRate(ctx, eur.ID, "2026-01-10", "2026-01-20", parseRate(t, "1.10")); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ledger.CreateExchangeRate(ctx, eur.ID, "2026-03-01", "", parseRate(t, "1.20")); err != nil {
		t.Fatal(err)
	}

	for _, tt := range []struct {
		name      string
		validFrom string
		validTo   string
	}{
		{"touch start", "2026-01-01", "2026-01-10"},
		{"touch end", "2026-01-20", "2026-01-25"},
		{"inside", "2026-01-12", "2026-01-18"},
		{"enclosing", "2026-01-01", "2026-01-31"},
		{"open-ended hits closed", "2026-01-15", ""},
		{"closed hits open-ended", "2026-03-05", "2026-03-10"},
		{"open-ended hits open-ended", "2026-04-01", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := b.ledger.CreateExchangeRate(ctx, eur.ID, tt.validFrom, tt.validTo, parseRate(t, "1.15")); !errors.Is(err, ifrs.ErrExchangeRateOverlap) {
				t.Fatalf("error = %v, want %v", err, ifrs.ErrExchangeRateOverlap)
			}
		})
	}

	// Adjacent non-overlapping range, different currency, and different entity all succeed.
	if _, err := b.ledger.CreateExchangeRate(ctx, eur.ID, "2026-01-21", "2026-02-28", parseRate(t, "1.11")); err != nil {
		t.Fatalf("adjacent range failed: %v", err)
	}
	if _, err := b.ledger.CreateExchangeRate(ctx, jpy.ID, "2026-01-10", "2026-01-20", parseRate(t, "0.0067")); err != nil {
		t.Fatalf("different currency failed: %v", err)
	}
	if _, err := other.ledger.CreateExchangeRate(ctx, otherEUR.ID, "2026-01-10", "2026-01-20", parseRate(t, "1.10")); err != nil {
		t.Fatalf("different entity failed: %v", err)
	}

	// Input validation.
	if _, err := b.ledger.CreateCurrency(ctx, "eur", "Euro"); !errors.Is(err, ifrs.ErrInvalid) {
		t.Fatalf("lowercase code = %v, want %v", err, ifrs.ErrInvalid)
	}
	if _, err := b.ledger.CreateCurrency(ctx, "EUR", "   "); !errors.Is(err, ifrs.ErrInvalid) {
		t.Fatalf("blank name = %v, want %v", err, ifrs.ErrInvalid)
	}
	if _, err := b.ledger.CreateExchangeRate(ctx, eur.ID, "2026-05-10", "2026-05-01", parseRate(t, "1.1")); !errors.Is(err, ifrs.ErrInvalid) {
		t.Fatalf("inverted dates = %v, want %v", err, ifrs.ErrInvalid)
	}
	if _, err := b.ledger.CreateExchangeRate(ctx, eur.ID, "2026-05-01", "2026-05-10", 0); !errors.Is(err, ifrs.ErrInvalidRate) {
		t.Fatalf("zero rate = %v, want %v", err, ifrs.ErrInvalidRate)
	}
}

func TestExchangeRateExactDecimalRoundTrip(t *testing.T) {
	ctx := database(t, false)
	b := setup(t, ctx)

	eur, err := b.ledger.CreateCurrency(ctx, "EUR", "Euro")
	if err != nil {
		t.Fatal(err)
	}
	vectors := []struct {
		from string
		to   string
		rate string
	}{
		{"2026-01-01", "2026-01-31", "1.23456789"},
		{"2026-02-01", "2026-02-28", "0.00000001"},
		{"2026-03-01", "", "999999.99999999"},
	}
	for _, v := range vectors {
		want := parseRate(t, v.rate)
		created, err := b.ledger.CreateExchangeRate(ctx, eur.ID, v.from, v.to, want)
		if err != nil {
			t.Fatal(err)
		}
		got, err := b.ledger.ExchangeRateForDate(ctx, eur.ID, v.from)
		if err != nil {
			t.Fatal(err)
		}
		if got != want || got.String() != v.rate {
			t.Fatalf("lookup %s: got %s (%d), want %s (%d)", v.from, got, got, v.rate, want)
		}
		var stored ifrs.ExchangeRate
		if err := db.Table("ifrs_exchange_rates").WhereEq("id", created.ID).FirstInto(ctx, &stored); err != nil {
			t.Fatal(err)
		}
		encoded, err := json.Marshal(stored)
		if err != nil {
			t.Fatal(err)
		}
		var decoded ifrs.ExchangeRate
		if err := json.Unmarshal(encoded, &decoded); err != nil {
			t.Fatal(err)
		}
		if decoded.Rate != want || decoded.Rate.String() != v.rate {
			t.Fatalf("JSON round trip: got %s, want %s", decoded.Rate, v.rate)
		}
		if (v.to == "" && decoded.ValidTo != nil) || (v.to != "" && (decoded.ValidTo == nil || *decoded.ValidTo != v.to)) {
			t.Fatalf("ValidTo round trip: got %v, want %q", decoded.ValidTo, v.to)
		}
	}
}

func TestFXMigrationUpgradesAndRetries(t *testing.T) {
	conn, err := db.Open(db.Config{URL: "sqlite:" + filepath.ToSlash(filepath.Join(t.TempDir(), "fx-upgrade.sqlite"))}, sqlite.Driver)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx := conn.Context(context.Background())
	migrations := ifrs.Migrations()
	if _, err := (db.Migrator{DB: conn, Migrations: migrations[:3]}).Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	b := setup(t, ctx)
	if _, err := (db.Migrator{DB: conn, Migrations: migrations}).Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	// Re-run the FX migration step directly to verify idempotency.
	for i := 0; i < 2; i++ {
		if err := migrations[3].Run(ctx); err != nil {
			t.Fatalf("retry %d: %v", i, err)
		}
	}
	eur, err := b.ledger.CreateCurrency(ctx, "EUR", "Euro")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.ledger.CreateExchangeRate(ctx, eur.ID, "2026-01-01", "", parseRate(t, "1.12500000")); err != nil {
		t.Fatal(err)
	}
	if got, err := b.ledger.ExchangeRateForDate(ctx, eur.ID, "2026-06-01"); err != nil || got != parseRate(t, "1.12500000") {
		t.Fatalf("post-upgrade rate = %s, %v", got, err)
	}
}

func TestFXPostingParity(t *testing.T) {
	ctx := database(t, false)
	b := setup(t, ctx)
	other := setup(t, ctx)

	usd, err := b.ledger.CreateCurrency(ctx, "USD", "US Dollar")
	if err != nil {
		t.Fatal(err)
	}
	eur, err := b.ledger.CreateCurrency(ctx, "EUR", "Euro")
	if err != nil {
		t.Fatal(err)
	}
	gbp, err := b.ledger.CreateCurrency(ctx, "GBP", "Pound Sterling")
	if err != nil {
		t.Fatal(err)
	}
	eurRate, err := b.ledger.CreateExchangeRate(ctx, eur.ID, "2026-01-01", "2026-01-31", parseRate(t, "1.20000000"))
	if err != nil {
		t.Fatal(err)
	}

	otherEUR, err := other.ledger.CreateCurrency(ctx, "EUR", "Euro")
	if err != nil {
		t.Fatal(err)
	}
	otherRate, err := other.ledger.CreateExchangeRate(ctx, otherEUR.ID, "2026-01-01", "", parseRate(t, "1.25000000"))
	if err != nil {
		t.Fatal(err)
	}

	ar, err := b.ledger.CreateAccount(ctx, "1200", "Accounts Receivable", ifrs.Receivable)
	if err != nil {
		t.Fatal(err)
	}
	eurBank, err := b.ledger.CreateAccount(ctx, "1010", "EUR Bank", ifrs.Bank)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.ledger.SetAccountCurrency(ctx, eurBank.ID, eur.ID); err != nil {
		t.Fatal(err)
	}
	gbpBank, err := b.ledger.CreateAccount(ctx, "1020", "GBP Bank", ifrs.Bank)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.ledger.SetAccountCurrency(ctx, gbpBank.ID, gbp.ID); err != nil {
		t.Fatal(err)
	}

	// Cross-entity SetAccountCurrency is refused.
	if err := b.ledger.SetAccountCurrency(ctx, eurBank.ID, otherEUR.ID); !errors.Is(err, ifrs.ErrNotFound) {
		t.Fatalf("cross-entity SetAccountCurrency = %v, want %v", err, ifrs.ErrNotFound)
	}

	type entryRow struct {
		Debit         int64 `db:"debit"`
		Credit        int64 `db:"credit"`
		ForeignDebit  int64 `db:"foreign_debit"`
		ForeignCredit int64 `db:"foreign_credit"`
	}
	type journalRow struct {
		CurrencyID     *int64 `db:"currency_id"`
		ExchangeRateID *int64 `db:"exchange_rate_id"`
	}

	cases := []struct {
		name           string
		journal        ifrs.Journal
		wantErr        error
		wantCurrencyID *int64
		wantRateID     *int64
		wantRepAmt     string
		wantForeignAmt string
	}{
		{
			name: "reporting currency default",
			journal: ifrs.Journal{
				Reference: "FX-PARITY-1",
				Date:      "2026-01-15",
				Narration: "Default USD",
				Lines: []ifrs.Line{
					{AccountID: b.bank.ID, Debit: amount(t, "100.00")},
					{AccountID: b.revenue.ID, Credit: amount(t, "100.00")},
				},
			},
			wantRepAmt:     "100.00",
			wantForeignAmt: "100.00",
		},
		{
			name: "reporting currency explicit allows foreign bank",
			journal: ifrs.Journal{
				CurrencyID: usd.ID,
				Reference:  "FX-PARITY-2",
				Date:       "2026-01-15",
				Narration:  "Explicit USD on EUR bank",
				Lines: []ifrs.Line{
					{AccountID: eurBank.ID, Debit: amount(t, "50.00")},
					{AccountID: b.revenue.ID, Credit: amount(t, "50.00")},
				},
			},
			wantCurrencyID: &usd.ID,
			wantRepAmt:     "50.00",
			wantForeignAmt: "50.00",
		},
		{
			name: "foreign transaction resolves rate by date",
			journal: ifrs.Journal{
				Type:          ifrs.ClientInvoice,
				MainAccountID: ar.ID,
				CurrencyID:    eur.ID,
				Reference:     "FX-PARITY-3",
				Date:          "2026-01-15",
				Narration:     "EUR invoice",
				Lines: []ifrs.Line{
					{AccountID: ar.ID, Debit: amount(t, "100.00")},
					{AccountID: b.revenue.ID, Credit: amount(t, "100.00")},
				},
			},
			wantCurrencyID: &eur.ID,
			wantRateID:     &eurRate.ID,
			wantRepAmt:     "120.00",
			wantForeignAmt: "100.00",
		},
		{
			name: "foreign transaction explicit rate and matching bank currency",
			journal: ifrs.Journal{
				Type:           ifrs.CashSale,
				MainAccountID:  eurBank.ID,
				ExchangeRateID: eurRate.ID,
				Reference:      "FX-PARITY-4",
				Date:           "2026-01-20",
				Narration:      "EUR cash sale",
				Lines: []ifrs.Line{
					{AccountID: eurBank.ID, Debit: amount(t, "25.00")},
					{AccountID: b.revenue.ID, Credit: amount(t, "25.00")},
				},
			},
			wantCurrencyID: &eur.ID,
			wantRateID:     &eurRate.ID,
			wantRepAmt:     "30.00",
			wantForeignAmt: "25.00",
		},
		{
			name: "missing rate for date returns error",
			journal: ifrs.Journal{
				CurrencyID: eur.ID,
				Reference:  "FX-PARITY-ERR-1",
				Date:       "2026-02-15",
				Narration:  "No EUR rate in Feb",
				Lines: []ifrs.Line{
					{AccountID: ar.ID, Debit: amount(t, "100.00")},
					{AccountID: b.revenue.ID, Credit: amount(t, "100.00")},
				},
			},
			wantErr: ifrs.ErrExchangeRateMissing,
		},
		{
			name: "explicit rate not covering date returns error",
			journal: ifrs.Journal{
				CurrencyID:     eur.ID,
				ExchangeRateID: eurRate.ID,
				Reference:      "FX-PARITY-ERR-2",
				Date:           "2026-02-01",
				Narration:      "Expired explicit rate",
				Lines: []ifrs.Line{
					{AccountID: ar.ID, Debit: amount(t, "100.00")},
					{AccountID: b.revenue.ID, Credit: amount(t, "100.00")},
				},
			},
			wantErr: ifrs.ErrExchangeRateMissing,
		},
		{
			name: "InvalidCurrency on reporting-currency bank account",
			journal: ifrs.Journal{
				Type:          ifrs.CashSale,
				MainAccountID: b.bank.ID,
				CurrencyID:    eur.ID,
				Reference:     "FX-PARITY-ERR-3",
				Date:          "2026-01-15",
				Narration:     "EUR on USD bank",
				Lines: []ifrs.Line{
					{AccountID: b.bank.ID, Debit: amount(t, "100.00")},
					{AccountID: b.revenue.ID, Credit: amount(t, "100.00")},
				},
			},
			wantErr: ifrs.ErrInvalidCurrency,
		},
		{
			name: "InvalidCurrency on mismatched foreign bank account",
			journal: ifrs.Journal{
				CurrencyID: eur.ID,
				Reference:  "FX-PARITY-ERR-4",
				Date:       "2026-01-15",
				Narration:  "EUR on GBP bank",
				Lines: []ifrs.Line{
					{AccountID: gbpBank.ID, Debit: amount(t, "100.00")},
					{AccountID: b.revenue.ID, Credit: amount(t, "100.00")},
				},
			},
			wantErr: ifrs.ErrInvalidCurrency,
		},
		{
			name: "rate from another entity is refused",
			journal: ifrs.Journal{
				CurrencyID:     eur.ID,
				ExchangeRateID: otherRate.ID,
				Reference:      "FX-PARITY-ERR-5",
				Date:           "2026-01-15",
				Narration:      "Cross-entity rate",
				Lines: []ifrs.Line{
					{AccountID: ar.ID, Debit: amount(t, "100.00")},
					{AccountID: b.revenue.ID, Credit: amount(t, "100.00")},
				},
			},
			wantErr: ifrs.ErrNotFound,
		},
		{
			name: "currency from another entity is refused",
			journal: ifrs.Journal{
				CurrencyID: otherEUR.ID,
				Reference:  "FX-PARITY-ERR-6",
				Date:       "2026-01-15",
				Narration:  "Cross-entity currency",
				Lines: []ifrs.Line{
					{AccountID: ar.ID, Debit: amount(t, "100.00")},
					{AccountID: b.revenue.ID, Credit: amount(t, "100.00")},
				},
			},
			wantErr: ifrs.ErrNotFound,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			id, err := b.ledger.Post(ctx, tc.journal)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("Post error = %v, want %v", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Post failed: %v", err)
			}
			var j journalRow
			if err := db.Table("ifrs_journals").WhereEq("id", id).FirstInto(ctx, &j); err != nil {
				t.Fatal(err)
			}
			if (tc.wantCurrencyID == nil) != (j.CurrencyID == nil) || (tc.wantCurrencyID != nil && *j.CurrencyID != *tc.wantCurrencyID) {
				t.Fatalf("journal currency_id = %v, want %v", j.CurrencyID, tc.wantCurrencyID)
			}
			if (tc.wantRateID == nil) != (j.ExchangeRateID == nil) || (tc.wantRateID != nil && *j.ExchangeRateID != *tc.wantRateID) {
				t.Fatalf("journal exchange_rate_id = %v, want %v", j.ExchangeRateID, tc.wantRateID)
			}
			var rows []entryRow
			if err := db.Table("ifrs_entries").WhereEq("journal_id", id).OrderBy("id").GetInto(ctx, &rows); err != nil {
				t.Fatal(err)
			}
			if len(rows) != len(tc.journal.Lines) {
				t.Fatalf("entry count = %d, want %d", len(rows), len(tc.journal.Lines))
			}
			wantRep := int64(amount(t, tc.wantRepAmt))
			wantForeign := int64(amount(t, tc.wantForeignAmt))
			if rows[0].Debit != wantRep || rows[0].ForeignDebit != wantForeign || rows[1].Credit != wantRep || rows[1].ForeignCredit != wantForeign {
				t.Fatalf("entries = %+v, want rep=%d foreign=%d", rows, wantRep, wantForeign)
			}
		})
	}
}

func TestFXPostingExactRoundingAndTrialBalance(t *testing.T) {
	ctx := database(t, false)
	b := setup(t, ctx)

	eur, err := b.ledger.CreateCurrency(ctx, "EUR", "Euro")
	if err != nil {
		t.Fatal(err)
	}
	ar, err := b.ledger.CreateAccount(ctx, "1200", "Receivable", ifrs.Receivable)
	if err != nil {
		t.Fatal(err)
	}
	vat, err := b.ledger.CreateAccount(ctx, "2100", "VAT Control", ifrs.Control)
	if err != nil {
		t.Fatal(err)
	}
	rTie, err := b.ledger.CreateExchangeRate(ctx, eur.ID, "2026-01-01", "2026-01-01", parseRate(t, "1.23455000"))
	if err != nil {
		t.Fatal(err)
	}
	rMulti, err := b.ledger.CreateExchangeRate(ctx, eur.ID, "2026-01-02", "2026-01-02", parseRate(t, "1.12345678"))
	if err != nil {
		t.Fatal(err)
	}

	// Half-up tie away from zero: 1.0000 * 1.23455000 = 1.23455 -> 1.2346.
	tieID, err := b.ledger.Post(ctx, ifrs.Journal{
		CurrencyID:     eur.ID,
		ExchangeRateID: rTie.ID,
		Reference:      "FX-ROUND-TIE",
		Date:           "2026-01-01",
		Narration:      "Half-up tie",
		Lines: []ifrs.Line{
			{AccountID: ar.ID, Debit: amount(t, "1.0000")},
			{AccountID: b.revenue.ID, Credit: amount(t, "1.0000")},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	type entryRow struct {
		AccountID     int64 `db:"account_id"`
		Debit         int64 `db:"debit"`
		Credit        int64 `db:"credit"`
		ForeignDebit  int64 `db:"foreign_debit"`
		ForeignCredit int64 `db:"foreign_credit"`
	}
	var tieRows []entryRow
	if err := db.Table("ifrs_entries").WhereEq("journal_id", tieID).OrderBy("id").GetInto(ctx, &tieRows); err != nil {
		t.Fatal(err)
	}
	if tieRows[0].Debit != int64(amount(t, "1.2346")) || tieRows[0].ForeignDebit != int64(amount(t, "1.0000")) {
		t.Fatalf("tie debit = %+v, want rep=1.2346 foreign=1.0000", tieRows[0])
	}

	// Multi-line rounding residual: 110*r=123.5802, 100*r=112.3457, 10*r=11.2346 (sum=123.5803).
	// Largest debit line absorbs +0.0001 so reporting-currency entries balance at 123.5803.
	multiID, err := b.ledger.Post(ctx, ifrs.Journal{
		CurrencyID:     eur.ID,
		ExchangeRateID: rMulti.ID,
		Reference:      "FX-ROUND-MULTI",
		Date:           "2026-01-02",
		Narration:      "Multi-line VAT invoice",
		Lines: []ifrs.Line{
			{AccountID: ar.ID, Debit: amount(t, "110.0000")},
			{AccountID: b.revenue.ID, Credit: amount(t, "100.0000")},
			{AccountID: vat.ID, Credit: amount(t, "10.0000")},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	var multiRows []entryRow
	if err := db.Table("ifrs_entries").WhereEq("journal_id", multiID).OrderBy("id").GetInto(ctx, &multiRows); err != nil {
		t.Fatal(err)
	}
	if multiRows[0].Debit != int64(amount(t, "123.5803")) || multiRows[1].Credit != int64(amount(t, "112.3457")) || multiRows[2].Credit != int64(amount(t, "11.2346")) {
		t.Fatalf("multi rows = %+v", multiRows)
	}

	tb, err := b.ledger.TrialBalance(ctx, "2026-01-31")
	if err != nil {
		t.Fatal(err)
	}
	if tb.Currency != "USD" {
		t.Fatalf("trial balance currency = %q, want USD", tb.Currency)
	}
	wantTotal := amount(t, "124.8149") // 1.2346 + 123.5803
	if tb.TotalDebit != wantTotal || tb.TotalCredit != wantTotal {
		t.Fatalf("trial balance totals = (%s, %s), want %s", tb.TotalDebit, tb.TotalCredit, wantTotal)
	}
}

func TestFXPostingMigrationUpgradesAndRetries(t *testing.T) {
	conn, err := db.Open(db.Config{URL: "sqlite:" + filepath.ToSlash(filepath.Join(t.TempDir(), "fx-posting-upgrade.sqlite"))}, sqlite.Driver)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx := conn.Context(context.Background())
	migrations := ifrs.Migrations()
	if _, err := (db.Migrator{DB: conn, Migrations: migrations[:4]}).Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	b := setup(t, ctx)
	// Insert a pre-upgrade journal and entry directly to simulate existing reporting-currency books.
	jID, err := db.Table("ifrs_journals").InsertGetID(ctx, db.Values{
		"entity_id": b.entity.ID, "period_id": b.period.ID, "reference": "PRE-UPGRADE", "date": "2026-01-10", "narration": "Legacy",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Table("ifrs_entries").Insert(ctx,
		db.Values{"entity_id": b.entity.ID, "journal_id": jID, "account_id": b.bank.ID, "debit": 1000000, "credit": 0},
		db.Values{"entity_id": b.entity.ID, "journal_id": jID, "account_id": b.revenue.ID, "debit": 0, "credit": 1000000},
	); err != nil {
		t.Fatal(err)
	}

	if _, err := (db.Migrator{DB: conn, Migrations: migrations}).Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := migrations[4].Run(ctx); err != nil {
			t.Fatalf("retry %d: %v", i, err)
		}
	}

	var backfilled struct {
		Debit         int64 `db:"debit"`
		ForeignDebit  int64 `db:"foreign_debit"`
		Credit        int64 `db:"credit"`
		ForeignCredit int64 `db:"foreign_credit"`
	}
	if err := db.Table("ifrs_entries").WhereEq("journal_id", jID).OrderBy("id").FirstInto(ctx, &backfilled); err != nil {
		t.Fatal(err)
	}
	if backfilled.ForeignDebit != 1000000 || backfilled.Debit != 1000000 {
		t.Fatalf("backfilled entry = %+v", backfilled)
	}

	eur, err := b.ledger.CreateCurrency(ctx, "EUR", "Euro")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.ledger.CreateExchangeRate(ctx, eur.ID, "2026-01-01", "", parseRate(t, "1.10")); err != nil {
		t.Fatal(err)
	}
	if err := b.ledger.SetAccountCurrency(ctx, b.bank.ID, eur.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ledger.Post(ctx, ifrs.Journal{
		CurrencyID: eur.ID,
		Reference:  "POST-UPGRADE-FX",
		Date:       "2026-01-15",
		Narration:  "Post-upgrade EUR",
		Lines: []ifrs.Line{
			{AccountID: b.bank.ID, Debit: amount(t, "10.00")},
			{AccountID: b.revenue.ID, Credit: amount(t, "10.00")},
		},
	}); err != nil {
		t.Fatal(err)
	}
}
