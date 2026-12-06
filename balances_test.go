package ifrs_test

import (
	"errors"
	"strings"
	"testing"

	ifrs "github.com/saidey/laravel-go-ifrs"
	"go.laravel.com/db"
)

func TestBalanceGuards(t *testing.T) {
	ctx := database(t, false)
	b := setup(t, ctx)
	other := setup(t, ctx)

	equity, err := b.ledger.CreateAccount(ctx, "3000", "Equity", ifrs.Equity)
	if err != nil {
		t.Fatal(err)
	}
	expense, err := b.ledger.CreateAccount(ctx, "5000", "Expense", ifrs.OperatingExpense)
	if err != nil {
		t.Fatal(err)
	}

	// Valid defaults: TransactionType defaults to JN, Date defaults to period.Start.
	created, err := b.ledger.CreateBalance(ctx, ifrs.Balance{
		AccountID:   b.bank.ID,
		PeriodID:    b.period.ID,
		BalanceType: ifrs.BalanceDebit,
		Amount:      amount(t, "100"),
	})
	if err != nil {
		t.Fatalf("valid balance failed: %v", err)
	}
	if created.TransactionType != ifrs.JournalEntry || created.Date != b.period.Start || created.EntityID != b.entity.ID {
		t.Fatalf("unexpected created defaults: %+v", created)
	}

	// Allowed transaction types: IN, BL, JN.
	for _, tt := range []ifrs.TransactionType{ifrs.ClientInvoice, ifrs.SupplierBill, ifrs.JournalEntry} {
		if _, err := b.ledger.CreateBalance(ctx, ifrs.Balance{
			AccountID:       equity.ID,
			PeriodID:        b.period.ID,
			TransactionType: tt,
			Date:            "2025-12-31",
			BalanceType:     ifrs.BalanceCredit,
			Amount:          amount(t, "10"),
		}); err != nil {
			t.Fatalf("expected %s to be allowed: %v", tt, err)
		}
	}

	cases := []struct {
		name    string
		balance ifrs.Balance
		want    error
	}{
		{
			name:    "negative amount",
			balance: ifrs.Balance{AccountID: b.bank.ID, PeriodID: b.period.ID, BalanceType: ifrs.BalanceDebit, Amount: -1},
			want:    ifrs.ErrNegativeAmount,
		},
		{
			name:    "invalid balance type",
			balance: ifrs.Balance{AccountID: b.bank.ID, PeriodID: b.period.ID, BalanceType: ifrs.BalanceType("X"), Amount: amount(t, "10")},
			want:    ifrs.ErrInvalidBalanceType,
		},
		{
			name:    "empty balance type",
			balance: ifrs.Balance{AccountID: b.bank.ID, PeriodID: b.period.ID, Amount: amount(t, "10")},
			want:    ifrs.ErrInvalidBalanceType,
		},
		{
			name:    "income statement revenue",
			balance: ifrs.Balance{AccountID: b.revenue.ID, PeriodID: b.period.ID, BalanceType: ifrs.BalanceCredit, Amount: amount(t, "10")},
			want:    ifrs.ErrInvalidAccountClassBalance,
		},
		{
			name:    "income statement expense",
			balance: ifrs.Balance{AccountID: expense.ID, PeriodID: b.period.ID, BalanceType: ifrs.BalanceDebit, Amount: amount(t, "10")},
			want:    ifrs.ErrInvalidAccountClassBalance,
		},
		{
			name:    "invalid transaction type",
			balance: ifrs.Balance{AccountID: b.bank.ID, PeriodID: b.period.ID, TransactionType: ifrs.CashSale, BalanceType: ifrs.BalanceDebit, Amount: amount(t, "10")},
			want:    ifrs.ErrInvalidBalanceTransaction,
		},
		{
			name:    "date after period start",
			balance: ifrs.Balance{AccountID: b.bank.ID, PeriodID: b.period.ID, Date: "2026-01-02", BalanceType: ifrs.BalanceDebit, Amount: amount(t, "10")},
			want:    ifrs.ErrInvalidBalanceDate,
		},
		{
			name:    "invalid date format",
			balance: ifrs.Balance{AccountID: b.bank.ID, PeriodID: b.period.ID, Date: "2026-13-01", BalanceType: ifrs.BalanceDebit, Amount: amount(t, "10")},
			want:    ifrs.ErrInvalid,
		},
		{
			name:    "other entity account",
			balance: ifrs.Balance{AccountID: other.bank.ID, PeriodID: b.period.ID, BalanceType: ifrs.BalanceDebit, Amount: amount(t, "10")},
			want:    ifrs.ErrNotFound,
		},
		{
			name:    "other entity period",
			balance: ifrs.Balance{AccountID: b.bank.ID, PeriodID: other.period.ID, BalanceType: ifrs.BalanceDebit, Amount: amount(t, "10")},
			want:    ifrs.ErrNotFound,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := b.ledger.CreateBalance(ctx, tc.balance); !errors.Is(err, tc.want) {
				t.Fatalf("CreateBalance error = %v, want %v", err, tc.want)
			}
		})
	}

	// All remaining income statement account types must also be rejected.
	for _, kind := range []ifrs.AccountType{
		ifrs.NonOperatingRevenue, ifrs.DirectExpense, ifrs.OverheadExpense, ifrs.OtherExpense,
	} {
		acc, err := b.ledger.CreateAccount(ctx, "IS-"+string(kind), string(kind), kind)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := b.ledger.CreateBalance(ctx, ifrs.Balance{
			AccountID:   acc.ID,
			PeriodID:    b.period.ID,
			BalanceType: ifrs.BalanceDebit,
			Amount:      amount(t, "5"),
		}); !errors.Is(err, ifrs.ErrInvalidAccountClassBalance) {
			t.Fatalf("%s: got %v, want ErrInvalidAccountClassBalance", kind, err)
		}
	}
}

func TestBalanceCrossEntityDBIsolation(t *testing.T) {
	ctx := database(t, false)
	b := setup(t, ctx)
	other := setup(t, ctx)

	if _, err := db.Exec(ctx,
		"INSERT INTO ifrs_balances (entity_id, account_id, period_id, transaction_type, date, reference, balance_type, amount) VALUES (?, ?, ?, 'JN', '2026-01-01', '', 'D', 10000)",
		b.entity.ID, other.bank.ID, b.period.ID,
	); err == nil {
		t.Fatal("cross-entity account FK insert succeeded")
	}
	if _, err := db.Exec(ctx,
		"INSERT INTO ifrs_balances (entity_id, account_id, period_id, transaction_type, date, reference, balance_type, amount) VALUES (?, ?, ?, 'JN', '2026-01-01', '', 'D', 10000)",
		b.entity.ID, b.bank.ID, other.period.ID,
	); err == nil {
		t.Fatal("cross-entity period FK insert succeeded")
	}

	if _, err := b.ledger.OpeningBalance(ctx, other.bank.ID, 2026); !errors.Is(err, ifrs.ErrNotFound) {
		t.Fatalf("OpeningBalance cross-entity = %v, want ErrNotFound", err)
	}
	if _, err := b.ledger.CurrentBalance(ctx, other.bank.ID, "2026-01-01", "2026-12-31"); !errors.Is(err, ifrs.ErrNotFound) {
		t.Fatalf("CurrentBalance cross-entity = %v, want ErrNotFound", err)
	}
	if _, err := b.ledger.ClosingBalance(ctx, other.bank.ID, "2026-12-31"); !errors.Is(err, ifrs.ErrNotFound) {
		t.Fatalf("ClosingBalance cross-entity = %v, want ErrNotFound", err)
	}
}

func TestAccountBalanceParityTables(t *testing.T) {
	ctx := database(t, false)
	b := setup(t, ctx)

	// Add a prior period (2025) and a non-January fiscal year entity to test boundaries.
	p2025, err := b.ledger.OpenPeriod(ctx, "2025-01-01", "2026-01-01")
	if err != nil {
		t.Fatal(err)
	}
	payable, err := b.ledger.CreateAccount(ctx, "2000", "Payable", ifrs.Payable)
	if err != nil {
		t.Fatal(err)
	}
	equity, err := b.ledger.CreateAccount(ctx, "3000", "Equity", ifrs.Equity)
	if err != nil {
		t.Fatal(err)
	}
	emptyAcc, err := b.ledger.CreateAccount(ctx, "1100", "Petty Cash", ifrs.Bank)
	if err != nil {
		t.Fatal(err)
	}

	// 2025 journal entry (must NOT leak into 2026 CurrentBalance/ClosingBalance).
	if _, err := b.ledger.Post(ctx, ifrs.Journal{
		Reference: "2025-init",
		Date:      "2025-12-31",
		Narration: "Prior year",
		Lines: []ifrs.Line{
			{AccountID: b.bank.ID, Debit: amount(t, "50")},
			{AccountID: equity.ID, Credit: amount(t, "50")},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// 2026 opening balances: Bank +200 (D), Payable -120 (C), Equity -80 (C).
	for _, bal := range []ifrs.Balance{
		{AccountID: b.bank.ID, PeriodID: b.period.ID, BalanceType: ifrs.BalanceDebit, Amount: amount(t, "250")},
		{AccountID: b.bank.ID, PeriodID: b.period.ID, BalanceType: ifrs.BalanceCredit, Amount: amount(t, "50")},
		{AccountID: payable.ID, PeriodID: b.period.ID, BalanceType: ifrs.BalanceCredit, Amount: amount(t, "120")},
		{AccountID: equity.ID, PeriodID: b.period.ID, BalanceType: ifrs.BalanceCredit, Amount: amount(t, "80")},
	} {
		if _, err := b.ledger.CreateBalance(ctx, bal); err != nil {
			t.Fatal(err)
		}
	}
	// 2025 opening balance on emptyAcc=0, bank in 2025 = 0.
	_ = p2025

	// 2026 movements:
	// 2026-01-01 (period start boundary): Bank +100, Revenue -100
	if _, err := b.ledger.Post(ctx, ifrs.Journal{
		Reference: "2026-start",
		Date:      "2026-01-01",
		Narration: "Start boundary",
		Lines: []ifrs.Line{
			{AccountID: b.bank.ID, Debit: amount(t, "100")},
			{AccountID: b.revenue.ID, Credit: amount(t, "100")},
		},
	}); err != nil {
		t.Fatal(err)
	}
	// 2026-06-15: Bank -30, Payable +30 (paying down payable)
	if _, err := b.ledger.Post(ctx, ifrs.Journal{
		Reference: "2026-mid",
		Date:      "2026-06-15",
		Narration: "Pay supplier",
		Lines: []ifrs.Line{
			{AccountID: payable.ID, Debit: amount(t, "30")},
			{AccountID: b.bank.ID, Credit: amount(t, "30")},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// OpeningBalance parity table.
	for _, tc := range []struct {
		name    string
		account int64
		year    int
		want    string
		wantErr error
	}{
		{"net debit opening", b.bank.ID, 2026, "200.0000", nil},
		{"credit opening", payable.ID, 2026, "-120.0000", nil},
		{"no opening balance", emptyAcc.ID, 2026, "0.0000", nil},
		{"prior period no opening", b.bank.ID, 2025, "0.0000", nil},
		{"missing period", b.bank.ID, 2024, "0.0000", ifrs.ErrPeriodMissing},
	} {
		t.Run("OpeningBalance/"+tc.name, func(t *testing.T) {
			got, err := b.ledger.OpeningBalance(ctx, tc.account, tc.year)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if tc.wantErr == nil && got != amount(t, tc.want) {
				t.Fatalf("got %s, want %s", got, tc.want)
			}
		})
	}

	// CurrentBalance parity table.
	for _, tc := range []struct {
		name    string
		account int64
		from    string
		to      string
		want    string
		wantErr error
	}{
		{"inclusive start boundary", b.bank.ID, "2026-01-01", "2026-01-01", "100.0000", nil},
		{"full range", b.bank.ID, "2026-01-01", "2026-12-31", "70.0000", nil},
		{"excludes prior year", b.bank.ID, "2026-01-01", "2026-06-14", "100.0000", nil},
		{"credit movement", b.revenue.ID, "2026-01-01", "2026-12-31", "-100.0000", nil},
		{"debit against credit account", payable.ID, "2026-01-01", "2026-12-31", "30.0000", nil},
		{"no movements", emptyAcc.ID, "2026-01-01", "2026-12-31", "0.0000", nil},
		{"from after to", b.bank.ID, "2026-12-31", "2026-01-01", "0.0000", ifrs.ErrInvalid},
	} {
		t.Run("CurrentBalance/"+tc.name, func(t *testing.T) {
			got, err := b.ledger.CurrentBalance(ctx, tc.account, tc.from, tc.to)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if tc.wantErr == nil && got != amount(t, tc.want) {
				t.Fatalf("got %s, want %s", got, tc.want)
			}
		})
	}

	// ClosingBalance parity table.
	for _, tc := range []struct {
		name    string
		account int64
		date    string
		want    string
		wantErr error
	}{
		{"period start includes opening and start-day entry", b.bank.ID, "2026-01-01", "300.0000", nil},
		{"mid year", b.bank.ID, "2026-06-15", "270.0000", nil},
		{"credit account with debit movement", payable.ID, "2026-06-15", "-90.0000", nil},
		{"no opening balance", b.revenue.ID, "2026-06-15", "-100.0000", nil},
		{"empty account", emptyAcc.ID, "2026-06-15", "0.0000", nil},
		{"prior period ignores 2026", b.bank.ID, "2025-12-31", "50.0000", nil},
		{"period end boundary excluded", b.bank.ID, "2027-01-01", "0.0000", ifrs.ErrPeriodMissing},
	} {
		t.Run("ClosingBalance/"+tc.name, func(t *testing.T) {
			got, err := b.ledger.ClosingBalance(ctx, tc.account, tc.date)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if tc.wantErr == nil && got != amount(t, tc.want) {
				t.Fatalf("got %s, want %s", got, tc.want)
			}
		})
	}

	// TrialBalance includes opening balances and balances.
	tb, err := b.ledger.TrialBalance(ctx, "2026-06-15")
	if err != nil {
		t.Fatalf("TrialBalance failed: %v", err)
	}
	if tb.TotalDebit != amount(t, "270") || tb.TotalCredit != amount(t, "270") {
		t.Fatalf("TrialBalance totals = %s / %s, want 270 / 270", tb.TotalDebit, tb.TotalCredit)
	}
}

func TestTrialBalanceRejectsUnbalancedOpenings(t *testing.T) {
	ctx := database(t, true)
	b := setup(t, ctx)

	if _, err := b.ledger.CreateBalance(ctx, ifrs.Balance{
		AccountID:   b.bank.ID,
		PeriodID:    b.period.ID,
		BalanceType: ifrs.BalanceDebit,
		Amount:      amount(t, "100"),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ledger.TrialBalance(ctx, "2026-12-03"); !errors.Is(err, ifrs.ErrIntegrity) {
		t.Fatalf("got %v, want ErrIntegrity", err)
	}
}

func TestNonJanuaryFiscalYearBalances(t *testing.T) {
	ctx := database(t, true)
	entity, err := ifrs.CreateEntity(ctx, "Fiscal Co", "USD")
	if err != nil {
		t.Fatal(err)
	}
	l := ifrs.ForEntity(entity.ID)
	bank, err := l.CreateAccount(ctx, "1000", "Bank", ifrs.Bank)
	if err != nil {
		t.Fatal(err)
	}
	equity, err := l.CreateAccount(ctx, "3000", "Equity", ifrs.Equity)
	if err != nil {
		t.Fatal(err)
	}
	p, err := l.OpenPeriod(ctx, "2026-04-01", "2027-04-01")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.CreateBalance(ctx, ifrs.Balance{AccountID: bank.ID, PeriodID: p.ID, BalanceType: ifrs.BalanceDebit, Amount: amount(t, "500")}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.CreateBalance(ctx, ifrs.Balance{AccountID: equity.ID, PeriodID: p.ID, BalanceType: ifrs.BalanceCredit, Amount: amount(t, "500")}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Post(ctx, ifrs.Journal{
		Reference: "fy-sale",
		Date:      "2027-02-15",
		Narration: "Q4 entry",
		Lines: []ifrs.Line{
			{AccountID: bank.ID, Debit: amount(t, "75")},
			{AccountID: equity.ID, Credit: amount(t, "75")},
		},
	}); err != nil {
		t.Fatal(err)
	}
	opening, err := l.OpeningBalance(ctx, bank.ID, 2026)
	if err != nil || opening != amount(t, "500") {
		t.Fatalf("OpeningBalance = %s, %v", opening, err)
	}
	closing, err := l.ClosingBalance(ctx, bank.ID, "2027-02-15")
	if err != nil || closing != amount(t, "575") {
		t.Fatalf("ClosingBalance = %s, %v", closing, err)
	}
}

func TestBalanceMigrationRetryable(t *testing.T) {
	ctx := database(t, true)
	b := setup(t, ctx)
	if _, err := b.ledger.CreateBalance(ctx, ifrs.Balance{
		AccountID:   b.bank.ID,
		PeriodID:    b.period.ID,
		BalanceType: ifrs.BalanceDebit,
		Amount:      amount(t, "42"),
	}); err != nil {
		t.Fatal(err)
	}
	var createBalances *db.Migration
	for _, m := range ifrs.Migrations() {
		if strings.HasSuffix(m.Name, "_create_balances") {
			m := m
			createBalances = &m
			break
		}
	}
	if createBalances == nil {
		t.Fatal("balances migration not found")
	}
	for i := range 2 {
		if err := createBalances.Run(ctx); err != nil {
			t.Fatalf("retry %d: %v", i, err)
		}
	}
	got, err := b.ledger.OpeningBalance(ctx, b.bank.ID, 2026)
	if err != nil || got != amount(t, "42") {
		t.Fatalf("OpeningBalance after retry = %s, %v", got, err)
	}
}

func TestOpeningBalanceMaxYear(t *testing.T) {
	ctx := database(t, false)
	b := setup(t, ctx)

	if _, err := b.ledger.OpeningBalance(ctx, b.bank.ID, 9999); !errors.Is(err, ifrs.ErrInvalid) {
		t.Fatalf("OpeningBalance(9999) err = %v, want ErrInvalid", err)
	}

	p, err := b.ledger.OpenFiscalYear(ctx, 9998)
	if err != nil {
		t.Fatalf("OpenFiscalYear(9998) err = %v", err)
	}
	if _, err := b.ledger.CreateBalance(ctx, ifrs.Balance{
		AccountID:   b.bank.ID,
		PeriodID:    p.ID,
		BalanceType: ifrs.BalanceDebit,
		Amount:      amount(t, "75"),
	}); err != nil {
		t.Fatal(err)
	}
	got, err := b.ledger.OpeningBalance(ctx, b.bank.ID, 9998)
	if err != nil || got != amount(t, "75") {
		t.Fatalf("OpeningBalance(9998) = %s, %v", got, err)
	}
}
