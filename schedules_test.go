package ifrs_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	ifrs "github.com/saidey/laravel-go-ifrs"
	"go.laravel.com/db"
	"go.laravel.com/db/mysql"
	"go.laravel.com/db/postgres"
	"go.laravel.com/db/sqlite"
)

type scheduleFixture struct {
	assignmentFixture
	expense ifrs.Account
}

func setupSchedules(t *testing.T, ctx context.Context) scheduleFixture {
	t.Helper()
	f := setupAssignments(t, ctx)
	expense, err := f.ledger.CreateAccount(ctx, "5000", "Operating Expense", ifrs.OperatingExpense)
	if err != nil {
		t.Fatal(err)
	}
	return scheduleFixture{assignmentFixture: f, expense: expense}
}

func postScheduleTxn(
	t *testing.T,
	l *ifrs.Ledger,
	ctx context.Context,
	kind ifrs.TransactionType,
	mainID, lineID int64,
	ref, date, amt string,
	mainDebit bool,
) int64 {
	t.Helper()
	val := amount(t, amt)
	var lines []ifrs.Line
	if mainDebit {
		lines = []ifrs.Line{
			{AccountID: mainID, Debit: val},
			{AccountID: lineID, Credit: val},
		}
	} else {
		lines = []ifrs.Line{
			{AccountID: lineID, Debit: val},
			{AccountID: mainID, Credit: val},
		}
	}
	id, err := l.Post(ctx, ifrs.Journal{
		Type:          kind,
		MainAccountID: mainID,
		Reference:     ref,
		Date:          date,
		Narration:     ref,
		Lines:         lines,
	})
	if err != nil {
		t.Fatalf("post %s (%s): %v", kind, ref, err)
	}
	return id
}

func assignTxn(t *testing.T, l *ifrs.Ledger, ctx context.Context, txnID, clearedID int64, date, amt string) {
	t.Helper()
	_, err := l.Assign(ctx, ifrs.AssignmentRequest{
		TransactionID: txnID,
		ClearedID:     clearedID,
		Date:          date,
		Amount:        amount(t, amt),
	})
	if err != nil {
		t.Fatalf("assign %d -> %d: %v", txnID, clearedID, err)
	}
}

// TestAccountScheduleReceivableParity verifies AccountSchedule against the
// Eloquent IFRS reference fixture in:
// vendor/ekmungai/eloquent-ifrs/tests/Feature/AccountScheduleTest.php::testClientAccountScheduleTest
// (opening balance, client invoice partially cleared by credit note, debit
// journal entry partially cleared by credit journal entry, plus a fully cleared
// invoice that must be excluded).
func TestAccountScheduleReceivableParity(t *testing.T) {
	ctx := database(t, false)
	f := setupSchedules(t, ctx)

	// Opening balance in the 2026 period (dated 2025-12-31, age 365 as of 2026-12-31).
	bal, err := f.ledger.CreateBalance(ctx, ifrs.Balance{
		AccountID:       f.receivable.ID,
		PeriodID:        f.period.ID,
		TransactionType: ifrs.ClientInvoice,
		Date:            "2025-12-31",
		Reference:       "OB-REC-1",
		BalanceType:     ifrs.BalanceDebit,
		Amount:          amount(t, "50.00"),
	})
	if err != nil {
		t.Fatal(err)
	}

	// Client invoice on 2026-11-30 (age 31 as of 2026-12-31), 116.00, partially cleared by 50.00 credit note -> 66.00.
	inv1 := postScheduleTxn(t, f.ledger, ctx, ifrs.ClientInvoice, f.receivable.ID, f.revenue.ID, "IN-1", "2026-11-30", "116.00", true)
	cn1 := postScheduleTxn(t, f.ledger, ctx, ifrs.CreditNote, f.receivable.ID, f.revenue.ID, "CN-1", "2026-12-31", "50.00", false)
	assignTxn(t, f.ledger, ctx, cn1, inv1, "2026-12-31", "50.00")

	// Debit journal entry on 2026-10-31 (age 61 as of 2026-12-31), 75.00, partially cleared by 30.00 credit JN -> 45.00.
	jnDebit := postScheduleTxn(t, f.ledger, ctx, ifrs.JournalEntry, f.receivable.ID, f.revenue.ID, "JN-D1", "2026-10-31", "75.00", true)
	jnCredit := postScheduleTxn(t, f.ledger, ctx, ifrs.JournalEntry, f.receivable.ID, f.revenue.ID, "JN-C1", "2026-12-31", "30.00", false)
	assignTxn(t, f.ledger, ctx, jnCredit, jnDebit, "2026-12-31", "30.00")

	// Fully cleared invoice must be excluded from AccountSchedule.
	invCleared := postScheduleTxn(t, f.ledger, ctx, ifrs.ClientInvoice, f.receivable.ID, f.revenue.ID, "IN-CLR", "2026-12-10", "40.00", true)
	rcCleared := postScheduleTxn(t, f.ledger, ctx, ifrs.ClientReceipt, f.receivable.ID, f.bank.ID, "RC-CLR", "2026-12-11", "40.00", false)
	assignTxn(t, f.ledger, ctx, rcCleared, invCleared, "2026-12-11", "40.00")

	sched, err := f.ledger.AccountSchedule(ctx, f.receivable.ID, "2026-12-31")
	if err != nil {
		t.Fatalf("AccountSchedule: %v", err)
	}
	if sched.Currency != "USD" || sched.Account.ID != f.receivable.ID || sched.AsAt != "2026-12-31" {
		t.Fatalf("unexpected header: %+v", sched)
	}
	if len(sched.Transactions) != 3 {
		t.Fatalf("expected 3 outstanding items (cleared excluded), got %d: %+v", len(sched.Transactions), sched.Transactions)
	}

	// Item 0: opening balance (50.00, cleared 0, uncleared 50.00, age 365).
	it0 := sched.Transactions[0]
	if it0.Source != ifrs.ScheduleSourceBalance || it0.ID != bal.ID || it0.TransactionType != ifrs.ClientInvoice ||
		it0.OriginalAmount != amount(t, "50.00") || it0.ClearedAmount != 0 || it0.UnclearedAmount != amount(t, "50.00") || it0.Age != 365 {
		t.Fatalf("unexpected item 0: %+v", it0)
	}

	// Item 1: debit journal entry (2026-10-31, age 61, 75 - 30 = 45).
	it1 := sched.Transactions[1]
	if it1.Source != ifrs.ScheduleSourceTransaction || it1.ID != jnDebit || it1.TransactionType != ifrs.JournalEntry ||
		it1.OriginalAmount != amount(t, "75.00") || it1.ClearedAmount != amount(t, "30.00") || it1.UnclearedAmount != amount(t, "45.00") || it1.Age != 61 {
		t.Fatalf("unexpected item 1: %+v", it1)
	}

	// Item 2: client invoice (2026-11-30, age 31, 116 - 50 = 66).
	it2 := sched.Transactions[2]
	if it2.Source != ifrs.ScheduleSourceTransaction || it2.ID != inv1 || it2.TransactionType != ifrs.ClientInvoice ||
		it2.OriginalAmount != amount(t, "116.00") || it2.ClearedAmount != amount(t, "50.00") || it2.UnclearedAmount != amount(t, "66.00") || it2.Age != 31 {
		t.Fatalf("unexpected item 2: %+v", it2)
	}

	// Totals: original 241.00, cleared 80.00, uncleared 161.00, totalAge = 365+61+31 = 457, avg = round(457/3) = 152.
	if sched.Balances.OriginalAmount != amount(t, "241.00") ||
		sched.Balances.AmountCleared != amount(t, "80.00") ||
		sched.Balances.UnclearedAmount != amount(t, "161.00") ||
		sched.Balances.TotalAge != 457 ||
		sched.Balances.AverageAge != 152 {
		t.Fatalf("unexpected balances: %+v", sched.Balances)
	}
}

// TestAccountSchedulePayableParity verifies AccountSchedule for PAYABLE accounts
// against vendor/ekmungai/eloquent-ifrs/tests/Feature/AccountScheduleTest.php::testSupplierAccountScheduleTest.
func TestAccountSchedulePayableParity(t *testing.T) {
	ctx := database(t, false)
	f := setupSchedules(t, ctx)

	_, err := f.ledger.CreateBalance(ctx, ifrs.Balance{
		AccountID:       f.payable.ID,
		PeriodID:        f.period.ID,
		TransactionType: ifrs.SupplierBill,
		Date:            "2025-12-31",
		Reference:       "OB-PAY-1",
		BalanceType:     ifrs.BalanceCredit,
		Amount:          amount(t, "60.00"),
	})
	if err != nil {
		t.Fatal(err)
	}

	// Supplier bill (credit payable) 348.00, partially cleared by 85.00 debit note -> 263.00.
	bill := postScheduleTxn(t, f.ledger, ctx, ifrs.SupplierBill, f.payable.ID, f.expense.ID, "BL-1", "2026-11-30", "348.00", false)
	dn := postScheduleTxn(t, f.ledger, ctx, ifrs.DebitNote, f.payable.ID, f.expense.ID, "DN-1", "2026-12-31", "85.00", true)
	assignTxn(t, f.ledger, ctx, dn, bill, "2026-12-31", "85.00")

	// Credit journal entry (credit payable) 278.40, partially cleared by 112.80 debit JN -> 165.60.
	jnCredit := postScheduleTxn(t, f.ledger, ctx, ifrs.JournalEntry, f.payable.ID, f.expense.ID, "JN-PAY-C", "2026-12-31", "278.40", false)
	jnDebit := postScheduleTxn(t, f.ledger, ctx, ifrs.JournalEntry, f.payable.ID, f.expense.ID, "JN-PAY-D", "2026-12-31", "112.80", true)
	assignTxn(t, f.ledger, ctx, jnDebit, jnCredit, "2026-12-31", "112.80")

	// Fully cleared bill must be excluded.
	billCleared := postScheduleTxn(t, f.ledger, ctx, ifrs.SupplierBill, f.payable.ID, f.expense.ID, "BL-CLR", "2026-12-15", "90.00", false)
	pyCleared := postScheduleTxn(t, f.ledger, ctx, ifrs.SupplierPayment, f.payable.ID, f.bank.ID, "PY-CLR", "2026-12-16", "90.00", true)
	assignTxn(t, f.ledger, ctx, pyCleared, billCleared, "2026-12-16", "90.00")

	sched, err := f.ledger.AccountSchedule(ctx, f.payable.ID, "2026-12-31")
	if err != nil {
		t.Fatalf("AccountSchedule payable: %v", err)
	}
	if len(sched.Transactions) != 3 {
		t.Fatalf("expected 3 outstanding payable items, got %d", len(sched.Transactions))
	}
	if sched.Balances.OriginalAmount != amount(t, "686.40") ||
		sched.Balances.AmountCleared != amount(t, "197.80") ||
		sched.Balances.UnclearedAmount != amount(t, "488.60") ||
		sched.Balances.TotalAge != 396 ||
		sched.Balances.AverageAge != 132 {
		t.Fatalf("unexpected payable balances: %+v", sched.Balances)
	}
}

// TestAgingScheduleParity verifies AgingSchedule against the PHP fixture in:
// vendor/ekmungai/eloquent-ifrs/tests/Feature/AgingScheduleTest.php::testReceivablesAgingSchedule
// (2 receivable accounts, opening balance in 365+, partial clearing in current,
// debit JN in 91-180, invoices in 31-90, 181-270, 271-365, and a fully cleared
// third account that must be excluded from Accounts).
func TestAgingScheduleParity(t *testing.T) {
	ctx := database(t, false)
	f := setupSchedules(t, ctx)

	recCleared, err := f.ledger.CreateAccount(ctx, "1102", "Cleared Receivable", ifrs.Receivable)
	if err != nil {
		t.Fatal(err)
	}

	// Account 1:
	// - 365+ (bad debts): opening balance 25.00 dated 2025-12-31 (age 365 on 2026-12-31)
	if _, err := f.ledger.CreateBalance(ctx, ifrs.Balance{
		AccountID:       f.receivable.ID,
		PeriodID:        f.period.ID,
		TransactionType: ifrs.ClientInvoice,
		Date:            "2025-12-31",
		Reference:       "OB-AGE-1",
		BalanceType:     ifrs.BalanceDebit,
		Amount:          amount(t, "25.00"),
	}); err != nil {
		t.Fatal(err)
	}
	// - current: invoice 100.00 on 2026-12-11 (age 20), cleared 50.00 by credit note -> 50.00
	invCur := postScheduleTxn(t, f.ledger, ctx, ifrs.ClientInvoice, f.receivable.ID, f.revenue.ID, "IN-CUR", "2026-12-11", "100.00", true)
	cnCur := postScheduleTxn(t, f.ledger, ctx, ifrs.CreditNote, f.receivable.ID, f.revenue.ID, "CN-CUR", "2026-12-11", "50.00", false)
	assignTxn(t, f.ledger, ctx, cnCur, invCur, "2026-12-11", "50.00")
	// - 91 - 180 days: debit JN 75.00 on 2026-07-31 (age 153)
	postScheduleTxn(t, f.ledger, ctx, ifrs.JournalEntry, f.receivable.ID, f.revenue.ID, "JN-91-180", "2026-07-31", "75.00", true)

	// Account 2:
	// - 31 - 90 days: 100.00 on 2026-10-31 (age 61)
	postScheduleTxn(t, f.ledger, ctx, ifrs.ClientInvoice, f.receivable2.ID, f.revenue.ID, "IN-31-90", "2026-10-31", "100.00", true)
	// - 181 - 270 days: 150.00 on 2026-04-30 (age 245)
	postScheduleTxn(t, f.ledger, ctx, ifrs.ClientInvoice, f.receivable2.ID, f.revenue.ID, "IN-181-270", "2026-04-30", "150.00", true)
	// - 271 - 365 days: 175.00 on 2026-02-28 (age 306)
	postScheduleTxn(t, f.ledger, ctx, ifrs.ClientInvoice, f.receivable2.ID, f.revenue.ID, "IN-271-365", "2026-02-28", "175.00", true)

	// Account 3: fully cleared -> must NOT appear in AgingSchedule.Accounts.
	inv3 := postScheduleTxn(t, f.ledger, ctx, ifrs.ClientInvoice, recCleared.ID, f.revenue.ID, "IN-3-CLR", "2026-12-01", "200.00", true)
	rc3 := postScheduleTxn(t, f.ledger, ctx, ifrs.ClientReceipt, recCleared.ID, f.bank.ID, "RC-3-CLR", "2026-12-02", "200.00", false)
	assignTxn(t, f.ledger, ctx, rc3, inv3, "2026-12-02", "200.00")

	aging, err := f.ledger.AgingSchedule(ctx, ifrs.Receivable, "2026-12-31", nil)
	if err != nil {
		t.Fatalf("AgingSchedule: %v", err)
	}
	if aging.Currency != "USD" || aging.AccountType != ifrs.Receivable || aging.AsAt != "2026-12-31" {
		t.Fatalf("unexpected header: %+v", aging)
	}
	if len(aging.Brackets) != 6 {
		t.Fatalf("expected 6 default brackets, got %d", len(aging.Brackets))
	}

	wantTotals := map[string]ifrs.Amount{
		"current":          amount(t, "50.00"),
		"31 - 90 days":     amount(t, "100.00"),
		"91 - 180 days":    amount(t, "75.00"),
		"181 - 270 days":   amount(t, "150.00"),
		"271 - 365 days":   amount(t, "175.00"),
		"365+ (bad debts)": amount(t, "25.00"),
	}
	for k, want := range wantTotals {
		if aging.Balances[k] != want {
			t.Fatalf("bracket %q: got %s, want %s", k, aging.Balances[k], want)
		}
	}
	if aging.Total != amount(t, "575.00") {
		t.Fatalf("total: got %s, want 575.00", aging.Total)
	}

	if len(aging.Accounts) != 2 {
		t.Fatalf("expected 2 non-zero accounts, got %d", len(aging.Accounts))
	}
	acc0 := aging.Accounts[0]
	if acc0.Account.ID != f.receivable.ID ||
		acc0.Balances["current"] != amount(t, "50.00") ||
		acc0.Balances["31 - 90 days"] != 0 ||
		acc0.Balances["91 - 180 days"] != amount(t, "75.00") ||
		acc0.Balances["181 - 270 days"] != 0 ||
		acc0.Balances["271 - 365 days"] != 0 ||
		acc0.Balances["365+ (bad debts)"] != amount(t, "25.00") ||
		acc0.Total != amount(t, "150.00") {
		t.Fatalf("unexpected account 0: %+v", acc0)
	}
	acc1 := aging.Accounts[1]
	if acc1.Account.ID != f.receivable2.ID ||
		acc1.Balances["current"] != 0 ||
		acc1.Balances["31 - 90 days"] != amount(t, "100.00") ||
		acc1.Balances["91 - 180 days"] != 0 ||
		acc1.Balances["181 - 270 days"] != amount(t, "150.00") ||
		acc1.Balances["271 - 365 days"] != amount(t, "175.00") ||
		acc1.Balances["365+ (bad debts)"] != 0 ||
		acc1.Total != amount(t, "425.00") {
		t.Fatalf("unexpected account 1: %+v", acc1)
	}
}

// TestAgingScheduleBracketBoundaries verifies strict `<` boundary behavior
// matching PHP AgingSchedule::getBracket (age < upperBound).
func TestAgingScheduleBracketBoundaries(t *testing.T) {
	ctx := database(t, false)
	f := setupSchedules(t, ctx)

	// Open a multi-year period or use 2026-12-31 as asAt with 2025-12-31 opening balance for 365.
	// Period 2026 is [2026-01-01, 2027-01-01). AsAt = 2026-12-31:
	// age 0   -> 2026-12-31 -> current (< 30)
	// age 29  -> 2026-12-02 -> current (< 30)
	// age 30  -> 2026-12-01 -> 31 - 90 days (30 <= age < 90)
	// age 89  -> 2026-10-03 -> 31 - 90 days
	// age 90  -> 2026-10-02 -> 91 - 180 days (90 <= age < 180)
	// age 179 -> 2026-07-05 -> 91 - 180 days
	// age 180 -> 2026-07-04 -> 181 - 270 days (180 <= age < 270)
	// age 269 -> 2026-04-06 -> 181 - 270 days
	// age 270 -> 2026-04-05 -> 271 - 365 days (270 <= age < 365)
	// age 364 -> 2026-01-01 -> 271 - 365 days
	// age 365 -> 2025-12-31 (via opening balance) -> 365+ (bad debts)
	cases := []struct {
		ref  string
		date string
		amt  string
	}{
		{"AGE-0", "2026-12-31", "1.00"},
		{"AGE-29", "2026-12-02", "2.00"},
		{"AGE-30", "2026-12-01", "4.00"},
		{"AGE-89", "2026-10-03", "8.00"},
		{"AGE-90", "2026-10-02", "16.00"},
		{"AGE-179", "2026-07-05", "32.00"},
		{"AGE-180", "2026-07-04", "64.00"},
		{"AGE-269", "2026-04-06", "128.00"},
		{"AGE-270", "2026-04-05", "256.00"},
		{"AGE-364", "2026-01-01", "512.00"},
	}
	for _, tc := range cases {
		postScheduleTxn(t, f.ledger, ctx, ifrs.ClientInvoice, f.receivable.ID, f.revenue.ID, tc.ref, tc.date, tc.amt, true)
	}
	if _, err := f.ledger.CreateBalance(ctx, ifrs.Balance{
		AccountID:       f.receivable.ID,
		PeriodID:        f.period.ID,
		TransactionType: ifrs.ClientInvoice,
		Date:            "2025-12-31",
		Reference:       "AGE-365",
		BalanceType:     ifrs.BalanceDebit,
		Amount:          amount(t, "1024.00"),
	}); err != nil {
		t.Fatal(err)
	}

	aging, err := f.ledger.AgingSchedule(ctx, ifrs.Receivable, "2026-12-31", nil)
	if err != nil {
		t.Fatalf("AgingSchedule boundaries: %v", err)
	}
	want := map[string]ifrs.Amount{
		"current":          amount(t, "3.00"),    // 1 + 2
		"31 - 90 days":     amount(t, "12.00"),   // 4 + 8
		"91 - 180 days":    amount(t, "48.00"),   // 16 + 32
		"181 - 270 days":   amount(t, "192.00"),  // 64 + 128
		"271 - 365 days":   amount(t, "768.00"),  // 256 + 512
		"365+ (bad debts)": amount(t, "1024.00"), // 1024
	}
	for k, w := range want {
		if aging.Balances[k] != w {
			t.Fatalf("boundary %q: got %s, want %s", k, aging.Balances[k], w)
		}
	}

	// Custom brackets: 0..14, 15..44, 45+
	b15, b45 := 15, 45
	custom := []ifrs.AgingBracket{
		{Name: "0-14", UpperBound: &b15},
		{Name: "15-44", UpperBound: &b45},
		{Name: "45+", UpperBound: nil},
	}
	customAging, err := f.ledger.AgingSchedule(ctx, ifrs.Receivable, "2026-12-31", custom)
	if err != nil {
		t.Fatalf("AgingSchedule custom: %v", err)
	}
	if customAging.Balances["0-14"] != amount(t, "1.00") ||
		customAging.Balances["15-44"] != amount(t, "6.00") || // age 29 (2) + age 30 (4)
		customAging.Balances["45+"] != amount(t, "2040.00") {
		t.Fatalf("unexpected custom brackets: %+v", customAging.Balances)
	}
}

func TestSchedulesEntityIsolationAndValidation(t *testing.T) {
	ctx := database(t, false)
	f := setupSchedules(t, ctx)
	postScheduleTxn(t, f.ledger, ctx, ifrs.ClientInvoice, f.receivable.ID, f.revenue.ID, "IN-E1", "2026-12-01", "100.00", true)

	other, err := ifrs.CreateEntity(ctx, "Other Co", "EUR")
	if err != nil {
		t.Fatal(err)
	}
	otherLedger := ifrs.ForEntity(other.ID)
	if _, err := otherLedger.OpenPeriod(ctx, "2026-01-01", "2027-01-01"); err != nil {
		t.Fatal(err)
	}
	otherRec, err := otherLedger.CreateAccount(ctx, "1100", "Other Rec", ifrs.Receivable)
	if err != nil {
		t.Fatal(err)
	}
	otherSales, err := otherLedger.CreateAccount(ctx, "4000", "Other Sales", ifrs.OperatingRevenue)
	if err != nil {
		t.Fatal(err)
	}
	postScheduleTxn(t, otherLedger, ctx, ifrs.ClientInvoice, otherRec.ID, otherSales.ID, "IN-E2", "2026-12-01", "999.00", true)

	// Cross-entity AccountSchedule is refused with ErrNotFound.
	if _, err := f.ledger.AccountSchedule(ctx, otherRec.ID, "2026-12-31"); !errors.Is(err, ifrs.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for cross-entity AccountSchedule, got %v", err)
	}

	// AgingSchedule only sees the caller's entity and reporting currency.
	aging, err := f.ledger.AgingSchedule(ctx, ifrs.Receivable, "2026-12-31", nil)
	if err != nil {
		t.Fatal(err)
	}
	if aging.Total != amount(t, "100.00") || len(aging.Accounts) != 1 || aging.Accounts[0].Account.ID != f.receivable.ID {
		t.Fatalf("entity isolation violated in AgingSchedule: %+v", aging)
	}

	// Non-receivable/payable account types are rejected.
	if _, err := f.ledger.AccountSchedule(ctx, f.bank.ID, "2026-12-31"); !errors.Is(err, ifrs.ErrInvalidAccountType) {
		t.Fatalf("expected ErrInvalidAccountType for bank AccountSchedule, got %v", err)
	}
	if _, err := f.ledger.AgingSchedule(ctx, ifrs.Bank, "2026-12-31", nil); !errors.Is(err, ifrs.ErrInvalidAccountType) {
		t.Fatalf("expected ErrInvalidAccountType for bank AgingSchedule, got %v", err)
	}

	// Missing period & invalid inputs.
	if _, err := f.ledger.AccountSchedule(ctx, f.receivable.ID, "2025-12-31"); !errors.Is(err, ifrs.ErrPeriodMissing) {
		t.Fatalf("expected ErrPeriodMissing, got %v", err)
	}
	if _, err := f.ledger.AgingSchedule(ctx, ifrs.Receivable, "2025-12-31", nil); !errors.Is(err, ifrs.ErrPeriodMissing) {
		t.Fatalf("expected ErrPeriodMissing, got %v", err)
	}
	if _, err := f.ledger.AccountSchedule(ctx, 0, "2026-12-31"); !errors.Is(err, ifrs.ErrInvalid) {
		t.Fatalf("expected ErrInvalid for zero accountID, got %v", err)
	}
	if _, err := f.ledger.AccountSchedule(ctx, f.receivable.ID, "bad-date"); !errors.Is(err, ifrs.ErrInvalid) {
		t.Fatalf("expected ErrInvalid for bad date, got %v", err)
	}

	b10 := 10
	if _, err := f.ledger.AgingSchedule(ctx, ifrs.Receivable, "2026-12-31", []ifrs.AgingBracket{
		{Name: "dup", UpperBound: &b10},
		{Name: "dup", UpperBound: nil},
	}); !errors.Is(err, ifrs.ErrInvalid) {
		t.Fatalf("expected ErrInvalid for duplicate bracket names, got %v", err)
	}
}

// TestSchedulesReportingCurrency verifies that foreign-currency invoices are
// reported in the entity's reporting currency.
func TestSchedulesReportingCurrency(t *testing.T) {
	ctx := database(t, false)
	f := setupSchedules(t, ctx)

	eur, err := f.ledger.CreateCurrency(ctx, "EUR", "Euro")
	if err != nil {
		t.Fatal(err)
	}
	rate, err := ifrs.ParseRate("1.25000000")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ledger.CreateExchangeRate(ctx, eur.ID, "2026-01-01", "", rate); err != nil {
		t.Fatal(err)
	}

	if _, err := f.ledger.Post(ctx, ifrs.Journal{
		Type:          ifrs.ClientInvoice,
		MainAccountID: f.receivable.ID,
		CurrencyID:    eur.ID,
		Reference:     "IN-FX-1",
		Date:          "2026-12-20",
		Narration:     "FX invoice",
		Lines: []ifrs.Line{
			{AccountID: f.receivable.ID, Debit: amount(t, "100.00")},
			{AccountID: f.revenue.ID, Credit: amount(t, "100.00")},
		},
	}); err != nil {
		t.Fatal(err)
	}

	sched, err := f.ledger.AccountSchedule(ctx, f.receivable.ID, "2026-12-31")
	if err != nil {
		t.Fatal(err)
	}
	if sched.Currency != "USD" || sched.Balances.UnclearedAmount != amount(t, "125.00") {
		t.Fatalf("expected USD 125.00, got currency=%s uncleared=%s", sched.Currency, sched.Balances.UnclearedAmount)
	}

	aging, err := f.ledger.AgingSchedule(ctx, ifrs.Receivable, "2026-12-31", nil)
	if err != nil {
		t.Fatal(err)
	}
	if aging.Currency != "USD" || aging.Balances["current"] != amount(t, "125.00") {
		t.Fatalf("expected USD 125.00 in current, got currency=%s current=%s", aging.Currency, aging.Balances["current"])
	}
}

// TestSchedulesPostAsAtClearances verifies that clearances dated after asAt do
// not reduce asAt balances, while appearing as cleared at a later asAt.
func TestSchedulesPostAsAtClearances(t *testing.T) {
	ctx := database(t, false)
	f := setupSchedules(t, ctx)

	invFull := postScheduleTxn(t, f.ledger, ctx, ifrs.ClientInvoice, f.receivable.ID, f.revenue.ID, "IN-POST-1", "2026-11-10", "100.00", true)
	invPart := postScheduleTxn(t, f.ledger, ctx, ifrs.ClientInvoice, f.receivable.ID, f.revenue.ID, "IN-POST-2", "2026-11-15", "200.00", true)

	// Partial clearance on/before asAt.
	rcptBefore := postScheduleTxn(t, f.ledger, ctx, ifrs.ClientReceipt, f.receivable.ID, f.bank.ID, "RC-PRE-1", "2026-11-20", "50.00", false)
	assignTxn(t, f.ledger, ctx, rcptBefore, invPart, "2026-11-20", "50.00")

	// Full and remaining clearances dated after asAt (2026-11-30).
	rcptAfter1 := postScheduleTxn(t, f.ledger, ctx, ifrs.ClientReceipt, f.receivable.ID, f.bank.ID, "RC-POST-1", "2026-12-05", "100.00", false)
	assignTxn(t, f.ledger, ctx, rcptAfter1, invFull, "2026-12-05", "100.00")
	rcptAfter2 := postScheduleTxn(t, f.ledger, ctx, ifrs.ClientReceipt, f.receivable.ID, f.bank.ID, "RC-POST-2", "2026-12-10", "150.00", false)
	assignTxn(t, f.ledger, ctx, rcptAfter2, invPart, "2026-12-10", "150.00")

	// At 2026-11-30, post-asAt clearances must be excluded.
	schedBefore, err := f.ledger.AccountSchedule(ctx, f.receivable.ID, "2026-11-30")
	if err != nil {
		t.Fatal(err)
	}
	if len(schedBefore.Transactions) != 2 {
		t.Fatalf("expected 2 outstanding transactions at 2026-11-30, got %d", len(schedBefore.Transactions))
	}
	if schedBefore.Transactions[0].ID != invFull ||
		schedBefore.Transactions[0].ClearedAmount != 0 ||
		schedBefore.Transactions[0].UnclearedAmount != amount(t, "100.00") {
		t.Fatalf("unexpected invFull at 2026-11-30: %+v", schedBefore.Transactions[0])
	}
	if schedBefore.Transactions[1].ID != invPart ||
		schedBefore.Transactions[1].ClearedAmount != amount(t, "50.00") ||
		schedBefore.Transactions[1].UnclearedAmount != amount(t, "150.00") {
		t.Fatalf("unexpected invPart at 2026-11-30: %+v", schedBefore.Transactions[1])
	}
	if schedBefore.Balances.UnclearedAmount != amount(t, "250.00") {
		t.Fatalf("expected total uncleared 250.00 at 2026-11-30, got %s", schedBefore.Balances.UnclearedAmount)
	}

	agingBefore, err := f.ledger.AgingSchedule(ctx, ifrs.Receivable, "2026-11-30", nil)
	if err != nil {
		t.Fatal(err)
	}
	if agingBefore.Total != amount(t, "250.00") || agingBefore.Balances["current"] != amount(t, "250.00") {
		t.Fatalf("expected aging total 250.00 in current at 2026-11-30, got total=%s current=%s", agingBefore.Total, agingBefore.Balances["current"])
	}

	// At 2026-12-15, both invoices are fully cleared.
	schedAfter, err := f.ledger.AccountSchedule(ctx, f.receivable.ID, "2026-12-15")
	if err != nil {
		t.Fatal(err)
	}
	if len(schedAfter.Transactions) != 0 || schedAfter.Balances.UnclearedAmount != 0 {
		t.Fatalf("expected 0 outstanding transactions at 2026-12-15, got %d (uncleared=%s)", len(schedAfter.Transactions), schedAfter.Balances.UnclearedAmount)
	}

	agingAfter, err := f.ledger.AgingSchedule(ctx, ifrs.Receivable, "2026-12-15", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(agingAfter.Accounts) != 0 || agingAfter.Total != 0 {
		t.Fatalf("expected empty aging at 2026-12-15, got accounts=%d total=%s", len(agingAfter.Accounts), agingAfter.Total)
	}
}

func TestSchedulesBeforeClosingMigration(t *testing.T) {
	ctx := database(t, true)
	f := setupSchedules(t, ctx)
	postScheduleTxn(t, f.ledger, ctx, ifrs.ClientInvoice, f.receivable.ID, f.revenue.ID, "INV", "2026-11-01", "110", true)
	if _, err := db.Exec(ctx, "DROP TABLE ifrs_closing_transactions"); err != nil {
		t.Fatal(err)
	}
	schedule, err := f.ledger.AccountSchedule(ctx, f.receivable.ID, "2026-12-31")
	if err != nil || schedule.Balances.UnclearedAmount != amount(t, "110") {
		t.Fatalf("AccountSchedule = %+v, %v", schedule, err)
	}
	aging, err := f.ledger.AgingSchedule(ctx, ifrs.Receivable, "2026-12-31", nil)
	if err != nil || aging.Total != amount(t, "110") {
		t.Fatalf("AgingSchedule = %+v, %v", aging, err)
	}
}

func TestAgingScheduleManyTransactionsQueryBudget(t *testing.T) {
	url := os.Getenv("IFRS_TEST_DATABASE_URL")
	if url == "" {
		url = "sqlite:" + filepath.ToSlash(filepath.Join(t.TempDir(), "aging.sqlite"))
	}
	var mu sync.Mutex
	queries := 0
	conn, err := db.Open(db.Config{URL: url, Listener: func(_ context.Context, _ db.ExecutedQuery) { mu.Lock(); queries++; mu.Unlock() }}, sqlite.Driver, postgres.Driver, mysql.Driver)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	ctx := conn.Context(context.Background())
	if _, err := (db.Migrator{DB: conn, Migrations: ifrs.Migrations()}).Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	f := setupSchedules(t, ctx)
	third, err := f.ledger.CreateAccount(ctx, "1102", "Third Receivable", ifrs.Receivable)
	if err != nil {
		t.Fatal(err)
	}
	accounts := []ifrs.Account{f.receivable, f.receivable2, third}
	expected := make(map[int64]ifrs.Amount)
	for i := 0; i < 5000; i++ {
		account := accounts[i%len(accounts)]
		postScheduleTxn(t, f.ledger, ctx, ifrs.ClientInvoice, account.ID, f.revenue.ID, fmt.Sprintf("many-%d", i), "2026-11-30", "1.0001", true)
		expected[account.ID] += amount(t, "1.0001")
	}
	mu.Lock()
	queries = 0
	mu.Unlock()
	aging, err := f.ledger.AgingSchedule(ctx, ifrs.Receivable, "2026-12-31", nil)
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	gotQueries := queries
	mu.Unlock()
	if gotQueries > 15 {
		t.Fatalf("aging used %d queries, want at most 15", gotQueries)
	}
	if len(aging.Accounts) != len(accounts) {
		t.Fatalf("got %d accounts", len(aging.Accounts))
	}
	var total ifrs.Amount
	for _, account := range aging.Accounts {
		want := expected[account.Account.ID]
		if account.Total != want || account.Balances["31 - 90 days"] != want {
			t.Fatalf("account %d: %+v, want %s", account.Account.ID, account, want)
		}
		total += want
	}
	if aging.Total != total || aging.Balances["31 - 90 days"] != total {
		t.Fatalf("aging = %+v, want %s", aging, total)
	}
}
