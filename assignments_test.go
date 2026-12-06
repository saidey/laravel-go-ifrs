package ifrs_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"

	ifrs "github.com/saidey/laravel-go-ifrs"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
)

type assignmentFixture struct {
	books
	receivable, receivable2, payable ifrs.Account
}

func setupAssignments(t *testing.T, ctx context.Context) assignmentFixture {
	t.Helper()
	b := setup(t, ctx)
	rec, err := b.ledger.CreateAccount(ctx, "1100", "Accounts Receivable", ifrs.Receivable)
	if err != nil {
		t.Fatal(err)
	}
	rec2, err := b.ledger.CreateAccount(ctx, "1101", "Other Receivable", ifrs.Receivable)
	if err != nil {
		t.Fatal(err)
	}
	pay, err := b.ledger.CreateAccount(ctx, "2000", "Accounts Payable", ifrs.Payable)
	if err != nil {
		t.Fatal(err)
	}
	return assignmentFixture{books: b, receivable: rec, receivable2: rec2, payable: pay}
}

func postTyped(t *testing.T, l *ifrs.Ledger, ctx context.Context, kind ifrs.TransactionType, mainID, lineID int64, ref, amt string, mainDebit bool) int64 {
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
		Date:          "2026-12-06",
		Narration:     ref,
		Lines:         lines,
	})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestAssignmentPartialAndFullSettlement(t *testing.T) {
	ctx := database(t, false)
	f := setupAssignments(t, ctx)

	inv := postTyped(t, f.ledger, ctx, ifrs.ClientInvoice, f.receivable.ID, f.revenue.ID, "INV-1", "100.00", true)
	rc1 := postTyped(t, f.ledger, ctx, ifrs.ClientReceipt, f.receivable.ID, f.bank.ID, "RC-1", "40.00", false)
	rc2 := postTyped(t, f.ledger, ctx, ifrs.ClientReceipt, f.receivable.ID, f.bank.ID, "RC-2", "75.00", false)

	a1, err := f.ledger.Assign(ctx, ifrs.AssignmentRequest{
		TransactionID: rc1,
		ClearedID:     inv,
		Date:          "2026-12-06",
		Amount:        amount(t, "40.00"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if a1.ClearedType != ifrs.ClearedTransaction || a1.Amount != amount(t, "40.00") {
		t.Fatalf("unexpected assignment: %+v", a1)
	}

	cleared, err := f.ledger.ClearedAmount(ctx, inv)
	if err != nil || cleared != amount(t, "40.00") {
		t.Fatalf("ClearedAmount(inv) = %s, %v; want 40.0000", cleared, err)
	}
	outInv, err := f.ledger.Outstanding(ctx, inv)
	if err != nil || outInv != amount(t, "60.00") {
		t.Fatalf("Outstanding(inv) = %s, %v; want 60.0000", outInv, err)
	}
	outRC1, err := f.ledger.Outstanding(ctx, rc1)
	if err != nil || outRC1 != 0 {
		t.Fatalf("Outstanding(rc1) = %s, %v; want 0.0000", outRC1, err)
	}

	if _, err := f.ledger.Assign(ctx, ifrs.AssignmentRequest{
		TransactionID: rc2,
		ClearedID:     inv,
		Date:          "2026-12-06",
		Amount:        amount(t, "60.00"),
	}); err != nil {
		t.Fatal(err)
	}
	cleared, err = f.ledger.ClearedAmount(ctx, inv)
	if err != nil || cleared != amount(t, "100.00") {
		t.Fatalf("ClearedAmount(inv) = %s, %v; want 100.0000", cleared, err)
	}
	outInv, err = f.ledger.Outstanding(ctx, inv)
	if err != nil || outInv != 0 {
		t.Fatalf("Outstanding(inv) = %s, %v; want 0.0000", outInv, err)
	}
	outRC2, err := f.ledger.Outstanding(ctx, rc2)
	if err != nil || outRC2 != amount(t, "15.00") {
		t.Fatalf("Outstanding(rc2) = %s, %v; want 15.0000", outRC2, err)
	}

	expense, err := f.ledger.CreateAccount(ctx, "5000", "Expenses", ifrs.OperatingExpense)
	if err != nil {
		t.Fatal(err)
	}
	bill := postTyped(t, f.ledger, ctx, ifrs.SupplierBill, f.payable.ID, expense.ID, "BL-1", "100.00", false)
	pay := postTyped(t, f.ledger, ctx, ifrs.SupplierPayment, f.payable.ID, f.bank.ID, "PY-1", "100.00", true)
	if _, err := f.ledger.Assign(ctx, ifrs.AssignmentRequest{
		TransactionID: pay,
		ClearedID:     bill,
		Date:          "2026-12-06",
		Amount:        amount(t, "100.00"),
	}); err != nil {
		t.Fatal(err)
	}
	if outBill, err := f.ledger.Outstanding(ctx, bill); err != nil || outBill != 0 {
		t.Fatalf("Outstanding(bill) = %s, %v; want 0.0000", outBill, err)
	}
	if outPay, err := f.ledger.Outstanding(ctx, pay); err != nil || outPay != 0 {
		t.Fatalf("Outstanding(pay) = %s, %v; want 0.0000", outPay, err)
	}
}

func TestAssignmentSequentialOverClearance(t *testing.T) {
	ctx := database(t, false)
	f := setupAssignments(t, ctx)

	inv := postTyped(t, f.ledger, ctx, ifrs.ClientInvoice, f.receivable.ID, f.revenue.ID, "INV-SEQ", "100.00", true)
	rc := postTyped(t, f.ledger, ctx, ifrs.ClientReceipt, f.receivable.ID, f.bank.ID, "RC-SEQ", "120.00", false)

	if _, err := f.ledger.Assign(ctx, ifrs.AssignmentRequest{
		TransactionID: rc,
		ClearedID:     inv,
		Date:          "2026-12-06",
		Amount:        amount(t, "60.00"),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.ledger.Assign(ctx, ifrs.AssignmentRequest{
		TransactionID: rc,
		ClearedID:     inv,
		Date:          "2026-12-06",
		Amount:        amount(t, "50.00"),
	}); !errors.Is(err, ifrs.ErrOverClearance) {
		t.Fatalf("second Assign err = %v, want %v", err, ifrs.ErrOverClearance)
	}
	if cleared, err := f.ledger.ClearedAmount(ctx, inv); err != nil || cleared != amount(t, "60.00") {
		t.Fatalf("ClearedAmount = %s, %v; want 60.0000", cleared, err)
	}
	if outInv, err := f.ledger.Outstanding(ctx, inv); err != nil || outInv != amount(t, "40.00") {
		t.Fatalf("Outstanding(inv) = %s, %v; want 40.0000", outInv, err)
	}
	if outRC, err := f.ledger.Outstanding(ctx, rc); err != nil || outRC != amount(t, "60.00") {
		t.Fatalf("Outstanding(rc) = %s, %v; want 60.0000", outRC, err)
	}
}

func TestAssignmentValidationParity(t *testing.T) {
	ctx := database(t, true)
	f := setupAssignments(t, ctx)

	inv := postTyped(t, f.ledger, ctx, ifrs.ClientInvoice, f.receivable.ID, f.revenue.ID, "INV-P", "100.00", true)
	rc := postTyped(t, f.ledger, ctx, ifrs.ClientReceipt, f.receivable.ID, f.bank.ID, "RC-P", "80.00", false)
	rcOtherAcct := postTyped(t, f.ledger, ctx, ifrs.ClientReceipt, f.receivable2.ID, f.bank.ID, "RC-OTHER", "80.00", false)
	jnDebit1 := postTyped(t, f.ledger, ctx, ifrs.JournalEntry, f.receivable.ID, f.revenue.ID, "JN-D1", "50.00", true)
	jnDebit2 := postTyped(t, f.ledger, ctx, ifrs.JournalEntry, f.receivable.ID, f.revenue.ID, "JN-D2", "50.00", true)
	jnCredit := postTyped(t, f.ledger, ctx, ifrs.JournalEntry, f.receivable.ID, f.bank.ID, "JN-C1", "50.00", false)

	// Unposted journal (header without entries).
	unpostedID, err := db.Table("ifrs_journals").InsertGetID(ctx, db.Values{
		"entity_id":       f.entity.ID,
		"period_id":       f.period.ID,
		"reference":       "UNPOSTED",
		"date":            "2026-12-06",
		"narration":       "unposted",
		"type":            string(ifrs.ClientReceipt),
		"main_account_id": f.receivable.ID,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Compound journal (more than one entry on main_account_id).
	compoundID, err := db.Table("ifrs_journals").InsertGetID(ctx, db.Values{
		"entity_id":       f.entity.ID,
		"period_id":       f.period.ID,
		"reference":       "COMPOUND",
		"date":            "2026-12-06",
		"narration":       "compound",
		"type":            string(ifrs.JournalEntry),
		"main_account_id": f.receivable.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Table("ifrs_entries").Insert(ctx,
		db.Values{"entity_id": f.entity.ID, "journal_id": compoundID, "account_id": f.receivable.ID, "debit": 0, "credit": int64(amount(t, "30.00"))},
		db.Values{"entity_id": f.entity.ID, "journal_id": compoundID, "account_id": f.receivable.ID, "debit": 0, "credit": int64(amount(t, "20.00"))},
		db.Values{"entity_id": f.entity.ID, "journal_id": compoundID, "account_id": f.bank.ID, "debit": int64(amount(t, "50.00")), "credit": 0},
	); err != nil {
		t.Fatal(err)
	}

	// MixedAssignment setup: jnCredit clears jnDebit1, so jnCredit is Assigned and jnDebit1 is Cleared.
	if _, err := f.ledger.Assign(ctx, ifrs.AssignmentRequest{
		TransactionID: jnCredit,
		ClearedID:     jnDebit1,
		Date:          "2026-12-06",
		Amount:        amount(t, "10.00"),
	}); err != nil {
		t.Fatal(err)
	}
	invForMixed := postTyped(t, f.ledger, ctx, ifrs.JournalEntry, f.receivable.ID, f.bank.ID, "JN-MIX-C", "50.00", false)
	rcForMixed := postTyped(t, f.ledger, ctx, ifrs.JournalEntry, f.receivable.ID, f.revenue.ID, "JN-MIX-D", "50.00", true)

	tests := []struct {
		name string
		req  ifrs.AssignmentRequest
		want error
	}{
		{
			name: "UnassignableTransaction",
			req:  ifrs.AssignmentRequest{TransactionID: inv, ClearedID: jnDebit2, Date: "2026-12-06", Amount: amount(t, "10.00")},
			want: ifrs.ErrUnassignableTransaction,
		},
		{
			name: "UnclearableTransaction",
			req:  ifrs.AssignmentRequest{TransactionID: rc, ClearedID: rcOtherAcct, Date: "2026-12-06", Amount: amount(t, "10.00")},
			want: ifrs.ErrUnclearableTransaction,
		},
		{
			name: "NegativeAmount",
			req:  ifrs.AssignmentRequest{TransactionID: rc, ClearedID: inv, Date: "2026-12-06", Amount: amount(t, "-10.00")},
			want: ifrs.ErrNegativeAmount,
		},
		{
			name: "SelfClearance",
			req:  ifrs.AssignmentRequest{TransactionID: jnDebit2, ClearedID: jnDebit2, Date: "2026-12-06", Amount: amount(t, "10.00")},
			want: ifrs.ErrSelfClearance,
		},
		{
			name: "UnpostedAssignment",
			req:  ifrs.AssignmentRequest{TransactionID: unpostedID, ClearedID: inv, Date: "2026-12-06", Amount: amount(t, "10.00")},
			want: ifrs.ErrUnpostedAssignment,
		},
		{
			name: "InvalidClearanceAccount",
			req:  ifrs.AssignmentRequest{TransactionID: rcOtherAcct, ClearedID: inv, Date: "2026-12-06", Amount: amount(t, "10.00")},
			want: ifrs.ErrInvalidClearanceAccount,
		},
		{
			name: "InvalidClearanceCurrency",
			req:  ifrs.AssignmentRequest{TransactionID: rc, ClearedID: inv, Date: "2026-12-06", Amount: amount(t, "10.00"), Currency: "EUR"},
			want: ifrs.ErrInvalidClearanceCurrency,
		},
		{
			name: "InvalidClearanceEntry",
			req:  ifrs.AssignmentRequest{TransactionID: jnDebit2, ClearedID: inv, Date: "2026-12-06", Amount: amount(t, "10.00")},
			want: ifrs.ErrInvalidClearanceEntry,
		},
		{
			name: "InsufficientBalance",
			req:  ifrs.AssignmentRequest{TransactionID: rc, ClearedID: inv, Date: "2026-12-06", Amount: amount(t, "90.00")},
			want: ifrs.ErrInsufficientBalance,
		},
		{
			name: "OverClearance",
			req:  ifrs.AssignmentRequest{TransactionID: rc, ClearedID: jnDebit2, Date: "2026-12-06", Amount: amount(t, "60.00")},
			want: ifrs.ErrOverClearance,
		},
		{
			name: "MixedAssignment_ClearedAssignedTransaction",
			req:  ifrs.AssignmentRequest{TransactionID: rcForMixed, ClearedID: jnCredit, Date: "2026-12-06", Amount: amount(t, "10.00")},
			want: ifrs.ErrMixedAssignment,
		},
		{
			name: "MixedAssignment_AssignClearedTransaction",
			req:  ifrs.AssignmentRequest{TransactionID: jnDebit1, ClearedID: invForMixed, Date: "2026-12-06", Amount: amount(t, "10.00")},
			want: ifrs.ErrMixedAssignment,
		},
		{
			name: "InvalidTransaction_Compound",
			req:  ifrs.AssignmentRequest{TransactionID: compoundID, ClearedID: inv, Date: "2026-12-06", Amount: amount(t, "10.00")},
			want: ifrs.ErrInvalidTransaction,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := f.ledger.Assign(ctx, tt.req)
			if !errors.Is(err, tt.want) {
				t.Fatalf("Assign(%s) err = %v, want %v", tt.name, err, tt.want)
			}
		})
	}
}

func TestAssignmentCrossEntityRefusal(t *testing.T) {
	ctx := database(t, false)
	f1 := setupAssignments(t, ctx)
	f2 := setupAssignments(t, ctx)

	inv1 := postTyped(t, f1.ledger, ctx, ifrs.ClientInvoice, f1.receivable.ID, f1.revenue.ID, "INV-E1", "100.00", true)
	rc2 := postTyped(t, f2.ledger, ctx, ifrs.ClientReceipt, f2.receivable.ID, f2.bank.ID, "RC-E2", "100.00", false)

	if _, err := f1.ledger.Assign(ctx, ifrs.AssignmentRequest{
		TransactionID: rc2,
		ClearedID:     inv1,
		Date:          "2026-12-06",
		Amount:        amount(t, "50.00"),
	}); !errors.Is(err, ifrs.ErrNotFound) {
		t.Fatalf("cross-entity Assign err = %v, want %v", err, ifrs.ErrNotFound)
	}

	if _, err := db.Exec(ctx,
		"INSERT INTO ifrs_assignments (entity_id, transaction_id, cleared_id, cleared_type, date, amount) VALUES (?, ?, ?, ?, ?, ?)",
		f1.entity.ID, rc2, inv1, ifrs.ClearedTransaction, "2026-12-06", "50.0000",
	); err == nil {
		t.Fatal("cross-entity SQL insert into ifrs_assignments succeeded; expected FK failure")
	}
}

func TestAssignmentConcurrencyPreventsOverClearance(t *testing.T) {
	ctx := database(t, false)
	f := setupAssignments(t, ctx)

	inv := postTyped(t, f.ledger, ctx, ifrs.ClientInvoice, f.receivable.ID, f.revenue.ID, "INV-CONC", "100.00", true)
	rc1 := postTyped(t, f.ledger, ctx, ifrs.ClientReceipt, f.receivable.ID, f.bank.ID, "RC-CONC-1", "60.00", false)
	rc2 := postTyped(t, f.ledger, ctx, ifrs.ClientReceipt, f.receivable.ID, f.bank.ID, "RC-CONC-2", "60.00", false)

	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, rc := range []int64{rc1, rc2} {
		wg.Add(1)
		go func(idx int, rcID int64) {
			defer wg.Done()
			_, errs[idx] = f.ledger.Assign(ctx, ifrs.AssignmentRequest{
				TransactionID: rcID,
				ClearedID:     inv,
				Date:          "2026-12-06",
				Amount:        amount(t, "60.00"),
			})
		}(i, rc)
	}
	wg.Wait()

	var okCount, overCount int
	for _, err := range errs {
		switch {
		case err == nil:
			okCount++
		case errors.Is(err, ifrs.ErrOverClearance):
			overCount++
		default:
			t.Fatalf("unexpected concurrent error: %v", err)
		}
	}
	if okCount != 1 || overCount != 1 {
		t.Fatalf("concurrent Assign outcomes: ok=%d over=%d (errs=%v)", okCount, overCount, errs)
	}
	if cleared, err := f.ledger.ClearedAmount(ctx, inv); err != nil || cleared != amount(t, "60.00") {
		t.Fatalf("ClearedAmount = %s, %v; want 60.0000", cleared, err)
	}
	if outInv, err := f.ledger.Outstanding(ctx, inv); err != nil || outInv != amount(t, "40.00") {
		t.Fatalf("Outstanding(inv) = %s, %v; want 40.0000", outInv, err)
	}
}

func TestAssignmentsMigrationUpgradesAndRetries(t *testing.T) {
	conn, err := db.Open(db.Config{URL: "sqlite:" + filepath.ToSlash(filepath.Join(t.TempDir(), "upgrade.sqlite"))}, sqlite.Driver)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx := conn.Context(context.Background())
	migrations := ifrs.Migrations()
	if _, err := (db.Migrator{DB: conn, Migrations: migrations[:8]}).Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	b := setup(t, ctx)
	if _, err := b.ledger.Post(ctx, b.sale(t, "pre-upgrade")); err != nil {
		t.Fatal(err)
	}
	if _, err := (db.Migrator{DB: conn, Migrations: migrations}).Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	// Retryability: running the assignment migrations again must be a no-op.
	for i := 0; i < 2; i++ {
		if err := migrations[8].Run(ctx); err != nil {
			t.Fatalf("retry assignments %d: %v", i, err)
		}
		if err := migrations[9].Run(ctx); err != nil {
			t.Fatalf("retry assignment forex %d: %v", i, err)
		}
	}
	rec, err := b.ledger.CreateAccount(ctx, "1100", "Receivable", ifrs.Receivable)
	if err != nil {
		t.Fatal(err)
	}
	inv := postTyped(t, b.ledger, ctx, ifrs.ClientInvoice, rec.ID, b.revenue.ID, "INV-UPG", "50.00", true)
	rc := postTyped(t, b.ledger, ctx, ifrs.ClientReceipt, rec.ID, b.bank.ID, "RC-UPG", "50.00", false)
	if _, err := b.ledger.Assign(ctx, ifrs.AssignmentRequest{
		TransactionID: rc,
		ClearedID:     inv,
		Date:          "2026-12-06",
		Amount:        amount(t, "50.00"),
	}); err != nil {
		t.Fatal(err)
	}
}

func TestAssignmentsLargeAmountExact(t *testing.T) {
	ctx := database(t, false)
	b := setup(t, ctx)
	rec, err := b.ledger.CreateAccount(ctx, "1100", "Receivable", ifrs.Receivable)
	if err != nil {
		t.Fatal(err)
	}
	// Exceeds 15 significant digits (2^53 ten-thousandths = 900719925474.0992),
	// which would lose precision if stored as SQLite REAL via DECIMAL affinity.
	large := "900719925474.0993"
	inv := postTyped(t, b.ledger, ctx, ifrs.ClientInvoice, rec.ID, b.revenue.ID, "INV-BIG", large, true)
	rc := postTyped(t, b.ledger, ctx, ifrs.ClientReceipt, rec.ID, b.bank.ID, "RC-BIG", large, false)
	if _, err := b.ledger.Assign(ctx, ifrs.AssignmentRequest{
		TransactionID: rc,
		ClearedID:     inv,
		Date:          "2026-12-06",
		Amount:        amount(t, large),
	}); err != nil {
		t.Fatal(err)
	}
	cleared, err := b.ledger.ClearedAmount(ctx, inv)
	if err != nil || cleared != amount(t, large) {
		t.Fatalf("ClearedAmount = %s, %v; want %s", cleared, err, large)
	}
	out, err := b.ledger.Outstanding(ctx, inv)
	if err != nil || out != 0 {
		t.Fatalf("Outstanding = %s, %v; want 0", out, err)
	}
}

func postTypedFX(t *testing.T, l *ifrs.Ledger, ctx context.Context, kind ifrs.TransactionType, mainID, lineID, currencyID, rateID int64, ref, date, amt string, mainDebit bool) int64 {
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
		Type:           kind,
		MainAccountID:  mainID,
		CurrencyID:     currencyID,
		ExchangeRateID: rateID,
		Reference:      ref,
		Date:           date,
		Narration:      ref,
		Lines:          lines,
	})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func rate(t *testing.T, s string) ifrs.Rate {
	t.Helper()
	r, err := ifrs.ParseRate(s)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// TestAssignmentForeignCurrencyParityGainAndLoss pins realised forex posting to
// eloquent-ifrs (tests/Unit/AssignmentTest.php::testRealizedForexGain & testRealizedForexLoss,
// and src/Models/Ledger.php::postForex):
//   - Receivable gain: Invoice 100 @ 100, Receipt 100 @ 110 -> Debit Receivable 1000, Credit Forex 1000 (forex closing = -1000)
//   - Payable gain:    Bill 100 @ 110, Payment 50 @ 100 -> Debit Payable 500, Credit Forex 500 (forex closing = -500)
//   - Receivable loss: Invoice 100 @ 110, Receipt 50 @ 100 -> Credit Receivable 500, Debit Forex 500 (forex closing = +500)
//   - Payable loss:    Bill 100 @ 100, Payment 100 @ 110 -> Credit Payable 1000, Debit Forex 1000 (forex closing = +1000)
func TestAssignmentForeignCurrencyParityGainAndLoss(t *testing.T) {
	ctx := database(t, false)
	f := setupAssignments(t, ctx)

	eur, err := f.ledger.CreateCurrency(ctx, "EUR", "Euro")
	if err != nil {
		t.Fatal(err)
	}
	eurBank, err := f.ledger.CreateAccount(ctx, "1010", "EUR Bank", ifrs.Bank)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.ledger.SetAccountCurrency(ctx, eurBank.ID, eur.ID); err != nil {
		t.Fatal(err)
	}
	expense, err := f.ledger.CreateAccount(ctx, "5000", "Expenses", ifrs.OperatingExpense)
	if err != nil {
		t.Fatal(err)
	}
	forexGainRec, err := f.ledger.CreateAccount(ctx, "7100", "Forex Gain Rec", ifrs.NonOperatingRevenue)
	if err != nil {
		t.Fatal(err)
	}
	forexGainPay, err := f.ledger.CreateAccount(ctx, "7101", "Forex Gain Pay", ifrs.NonOperatingRevenue)
	if err != nil {
		t.Fatal(err)
	}
	forexLossRec, err := f.ledger.CreateAccount(ctx, "7200", "Forex Loss Rec", ifrs.NonOperatingRevenue)
	if err != nil {
		t.Fatal(err)
	}
	forexLossPay, err := f.ledger.CreateAccount(ctx, "7201", "Forex Loss Pay", ifrs.NonOperatingRevenue)
	if err != nil {
		t.Fatal(err)
	}

	r100, err := f.ledger.CreateExchangeRate(ctx, eur.ID, "2026-01-01", "2026-06-30", rate(t, "100"))
	if err != nil {
		t.Fatal(err)
	}
	r110, err := f.ledger.CreateExchangeRate(ctx, eur.ID, "2026-07-01", "2026-12-31", rate(t, "110"))
	if err != nil {
		t.Fatal(err)
	}

	// 1. Receivable gain: Invoice 100 @ 100, Receipt 100 @ 110.
	invGain := postTypedFX(t, f.ledger, ctx, ifrs.ClientInvoice, f.receivable.ID, f.revenue.ID, eur.ID, r100.ID, "INV-FX-G", "2026-02-01", "100.00", true)
	rcGain := postTypedFX(t, f.ledger, ctx, ifrs.ClientReceipt, f.receivable.ID, eurBank.ID, eur.ID, r110.ID, "RC-FX-G", "2026-08-01", "100.00", false)
	a1, err := f.ledger.Assign(ctx, ifrs.AssignmentRequest{
		TransactionID:  rcGain,
		ClearedID:      invGain,
		Date:           "2026-08-02",
		Amount:         amount(t, "100.00"),
		ForexAccountID: forexGainRec.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if a1.ForexAccountID == nil || *a1.ForexAccountID != forexGainRec.ID {
		t.Fatalf("ForexAccountID = %v, want %d", a1.ForexAccountID, forexGainRec.ID)
	}
	if bal, err := f.ledger.ClosingBalance(ctx, forexGainRec.ID, "2026-12-31"); err != nil || bal != amount(t, "-1000.00") {
		t.Fatalf("forexGainRec ClosingBalance = %s, %v; want -1000.0000", bal, err)
	}
	// Verify the forex journal date and entries directly.
	type fxEntry struct {
		AccountID int64       `db:"account_id"`
		Debit     ifrs.Amount `db:"debit"`
		Credit    ifrs.Amount `db:"credit"`
		Date      string      `db:"date"`
	}
	var fxEntries []fxEntry
	if err := db.Table("ifrs_entries as e").
		Join("ifrs_journals as j", "e.journal_id", "=", "j.id").
		WhereEq("j.entity_id", f.entity.ID).
		WhereEq("j.date", "2026-08-02").
		Select("e.account_id", "e.debit", "e.credit", "j.date").
		OrderBy("e.id").
		GetInto(ctx, &fxEntries); err != nil {
		t.Fatal(err)
	}
	if len(fxEntries) != 2 || fxEntries[0].Date != "2026-08-02" ||
		fxEntries[0].AccountID != f.receivable.ID || fxEntries[0].Debit != amount(t, "1000.00") || fxEntries[0].Credit != 0 ||
		fxEntries[1].AccountID != forexGainRec.ID || fxEntries[1].Credit != amount(t, "1000.00") || fxEntries[1].Debit != 0 {
		t.Fatalf("unexpected forex journal entries: %+v", fxEntries)
	}

	// 2. Payable gain: Bill 100 @ 110, Payment 50 @ 100.
	billGain := postTypedFX(t, f.ledger, ctx, ifrs.SupplierBill, f.payable.ID, expense.ID, eur.ID, r110.ID, "BL-FX-G", "2026-08-01", "100.00", false)
	payGain := postTypedFX(t, f.ledger, ctx, ifrs.SupplierPayment, f.payable.ID, eurBank.ID, eur.ID, r100.ID, "PY-FX-G", "2026-02-01", "50.00", true)
	if _, err := f.ledger.Assign(ctx, ifrs.AssignmentRequest{
		TransactionID:  payGain,
		ClearedID:      billGain,
		Date:           "2026-08-03",
		Amount:         amount(t, "50.00"),
		ForexAccountID: forexGainPay.ID,
	}); err != nil {
		t.Fatal(err)
	}
	if bal, err := f.ledger.ClosingBalance(ctx, forexGainPay.ID, "2026-12-31"); err != nil || bal != amount(t, "-500.00") {
		t.Fatalf("forexGainPay ClosingBalance = %s, %v; want -500.0000", bal, err)
	}

	// 3. Receivable loss: Invoice 100 @ 110, Receipt 50 @ 100.
	invLoss := postTypedFX(t, f.ledger, ctx, ifrs.ClientInvoice, f.receivable2.ID, f.revenue.ID, eur.ID, r110.ID, "INV-FX-L", "2026-08-01", "100.00", true)
	rcLoss := postTypedFX(t, f.ledger, ctx, ifrs.ClientReceipt, f.receivable2.ID, eurBank.ID, eur.ID, r100.ID, "RC-FX-L", "2026-02-01", "50.00", false)
	if _, err := f.ledger.Assign(ctx, ifrs.AssignmentRequest{
		TransactionID:  rcLoss,
		ClearedID:      invLoss,
		Date:           "2026-08-04",
		Amount:         amount(t, "50.00"),
		ForexAccountID: forexLossRec.ID,
	}); err != nil {
		t.Fatal(err)
	}
	if bal, err := f.ledger.ClosingBalance(ctx, forexLossRec.ID, "2026-12-31"); err != nil || bal != amount(t, "500.00") {
		t.Fatalf("forexLossRec ClosingBalance = %s, %v; want 500.0000", bal, err)
	}

	// 4. Payable loss: Bill 100 @ 100, Payment 100 @ 110.
	billLoss := postTypedFX(t, f.ledger, ctx, ifrs.SupplierBill, f.payable.ID, expense.ID, eur.ID, r100.ID, "BL-FX-L", "2026-02-01", "100.00", false)
	payLoss := postTypedFX(t, f.ledger, ctx, ifrs.SupplierPayment, f.payable.ID, eurBank.ID, eur.ID, r110.ID, "PY-FX-L", "2026-08-01", "100.00", true)
	if _, err := f.ledger.Assign(ctx, ifrs.AssignmentRequest{
		TransactionID:  payLoss,
		ClearedID:      billLoss,
		Date:           "2026-08-05",
		Amount:         amount(t, "100.00"),
		ForexAccountID: forexLossPay.ID,
	}); err != nil {
		t.Fatal(err)
	}
	if bal, err := f.ledger.ClosingBalance(ctx, forexLossPay.ID, "2026-12-31"); err != nil || bal != amount(t, "1000.00") {
		t.Fatalf("forexLossPay ClosingBalance = %s, %v; want 1000.0000", bal, err)
	}

	// Receivable 1 (invGain + rcGain) must net to 0 in reporting currency after the forex adjustment.
	if bal, err := f.ledger.ClosingBalance(ctx, f.receivable.ID, "2026-12-31"); err != nil || bal != 0 {
		t.Fatalf("receivable ClosingBalance = %s, %v; want 0.0000", bal, err)
	}
	// Trial balance must still balance.
	tb, err := f.ledger.TrialBalance(ctx, "2026-12-31")
	if err != nil {
		t.Fatal(err)
	}
	if tb.TotalDebit != tb.TotalCredit || tb.TotalDebit == 0 {
		t.Fatalf("trial balance out of balance: debit=%s credit=%s", tb.TotalDebit, tb.TotalCredit)
	}
}

func TestAssignmentForeignCurrencyPartialAndSameRate(t *testing.T) {
	ctx := database(t, false)
	f := setupAssignments(t, ctx)

	eur, err := f.ledger.CreateCurrency(ctx, "EUR", "Euro")
	if err != nil {
		t.Fatal(err)
	}
	eurBank, err := f.ledger.CreateAccount(ctx, "1010", "EUR Bank", ifrs.Bank)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.ledger.SetAccountCurrency(ctx, eurBank.ID, eur.ID); err != nil {
		t.Fatal(err)
	}
	forex, err := f.ledger.CreateAccount(ctx, "7100", "Forex", ifrs.NonOperatingRevenue)
	if err != nil {
		t.Fatal(err)
	}

	r1, err := f.ledger.CreateExchangeRate(ctx, eur.ID, "2026-01-01", "2026-03-31", rate(t, "1.20"))
	if err != nil {
		t.Fatal(err)
	}
	r2, err := f.ledger.CreateExchangeRate(ctx, eur.ID, "2026-04-01", "2026-06-30", rate(t, "1.25"))
	if err != nil {
		t.Fatal(err)
	}

	inv := postTypedFX(t, f.ledger, ctx, ifrs.ClientInvoice, f.receivable.ID, f.revenue.ID, eur.ID, r1.ID, "INV-PART", "2026-02-01", "100.00", true)
	rcSame := postTypedFX(t, f.ledger, ctx, ifrs.ClientReceipt, f.receivable.ID, eurBank.ID, eur.ID, r1.ID, "RC-SAME", "2026-02-15", "40.00", false)
	rcDiff := postTypedFX(t, f.ledger, ctx, ifrs.ClientReceipt, f.receivable.ID, eurBank.ID, eur.ID, r2.ID, "RC-DIFF", "2026-04-15", "70.00", false)

	// Same-rate partial clearing: no ForexAccountID required, no forex journal posted.
	if _, err := f.ledger.Assign(ctx, ifrs.AssignmentRequest{
		TransactionID: rcSame,
		ClearedID:     inv,
		Date:          "2026-02-16",
		Amount:        amount(t, "40.00"),
		Currency:      "EUR",
	}); err != nil {
		t.Fatal(err)
	}
	if cleared, err := f.ledger.ClearedAmount(ctx, inv); err != nil || cleared != amount(t, "40.00") {
		t.Fatalf("ClearedAmount = %s, %v; want 40.0000 (USD)", cleared, err)
	}
	if out, err := f.ledger.Outstanding(ctx, inv); err != nil || out != amount(t, "60.00") {
		t.Fatalf("Outstanding(inv) = %s, %v; want 60.0000 (USD)", out, err)
	}

	// Second partial clearing at rate 1.25 for 60.00 USD: gain = 60 * (1.25 - 1.20) = 3.00.
	if _, err := f.ledger.Assign(ctx, ifrs.AssignmentRequest{
		TransactionID:  rcDiff,
		ClearedID:      inv,
		Date:           "2026-04-16",
		Amount:         amount(t, "60.00"),
		ForexAccountID: forex.ID,
	}); err != nil {
		t.Fatal(err)
	}
	if cleared, err := f.ledger.ClearedAmount(ctx, inv); err != nil || cleared != amount(t, "100.00") {
		t.Fatalf("ClearedAmount = %s, %v; want 100.0000 (USD)", cleared, err)
	}
	if out, err := f.ledger.Outstanding(ctx, inv); err != nil || out != 0 {
		t.Fatalf("Outstanding(inv) = %s, %v; want 0.0000", out, err)
	}
	if outRC, err := f.ledger.Outstanding(ctx, rcDiff); err != nil || outRC != amount(t, "10.00") {
		t.Fatalf("Outstanding(rcDiff) = %s, %v; want 10.0000 (USD)", outRC, err)
	}
	if bal, err := f.ledger.ClosingBalance(ctx, forex.ID, "2026-12-31"); err != nil || bal != amount(t, "-3.00") {
		t.Fatalf("forex ClosingBalance = %s, %v; want -3.0000", bal, err)
	}
}

func TestAssignmentForeignCurrencyValidationAndIsolation(t *testing.T) {
	ctx := database(t, false)
	f := setupAssignments(t, ctx)

	eur, err := f.ledger.CreateCurrency(ctx, "EUR", "Euro")
	if err != nil {
		t.Fatal(err)
	}
	gbp, err := f.ledger.CreateCurrency(ctx, "GBP", "British Pound")
	if err != nil {
		t.Fatal(err)
	}
	eurBank, err := f.ledger.CreateAccount(ctx, "1010", "EUR Bank", ifrs.Bank)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.ledger.SetAccountCurrency(ctx, eurBank.ID, eur.ID); err != nil {
		t.Fatal(err)
	}
	gbpBank, err := f.ledger.CreateAccount(ctx, "1011", "GBP Bank", ifrs.Bank)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.ledger.SetAccountCurrency(ctx, gbpBank.ID, gbp.ID); err != nil {
		t.Fatal(err)
	}
	forex, err := f.ledger.CreateAccount(ctx, "7100", "Forex", ifrs.NonOperatingRevenue)
	if err != nil {
		t.Fatal(err)
	}

	eurR1, err := f.ledger.CreateExchangeRate(ctx, eur.ID, "2026-01-01", "2026-06-30", rate(t, "1.20"))
	if err != nil {
		t.Fatal(err)
	}
	eurR2, err := f.ledger.CreateExchangeRate(ctx, eur.ID, "2026-07-01", "2026-12-31", rate(t, "1.30"))
	if err != nil {
		t.Fatal(err)
	}
	gbpR1, err := f.ledger.CreateExchangeRate(ctx, gbp.ID, "2026-01-01", "", rate(t, "1.40"))
	if err != nil {
		t.Fatal(err)
	}

	invEUR := postTypedFX(t, f.ledger, ctx, ifrs.ClientInvoice, f.receivable.ID, f.revenue.ID, eur.ID, eurR1.ID, "INV-EUR", "2026-02-01", "100.00", true)
	rcEUR := postTypedFX(t, f.ledger, ctx, ifrs.ClientReceipt, f.receivable.ID, eurBank.ID, eur.ID, eurR2.ID, "RC-EUR", "2026-08-01", "100.00", false)
	rcGBP := postTypedFX(t, f.ledger, ctx, ifrs.ClientReceipt, f.receivable.ID, gbpBank.ID, gbp.ID, gbpR1.ID, "RC-GBP", "2026-02-01", "100.00", false)
	rcRep := postTyped(t, f.ledger, ctx, ifrs.ClientReceipt, f.receivable.ID, f.bank.ID, "RC-REP", "100.00", false)

	// Missing forex account when rates differ.
	if _, err := f.ledger.Assign(ctx, ifrs.AssignmentRequest{
		TransactionID: rcEUR,
		ClearedID:     invEUR,
		Date:          "2026-08-02",
		Amount:        amount(t, "50.00"),
	}); !errors.Is(err, ifrs.ErrMissingForexAccount) {
		t.Fatalf("missing forex account err = %v, want %v", err, ifrs.ErrMissingForexAccount)
	}

	// Currency mismatches: GBP vs EUR, reporting vs EUR, and wrong req.Currency.
	if _, err := f.ledger.Assign(ctx, ifrs.AssignmentRequest{
		TransactionID:  rcGBP,
		ClearedID:      invEUR,
		Date:           "2026-08-02",
		Amount:         amount(t, "50.00"),
		ForexAccountID: forex.ID,
	}); !errors.Is(err, ifrs.ErrInvalidClearanceCurrency) {
		t.Fatalf("GBP vs EUR err = %v, want %v", err, ifrs.ErrInvalidClearanceCurrency)
	}
	if _, err := f.ledger.Assign(ctx, ifrs.AssignmentRequest{
		TransactionID:  rcRep,
		ClearedID:      invEUR,
		Date:           "2026-08-02",
		Amount:         amount(t, "50.00"),
		ForexAccountID: forex.ID,
	}); !errors.Is(err, ifrs.ErrInvalidClearanceCurrency) {
		t.Fatalf("reporting vs EUR err = %v, want %v", err, ifrs.ErrInvalidClearanceCurrency)
	}
	if _, err := f.ledger.Assign(ctx, ifrs.AssignmentRequest{
		TransactionID:  rcEUR,
		ClearedID:      invEUR,
		Date:           "2026-08-02",
		Amount:         amount(t, "50.00"),
		Currency:       "GBP",
		ForexAccountID: forex.ID,
	}); !errors.Is(err, ifrs.ErrInvalidClearanceCurrency) {
		t.Fatalf("req.Currency mismatch err = %v, want %v", err, ifrs.ErrInvalidClearanceCurrency)
	}

	// Entity isolation: another entity's forex account is rejected with ErrNotFound.
	otherEntity, err := ifrs.CreateEntity(ctx, "Other Co", "KES")
	if err != nil {
		t.Fatal(err)
	}
	otherLedger := ifrs.ForEntity(otherEntity.ID)
	otherForex, err := otherLedger.CreateAccount(ctx, "7100", "Other Forex", ifrs.NonOperatingRevenue)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ledger.Assign(ctx, ifrs.AssignmentRequest{
		TransactionID:  rcEUR,
		ClearedID:      invEUR,
		Date:           "2026-08-02",
		Amount:         amount(t, "50.00"),
		ForexAccountID: otherForex.ID,
	}); !errors.Is(err, ifrs.ErrNotFound) {
		t.Fatalf("cross-entity forex account err = %v, want %v", err, ifrs.ErrNotFound)
	}
}

func TestRealisedForexRoundedCarryingAmounts(t *testing.T) {
	for _, tc := range []struct {
		name, invoiceRate, receiptRate, invoiceAmount string
		parts                                         []string
	}{
		{"round down", "1.5", "1.4", "0.0001", []string{"0.0001"}},
		{"round up", "1.4", "1.5", "0.0001", []string{"0.0001"}},
		{"three allocations", "1.5", "1.4", "0.0003", []string{"0.0001", "0.0001", "0.0001"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := database(t, false)
			f := setupAssignments(t, ctx)
			eur, err := f.ledger.CreateCurrency(ctx, "EUR", "Euro")
			if err != nil {
				t.Fatal(err)
			}
			bank, err := f.ledger.CreateAccount(ctx, "1010", "Foreign bank", ifrs.Bank)
			if err != nil {
				t.Fatal(err)
			}
			if err := f.ledger.SetAccountCurrency(ctx, bank.ID, eur.ID); err != nil {
				t.Fatal(err)
			}
			fx, err := f.ledger.CreateAccount(ctx, "7100", "Forex", ifrs.NonOperatingRevenue)
			if err != nil {
				t.Fatal(err)
			}
			r1, err := f.ledger.CreateExchangeRate(ctx, eur.ID, "2026-01-01", "2026-06-30", rate(t, tc.invoiceRate))
			if err != nil {
				t.Fatal(err)
			}
			r2, err := f.ledger.CreateExchangeRate(ctx, eur.ID, "2026-07-01", "2026-12-31", rate(t, tc.receiptRate))
			if err != nil {
				t.Fatal(err)
			}
			inv := postTypedFX(t, f.ledger, ctx, ifrs.ClientInvoice, f.receivable.ID, f.revenue.ID, eur.ID, r1.ID, "INV", "2026-02-01", tc.invoiceAmount, true)
			for i, part := range tc.parts {
				rc := postTypedFX(t, f.ledger, ctx, ifrs.ClientReceipt, f.receivable.ID, bank.ID, eur.ID, r2.ID, fmt.Sprintf("RC-%d", i), "2026-08-01", part, false)
				if _, err := f.ledger.Assign(ctx, ifrs.AssignmentRequest{TransactionID: rc, ClearedID: inv, Date: "2026-08-02", Amount: amount(t, part), ForexAccountID: fx.ID}); err != nil {
					t.Fatal(err)
				}
			}
			if bal, err := f.ledger.ClosingBalance(ctx, f.receivable.ID, "2026-12-31"); err != nil || bal != 0 {
				t.Fatalf("receivable = %s, %v", bal, err)
			}
		})
	}
}

func TestRealisedForexIncludedInClosingTranslation(t *testing.T) {
	for _, tc := range []struct{ name, receipt, want string }{{"full", "100", "0"}, {"partial", "40", "60"}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := database(t, false)
			f := setupAssignments(t, ctx)
			eur, err := f.ledger.CreateCurrency(ctx, "EUR", "Euro")
			if err != nil {
				t.Fatal(err)
			}
			if err := f.ledger.SetAccountCurrency(ctx, f.receivable.ID, eur.ID); err != nil {
				t.Fatal(err)
			}
			bank, err := f.ledger.CreateAccount(ctx, "1010", "Foreign bank", ifrs.Bank)
			if err != nil {
				t.Fatal(err)
			}
			if err := f.ledger.SetAccountCurrency(ctx, bank.ID, eur.ID); err != nil {
				t.Fatal(err)
			}
			fx, err := f.ledger.CreateAccount(ctx, "7100", "Realised", ifrs.NonOperatingRevenue)
			if err != nil {
				t.Fatal(err)
			}
			translation, err := f.ledger.CreateAccount(ctx, "3900", "Translation", ifrs.Equity)
			if err != nil {
				t.Fatal(err)
			}
			r1, err := f.ledger.CreateExchangeRate(ctx, eur.ID, "2026-01-01", "2026-06-30", rate(t, "1"))
			if err != nil {
				t.Fatal(err)
			}
			r2, err := f.ledger.CreateExchangeRate(ctx, eur.ID, "2026-07-01", "2026-12-31", rate(t, "1.1"))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.ledger.CreateClosingRate(ctx, f.period.ID, r1.ID); err != nil {
				t.Fatal(err)
			}
			inv := postTypedFX(t, f.ledger, ctx, ifrs.ClientInvoice, f.receivable.ID, f.revenue.ID, eur.ID, r1.ID, "INV", "2026-02-01", "100", true)
			rc := postTypedFX(t, f.ledger, ctx, ifrs.ClientReceipt, f.receivable.ID, bank.ID, eur.ID, r2.ID, "RC", "2026-08-01", tc.receipt, false)
			if _, err := f.ledger.Assign(ctx, ifrs.AssignmentRequest{TransactionID: rc, ClearedID: inv, Date: "2026-08-02", Amount: amount(t, tc.receipt), ForexAccountID: fx.ID}); err != nil {
				t.Fatal(err)
			}
			if err := f.ledger.AdjustPeriod(ctx, f.period.ID); err != nil {
				t.Fatal(err)
			}
			txs, err := f.ledger.TranslateBalances(ctx, f.period.ID, translation.ID, f.receivable.ID)
			if err != nil {
				t.Fatal(err)
			}
			if len(txs) != 0 {
				t.Fatalf("unexpected closing adjustment: %+v", txs)
			}
			if bal, err := f.ledger.ClosingBalance(ctx, f.receivable.ID, "2026-12-31"); err != nil || bal != amount(t, tc.want) {
				t.Fatalf("receivable = %s, %v; want %s", bal, err, tc.want)
			}
		})
	}
}
