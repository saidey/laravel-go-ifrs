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

func TestFiscalYearDateHelpers(t *testing.T) {
	cases := []struct {
		name      string
		date      string
		yearStart int
		wantYear  int
		wantStart string
		wantEnd   string
	}{
		{"january-mid", "2025-06-25", 1, 2025, "2025-01-01", "2025-12-31"},
		{"january-first", "2026-01-01", 1, 2026, "2026-01-01", "2026-12-31"},
		{"january-last", "2026-12-31", 1, 2026, "2026-01-01", "2026-12-31"},
		{"april-before-start", "2025-03-25", 4, 2024, "2024-04-01", "2025-03-31"},
		{"april-last-day", "2025-03-31", 4, 2024, "2024-04-01", "2025-03-31"},
		{"april-first-day", "2025-04-01", 4, 2025, "2025-04-01", "2026-03-31"},
		{"march-leap-day", "2024-02-29", 3, 2023, "2023-03-01", "2024-02-29"},
		{"march-non-leap", "2025-02-28", 3, 2024, "2024-03-01", "2025-02-28"},
		{"december-start", "2026-11-30", 12, 2025, "2025-12-01", "2026-11-30"},
		{"december-new-year", "2026-12-01", 12, 2026, "2026-12-01", "2027-11-30"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			year, err := ifrs.FiscalYear(tc.date, tc.yearStart)
			if err != nil || year != tc.wantYear {
				t.Fatalf("FiscalYear(%q, %d) = (%d, %v), want (%d, nil)", tc.date, tc.yearStart, year, err, tc.wantYear)
			}
			start, err := ifrs.FiscalPeriodStart(tc.date, tc.yearStart)
			if err != nil || start != tc.wantStart {
				t.Fatalf("FiscalPeriodStart(%q, %d) = (%q, %v), want (%q, nil)", tc.date, tc.yearStart, start, err, tc.wantStart)
			}
			end, err := ifrs.FiscalPeriodEnd(tc.date, tc.yearStart)
			if err != nil || end != tc.wantEnd {
				t.Fatalf("FiscalPeriodEnd(%q, %d) = (%q, %v), want (%q, nil)", tc.date, tc.yearStart, end, err, tc.wantEnd)
			}
		})
	}
	for _, bad := range []struct {
		date      string
		yearStart int
	}{
		{"bad-date", 1},
		{"2026-02-30", 1},
		{"2026-01-01", 0},
		{"2026-01-01", 13},
	} {
		if _, err := ifrs.FiscalYear(bad.date, bad.yearStart); !errors.Is(err, ifrs.ErrInvalid) {
			t.Errorf("FiscalYear(%q, %d) = %v, want ErrInvalid", bad.date, bad.yearStart, err)
		}
	}
}

func TestFiscalYearLookupAndBoundaries(t *testing.T) {
	ctx := database(t, false)
	entity, err := ifrs.CreateEntity(ctx, "Fiscal Co", "USD")
	if err != nil {
		t.Fatal(err)
	}
	ledger := ifrs.ForEntity(entity.ID)
	if err := ledger.SetYearStart(ctx, 4); err != nil {
		t.Fatal(err)
	}
	p1, err := ledger.OpenFiscalYear(ctx, 2024)
	if err != nil {
		t.Fatal(err)
	}
	if p1.CalendarYear == nil || *p1.CalendarYear != 2024 || p1.PeriodCount != 1 || p1.Start != "2024-04-01" || p1.End != "2025-04-01" || p1.Status != ifrs.PeriodOpen {
		t.Fatalf("unexpected period: %+v", p1)
	}
	if _, err := ledger.OpenFiscalYear(ctx, 2024); !errors.Is(err, ifrs.ErrPeriodDuplicate) {
		t.Fatalf("duplicate fiscal year = %v, want ErrPeriodDuplicate", err)
	}
	p2, err := ledger.OpenFiscalYear(ctx, 2025)
	if err != nil {
		t.Fatal(err)
	}
	if p2.PeriodCount != 2 || p2.Start != "2025-04-01" || p2.End != "2026-04-01" {
		t.Fatalf("unexpected second period: %+v", p2)
	}

	// Boundary lookups
	if _, err := ledger.PeriodForDate(ctx, "2024-03-31"); !errors.Is(err, ifrs.ErrPeriodMissing) {
		t.Fatalf("before start = %v, want ErrPeriodMissing", err)
	}
	for _, d := range []string{"2024-04-01", "2024-12-31", "2025-03-31"} {
		got, err := ledger.PeriodForDate(ctx, d)
		if err != nil || got.ID != p1.ID {
			t.Fatalf("PeriodForDate(%q) = (%d, %v), want %d", d, got.ID, err, p1.ID)
		}
	}
	got2025, err := ledger.PeriodForDate(ctx, "2025-04-01")
	if err != nil || got2025.ID != p2.ID {
		t.Fatalf("PeriodForDate(2025-04-01) = (%d, %v), want %d", got2025.ID, err, p2.ID)
	}
	if _, err := ledger.PeriodForDate(ctx, "2026-04-01"); !errors.Is(err, ifrs.ErrPeriodMissing) {
		t.Fatalf("after end = %v, want ErrPeriodMissing", err)
	}
	byYear, err := ledger.PeriodByYear(ctx, 2024)
	if err != nil || byYear.ID != p1.ID {
		t.Fatalf("PeriodByYear(2024) = (%d, %v), want %d", byYear.ID, err, p1.ID)
	}
	if _, err := ledger.PeriodByYear(ctx, 2023); !errors.Is(err, ifrs.ErrPeriodMissing) {
		t.Fatalf("PeriodByYear(2023) = %v, want ErrPeriodMissing", err)
	}
}

func TestPeriodStatusTransitionsParity(t *testing.T) {
	ctx := database(t, false)
	entity, err := ifrs.CreateEntity(ctx, "Transitions Co", "USD")
	if err != nil {
		t.Fatal(err)
	}
	ledger := ifrs.ForEntity(entity.ID)

	type transitionCase struct {
		name    string
		setup   func(ctx context.Context, id int64) error
		target  ifrs.PeriodStatus
		wantErr error
	}
	cases := []transitionCase{
		{"open-to-adjusting", nil, ifrs.PeriodAdjusting, nil},
		{"open-to-closed", nil, ifrs.PeriodClosed, nil},
		{"open-to-open", nil, ifrs.PeriodOpen, ifrs.ErrInvalidPeriodStatus},
		{"adjusting-to-closed", ledger.AdjustPeriod, ifrs.PeriodClosed, nil},
		{"adjusting-to-open", ledger.AdjustPeriod, ifrs.PeriodOpen, nil},
		{"adjusting-to-adjusting", ledger.AdjustPeriod, ifrs.PeriodAdjusting, ifrs.ErrInvalidPeriodStatus},
		{"closed-to-open", ledger.ClosePeriod, ifrs.PeriodOpen, nil},
		{"closed-to-adjusting", ledger.ClosePeriod, ifrs.PeriodAdjusting, ifrs.ErrInvalidPeriodStatus},
		{"closed-to-closed", ledger.ClosePeriod, ifrs.PeriodClosed, ifrs.ErrInvalidPeriodStatus},
		{"unknown-target", nil, ifrs.PeriodStatus("ARCHIVED"), ifrs.ErrInvalid},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, err := ledger.OpenFiscalYear(ctx, 2020+i)
			if err != nil {
				t.Fatal(err)
			}
			if tc.setup != nil {
				if err := tc.setup(ctx, p.ID); err != nil {
					t.Fatal(err)
				}
			}
			got, err := ledger.TransitionPeriod(ctx, p.ID, tc.target)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("TransitionPeriod(%s) error = %v, want %v", tc.target, err, tc.wantErr)
			}
			if tc.wantErr == nil {
				if got.Status != tc.target {
					t.Fatalf("status = %s, want %s", got.Status, tc.target)
				}
				if got.Closed != (tc.target == ifrs.PeriodClosed) {
					t.Fatalf("closed = %v, want %v", got.Closed, tc.target == ifrs.PeriodClosed)
				}
				if (tc.target == ifrs.PeriodClosed) != (got.ClosingDate != nil) {
					t.Fatalf("closing_date = %v for status %s", got.ClosingDate, tc.target)
				}
			}
		})
	}

	// Backward-compatible idempotent ClosePeriod + ReopenPeriod
	p, err := ledger.OpenFiscalYear(ctx, 2040)
	if err != nil {
		t.Fatal(err)
	}
	if err := ledger.ClosePeriod(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if err := ledger.ClosePeriod(ctx, p.ID); err != nil {
		t.Fatalf("idempotent ClosePeriod failed: %v", err)
	}
	if err := ledger.ReopenPeriod(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if err := ledger.ReopenPeriod(ctx, p.ID); !errors.Is(err, ifrs.ErrInvalidPeriodStatus) {
		t.Fatalf("reopen when already open = %v, want ErrInvalidPeriodStatus", err)
	}
}

func TestPeriodPostingGuardsParity(t *testing.T) {
	ctx := database(t, false)
	b := setup(t, ctx)

	receivable, err := b.ledger.CreateAccount(ctx, "1200", "Accounts Receivable", ifrs.Receivable)
	if err != nil {
		t.Fatal(err)
	}
	payable, err := b.ledger.CreateAccount(ctx, "2000", "Accounts Payable", ifrs.Payable)
	if err != nil {
		t.Fatal(err)
	}
	expense, err := b.ledger.CreateAccount(ctx, "5100", "Operating Expense", ifrs.OperatingExpense)
	if err != nil {
		t.Fatal(err)
	}
	bank2, err := b.ledger.CreateAccount(ctx, "1001", "Petty Cash", ifrs.Bank)
	if err != nil {
		t.Fatal(err)
	}

	makeJournal := func(ref string, kind ifrs.TransactionType) ifrs.Journal {
		amt := amount(t, "50")
		switch kind {
		case ifrs.CashSale:
			return ifrs.Journal{Type: kind, MainAccountID: b.bank.ID, Reference: ref, Date: "2026-06-15",
				Lines: []ifrs.Line{{AccountID: b.bank.ID, Debit: amt}, {AccountID: b.revenue.ID, Credit: amt}}}
		case ifrs.ClientInvoice, ifrs.CreditNote:
			return ifrs.Journal{Type: kind, MainAccountID: receivable.ID, Reference: ref, Date: "2026-06-15",
				Lines: []ifrs.Line{{AccountID: receivable.ID, Debit: amt}, {AccountID: b.revenue.ID, Credit: amt}}}
		case ifrs.ClientReceipt:
			return ifrs.Journal{Type: kind, MainAccountID: receivable.ID, Reference: ref, Date: "2026-06-15",
				Lines: []ifrs.Line{{AccountID: b.bank.ID, Debit: amt}, {AccountID: receivable.ID, Credit: amt}}}
		case ifrs.CashPurchase:
			return ifrs.Journal{Type: kind, MainAccountID: b.bank.ID, Reference: ref, Date: "2026-06-15",
				Lines: []ifrs.Line{{AccountID: expense.ID, Debit: amt}, {AccountID: b.bank.ID, Credit: amt}}}
		case ifrs.SupplierBill, ifrs.DebitNote:
			return ifrs.Journal{Type: kind, MainAccountID: payable.ID, Reference: ref, Date: "2026-06-15",
				Lines: []ifrs.Line{{AccountID: expense.ID, Debit: amt}, {AccountID: payable.ID, Credit: amt}}}
		case ifrs.SupplierPayment:
			return ifrs.Journal{Type: kind, MainAccountID: payable.ID, Reference: ref, Date: "2026-06-15",
				Lines: []ifrs.Line{{AccountID: payable.ID, Debit: amt}, {AccountID: b.bank.ID, Credit: amt}}}
		case ifrs.ContraEntry:
			return ifrs.Journal{Type: kind, MainAccountID: b.bank.ID, Reference: ref, Date: "2026-06-15",
				Lines: []ifrs.Line{{AccountID: b.bank.ID, Debit: amt}, {AccountID: bank2.ID, Credit: amt}}}
		case ifrs.JournalEntry:
			return ifrs.Journal{Type: kind, MainAccountID: b.bank.ID, Reference: ref, Date: "2026-06-15",
				Lines: []ifrs.Line{{AccountID: b.bank.ID, Debit: amt}, {AccountID: b.revenue.ID, Credit: amt}}}
		default:
			return ifrs.Journal{Reference: ref, Date: "2026-06-15",
				Lines: []ifrs.Line{{AccountID: b.bank.ID, Debit: amt}, {AccountID: b.revenue.ID, Credit: amt}}}
		}
	}

	allTypes := []ifrs.TransactionType{
		"", ifrs.CashSale, ifrs.ClientInvoice, ifrs.CreditNote, ifrs.ClientReceipt,
		ifrs.CashPurchase, ifrs.SupplierBill, ifrs.DebitNote, ifrs.SupplierPayment,
		ifrs.ContraEntry, ifrs.JournalEntry,
	}

	// OPEN: all types allowed
	for _, kind := range allTypes {
		j := makeJournal("open-"+string(kind), kind)
		if _, err := b.ledger.Post(ctx, j); err != nil {
			t.Fatalf("OPEN post(%q) failed: %v", kind, err)
		}
	}

	// ADJUSTING: only JN and untyped allowed
	if err := b.ledger.AdjustPeriod(ctx, b.period.ID); err != nil {
		t.Fatal(err)
	}
	for _, kind := range allTypes {
		j := makeJournal("adj-"+string(kind), kind)
		_, err := b.ledger.Post(ctx, j)
		if kind == "" || kind == ifrs.JournalEntry {
			if err != nil {
				t.Fatalf("ADJUSTING post(%q) failed: %v", kind, err)
			}
		} else if !errors.Is(err, ifrs.ErrPeriodAdjusting) {
			t.Fatalf("ADJUSTING post(%q) = %v, want ErrPeriodAdjusting", kind, err)
		}
	}

	// CLOSED: all types refused
	if err := b.ledger.ClosePeriod(ctx, b.period.ID); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []ifrs.TransactionType{"", ifrs.JournalEntry, ifrs.CashSale} {
		j := makeJournal("closed-"+string(kind), kind)
		if _, err := b.ledger.Post(ctx, j); !errors.Is(err, ifrs.ErrPeriodClosed) {
			t.Fatalf("CLOSED post(%q) = %v, want ErrPeriodClosed", kind, err)
		}
	}

	// Reopen: non-JN allowed again
	if err := b.ledger.ReopenPeriod(ctx, b.period.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ledger.Post(ctx, makeJournal("reopened-cs", ifrs.CashSale)); err != nil {
		t.Fatalf("reopened post failed: %v", err)
	}
}

func TestPeriodCrossEntityIsolation(t *testing.T) {
	ctx := database(t, false)
	e1, err := ifrs.CreateEntity(ctx, "Entity One", "USD")
	if err != nil {
		t.Fatal(err)
	}
	e2, err := ifrs.CreateEntity(ctx, "Entity Two", "EUR")
	if err != nil {
		t.Fatal(err)
	}
	l1, l2 := ifrs.ForEntity(e1.ID), ifrs.ForEntity(e2.ID)

	p1, err := l1.OpenFiscalYear(ctx, 2026)
	if err != nil {
		t.Fatal(err)
	}
	p2, err := l2.OpenFiscalYear(ctx, 2026)
	if err != nil {
		t.Fatal(err)
	}
	if p1.PeriodCount != 1 || p2.PeriodCount != 1 {
		t.Fatalf("period counts should be isolated: p1=%d p2=%d", p1.PeriodCount, p2.PeriodCount)
	}

	// DB-level unique constraint prevents duplicate (entity_id, calendar_year)
	if _, err := db.Exec(ctx,
		"INSERT INTO ifrs_periods (entity_id, calendar_year, period_count, start, end, status, closed) VALUES (?, ?, ?, ?, ?, ?, ?)",
		e1.ID, 2026, 2, "2026-01-01", "2027-01-01", "OPEN", false,
	); err == nil {
		t.Fatal("expected DB unique constraint failure for duplicate (entity_id, calendar_year)")
	}

	// Cross-entity operations fail with ErrNotFound
	if err := l2.AdjustPeriod(ctx, p1.ID); !errors.Is(err, ifrs.ErrNotFound) {
		t.Fatalf("cross-entity AdjustPeriod = %v, want ErrNotFound", err)
	}
	if err := l2.ReopenPeriod(ctx, p1.ID); !errors.Is(err, ifrs.ErrNotFound) {
		t.Fatalf("cross-entity ReopenPeriod = %v, want ErrNotFound", err)
	}
	if _, err := l2.TransitionPeriod(ctx, p1.ID, ifrs.PeriodClosed); !errors.Is(err, ifrs.ErrNotFound) {
		t.Fatalf("cross-entity TransitionPeriod = %v, want ErrNotFound", err)
	}
}

func TestPeriodMigrationRetryAndBackfill(t *testing.T) {
	conn, err := db.Open(db.Config{URL: "sqlite:" + filepath.ToSlash(filepath.Join(t.TempDir(), "periods-upgrade.sqlite"))}, sqlite.Driver)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx := conn.Context(context.Background())
	migrations := ifrs.Migrations()
	if _, err := (db.Migrator{DB: conn, Migrations: migrations[:7]}).Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	e, err := ifrs.CreateEntity(ctx, "Legacy Co", "USD")
	if err != nil {
		t.Fatal(err)
	}
	l := ifrs.ForEntity(e.ID)
	openP, err := l.OpenPeriod(ctx, "2025-01-01", "2026-01-01")
	if err != nil {
		t.Fatal(err)
	}
	closedP, err := l.OpenPeriod(ctx, "2024-01-01", "2025-01-01")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, "UPDATE ifrs_periods SET closed = ? WHERE id = ?", true, closedP.ID); err != nil {
		t.Fatal(err)
	}

	if _, err := (db.Migrator{DB: conn, Migrations: migrations}).Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	// Retry migration directly to verify idempotency
	if err := migrations[7].Run(ctx); err != nil {
		t.Fatalf("migration retry failed: %v", err)
	}

	gotOpen, err := l.PeriodForDate(ctx, "2025-06-01")
	if err != nil || gotOpen.ID != openP.ID || gotOpen.Status != ifrs.PeriodOpen || gotOpen.PeriodCount == 0 {
		t.Fatalf("backfilled open period = %+v, %v", gotOpen, err)
	}
	gotClosed, err := l.PeriodForDate(ctx, "2024-06-01")
	if err != nil || gotClosed.ID != closedP.ID || gotClosed.Status != ifrs.PeriodClosed || !gotClosed.Closed {
		t.Fatalf("backfilled closed period = %+v, %v", gotClosed, err)
	}
}

func TestPeriodCalendarYearUpperBound(t *testing.T) {
	ctx := database(t, false)
	e, err := ifrs.CreateEntity(ctx, "MaxYear Co", "USD")
	if err != nil {
		t.Fatal(err)
	}
	l := ifrs.ForEntity(e.ID)
	if _, err := l.OpenFiscalYear(ctx, 9999); !errors.Is(err, ifrs.ErrInvalid) {
		t.Fatalf("OpenFiscalYear(9999) err = %v, want ErrInvalid", err)
	}
	p, err := l.OpenFiscalYear(ctx, 9998)
	if err != nil {
		t.Fatalf("OpenFiscalYear(9998) err = %v", err)
	}
	if p.End != "9999-01-01" || len(p.End) != 10 {
		t.Fatalf("OpenFiscalYear(9998).End = %q (len %d), want 9999-01-01 (len 10)", p.End, len(p.End))
	}
}
