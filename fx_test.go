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
	if _, err := (db.Migrator{DB: conn, Migrations: migrations[:2]}).Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	b := setup(t, ctx)
	if _, err := (db.Migrator{DB: conn, Migrations: migrations}).Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	// Re-run the FX migration step directly to verify idempotency.
	for i := 0; i < 2; i++ {
		if err := migrations[2].Run(ctx); err != nil {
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
