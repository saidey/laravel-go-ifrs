package ifrs_test

import (
	"context"
	"errors"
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
	// Retryability: running the migration function again must be a no-op.
	for i := 0; i < 2; i++ {
		if err := migrations[8].Run(ctx); err != nil {
			t.Fatalf("retry %d: %v", i, err)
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
