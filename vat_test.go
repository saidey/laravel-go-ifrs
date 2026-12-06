package ifrs_test

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"

	ifrs "github.com/saidey/laravel-go-ifrs"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
)

func TestCalculateLineVATParity(t *testing.T) {
	vat := func(id int64, rate string) ifrs.VAT {
		return ifrs.VAT{ID: id, Rate: amount(t, rate)}
	}

	tests := []struct {
		name      string
		base      string
		vats      []ifrs.VAT
		inclusive bool
		compound  bool
		want      []string
		wantErr   error
	}{
		{
			name: "single exclusive",
			base: "100",
			vats: []ifrs.VAT{vat(1, "16")},
			want: []string{"16.0000"},
		},
		{
			name:      "single inclusive",
			base:      "100",
			vats:      []ifrs.VAT{vat(1, "16")},
			inclusive: true,
			want:      []string{"13.7931"},
		},
		{
			name: "two simple exclusive",
			base: "100",
			vats: []ifrs.VAT{vat(1, "5"), vat(2, "7")},
			want: []string{"5.0000", "7.0000"},
		},
		{
			name:     "two compound exclusive",
			base:     "100",
			vats:     []ifrs.VAT{vat(1, "5"), vat(2, "7")},
			compound: true,
			want:     []string{"5.0000", "7.3500"},
		},
		{
			name: "zero rate exclusive",
			base: "100",
			vats: []ifrs.VAT{vat(1, "0")},
			want: []string{"0.0000"},
		},
		{
			name:      "zero rate inclusive",
			base:      "100",
			vats:      []ifrs.VAT{vat(1, "0")},
			inclusive: true,
			want:      []string{"0.0000"},
		},
		{
			name: "rounding edge exclusive half-up tie",
			base: "0.0001",
			vats: []ifrs.VAT{vat(1, "50")},
			want: []string{"0.0001"},
		},
		{
			name: "rounding edge exclusive 1.0000 at 0.0050%",
			base: "1.0000",
			vats: []ifrs.VAT{vat(1, "0.0050")},
			want: []string{"0.0001"},
		},
		{
			name: "rounding edge exclusive below half",
			base: "0.9999",
			vats: []ifrs.VAT{vat(1, "0.0050")},
			want: []string{"0.0000"},
		},
		{
			name:      "rounding edge inclusive half-up tie",
			base:      "0.0001",
			vats:      []ifrs.VAT{vat(1, "100")},
			inclusive: true,
			want:      []string{"0.0001"},
		},
		{
			name:      "rounding edge inclusive 15%",
			base:      "100",
			vats:      []ifrs.VAT{vat(1, "15")},
			inclusive: true,
			want:      []string{"13.0435"},
		},
		{
			name:     "compound with intermediate rounded tax",
			base:     "100",
			vats:     []ifrs.VAT{vat(1, "16.6666"), vat(2, "10")},
			compound: true,
			want:     []string{"16.6666", "11.6667"},
		},
		{
			name:     "zero rate rejected on compound",
			base:     "100",
			vats:     []ifrs.VAT{vat(1, "0")},
			compound: true,
			wantErr:  ifrs.ErrInvalid,
		},
		{
			name:      "inclusive and compound rejected",
			base:      "100",
			vats:      []ifrs.VAT{vat(1, "16")},
			inclusive: true,
			compound:  true,
			wantErr:   ifrs.ErrInvalid,
		},
		{
			name:      "multiple vats rejected on inclusive",
			base:      "100",
			vats:      []ifrs.VAT{vat(1, "5"), vat(2, "7")},
			inclusive: true,
			wantErr:   ifrs.ErrInvalid,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ifrs.CalculateLineVAT(amount(t, tt.base), tt.vats, tt.inclusive, tt.compound)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("error = %v, want %v", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			want := make([]ifrs.Amount, len(tt.want))
			for i, w := range tt.want {
				want[i] = amount(t, w)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("got %v, want %v", got, want)
			}
		})
	}
}

func TestVATAccountEntityFKAndValidation(t *testing.T) {
	ctx := database(t, false)
	b := setup(t, ctx)
	other := setup(t, ctx)

	otherControl, err := other.ledger.CreateAccount(ctx, "2100", "Other VAT", ifrs.Control)
	if err != nil {
		t.Fatal(err)
	}
	control, err := b.ledger.CreateAccount(ctx, "2100", "VAT Control", ifrs.Control)
	if err != nil {
		t.Fatal(err)
	}

	// Cross-entity VAT account must be refused at the database level.
	if _, err := db.Exec(ctx, "INSERT INTO ifrs_vats (entity_id, account_id, code, name, rate) VALUES (?, ?, ?, ?, ?)",
		b.entity.ID, otherControl.ID, "X", "Cross Entity", int64(amount(t, "16"))); err == nil {
		t.Fatal("cross-entity VAT account insert succeeded")
	}

	if _, err := b.ledger.CreateVAT(ctx, "V", "Missing Account", amount(t, "16"), 0); !errors.Is(err, ifrs.ErrMissingVATAccount) {
		t.Fatalf("missing account error = %v, want %v", err, ifrs.ErrMissingVATAccount)
	}
	if _, err := b.ledger.CreateVAT(ctx, "V", "Wrong Type", amount(t, "16"), b.bank.ID); !errors.Is(err, ifrs.ErrVATAccountType) {
		t.Fatalf("wrong account type error = %v, want %v", err, ifrs.ErrVATAccountType)
	}
	if _, err := b.ledger.CreateVAT(ctx, "V", "Other Entity", amount(t, "16"), otherControl.ID); !errors.Is(err, ifrs.ErrNotFound) {
		t.Fatalf("other entity account error = %v, want %v", err, ifrs.ErrNotFound)
	}

	zeroVAT, err := b.ledger.CreateVAT(ctx, "Z", "Zero Rated", 0, control.ID)
	if err != nil {
		t.Fatal(err)
	}
	if zeroVAT.AccountID != nil {
		t.Fatalf("zero-rated VAT should clear account_id, got %v", *zeroVAT.AccountID)
	}

	stdVAT, err := b.ledger.CreateVAT(ctx, "S", "Standard VAT", amount(t, "16"), control.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stdVAT.AccountID == nil || *stdVAT.AccountID != control.ID {
		t.Fatalf("standard VAT account_id = %v, want %d", stdVAT.AccountID, control.ID)
	}
}

func TestVATPostingLedgerMetadataAndTrialBalance(t *testing.T) {
	ctx := database(t, false)
	b := setup(t, ctx)

	receivable, err := b.ledger.CreateAccount(ctx, "1100", "Receivable", ifrs.Receivable)
	if err != nil {
		t.Fatal(err)
	}
	payable, err := b.ledger.CreateAccount(ctx, "2000", "Payable", ifrs.Payable)
	if err != nil {
		t.Fatal(err)
	}
	expense, err := b.ledger.CreateAccount(ctx, "5000", "Office Expense", ifrs.OperatingExpense)
	if err != nil {
		t.Fatal(err)
	}
	vatControl1, err := b.ledger.CreateAccount(ctx, "2101", "VAT 1", ifrs.Control)
	if err != nil {
		t.Fatal(err)
	}
	vatControl2, err := b.ledger.CreateAccount(ctx, "2102", "VAT 2", ifrs.Control)
	if err != nil {
		t.Fatal(err)
	}

	vat16, err := b.ledger.CreateVAT(ctx, "S", "Standard 16%", amount(t, "16"), vatControl1.ID)
	if err != nil {
		t.Fatal(err)
	}
	vat5, err := b.ledger.CreateVAT(ctx, "A", "Tax 5%", amount(t, "5"), vatControl1.ID)
	if err != nil {
		t.Fatal(err)
	}
	vat7, err := b.ledger.CreateVAT(ctx, "B", "Tax 7%", amount(t, "7"), vatControl2.ID)
	if err != nil {
		t.Fatal(err)
	}
	vat0, err := b.ledger.CreateVAT(ctx, "Z", "Zero", 0, 0)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Exclusive ClientInvoice: 100 + 16% = 116
	j1ID, err := b.ledger.Post(ctx, ifrs.Journal{
		Type:          ifrs.ClientInvoice,
		MainAccountID: receivable.ID,
		Reference:     "INV-EXCL",
		Date:          "2026-12-03",
		Narration:     "Exclusive invoice",
		Lines: []ifrs.Line{
			{AccountID: receivable.ID, Debit: amount(t, "116")},
			{AccountID: b.revenue.ID, Credit: amount(t, "100"), VATIDs: []int64{vat16.ID}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// 2. Inclusive ClientInvoice: 100 incl 16% -> net 86.2069 + VAT 13.7931
	j2ID, err := b.ledger.Post(ctx, ifrs.Journal{
		Type:          ifrs.ClientInvoice,
		MainAccountID: receivable.ID,
		Reference:     "INV-INCL",
		Date:          "2026-12-03",
		Narration:     "Inclusive invoice",
		Lines: []ifrs.Line{
			{AccountID: receivable.ID, Debit: amount(t, "100")},
			{AccountID: b.revenue.ID, Credit: amount(t, "100"), VATIDs: []int64{vat16.ID}, VATInclusive: true},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// 3. Compound SupplierBill: 100 + 5% (5.0000) + 7% compound (7.3500) = 112.35
	_, err = b.ledger.Post(ctx, ifrs.Journal{
		Type:          ifrs.SupplierBill,
		MainAccountID: payable.ID,
		Reference:     "BILL-COMP",
		Date:          "2026-12-03",
		Narration:     "Compound bill",
		Lines: []ifrs.Line{
			{AccountID: expense.ID, Debit: amount(t, "100"), VATIDs: []int64{vat5.ID, vat7.ID}, CompoundVAT: true},
			{AccountID: payable.ID, Credit: amount(t, "112.35")},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// 4. Zero-rated CashSale: 50 + 0% = 50
	_, err = b.ledger.Post(ctx, ifrs.Journal{
		Type:          ifrs.CashSale,
		MainAccountID: b.bank.ID,
		Reference:     "CS-ZERO",
		Date:          "2026-12-03",
		Narration:     "Zero-rated sale",
		Lines: []ifrs.Line{
			{AccountID: b.bank.ID, Debit: amount(t, "50")},
			{AccountID: b.revenue.ID, Credit: amount(t, "50"), VATIDs: []int64{vat0.ID}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Verify VAT ledger metadata on exclusive (folio = MainAccountID) and inclusive (folio = Line.AccountID).
	type entryMeta struct {
		AccountID      int64  `db:"account_id"`
		Debit          int64  `db:"debit"`
		Credit         int64  `db:"credit"`
		VATID          *int64 `db:"vat_id"`
		FolioAccountID *int64 `db:"folio_account_id"`
		LineEntryID    *int64 `db:"line_entry_id"`
	}
	var exclMeta entryMeta
	if err := db.Table("ifrs_entries").WhereEq("journal_id", j1ID).Where("vat_id", "=", vat16.ID).FirstInto(ctx, &exclMeta); err != nil {
		t.Fatal(err)
	}
	if exclMeta.AccountID != vatControl1.ID || exclMeta.Credit != int64(amount(t, "16")) ||
		exclMeta.FolioAccountID == nil || *exclMeta.FolioAccountID != receivable.ID || exclMeta.LineEntryID == nil {
		t.Fatalf("exclusive VAT entry metadata = %+v", exclMeta)
	}

	var inclMeta entryMeta
	if err := db.Table("ifrs_entries").WhereEq("journal_id", j2ID).Where("vat_id", "=", vat16.ID).FirstInto(ctx, &inclMeta); err != nil {
		t.Fatal(err)
	}
	if inclMeta.AccountID != vatControl1.ID || inclMeta.Credit != int64(amount(t, "13.7931")) ||
		inclMeta.FolioAccountID == nil || *inclMeta.FolioAccountID != b.revenue.ID || inclMeta.LineEntryID == nil {
		t.Fatalf("inclusive VAT entry metadata = %+v", inclMeta)
	}

	// Verify ifrs_applied_vats recorded all 5 applications (1 + 1 + 2 + 1).
	var applied []ifrs.AppliedVAT
	if err := db.Table("ifrs_applied_vats").WhereEq("entity_id", b.entity.ID).OrderBy("id").GetInto(ctx, &applied); err != nil {
		t.Fatal(err)
	}
	if len(applied) != 5 {
		t.Fatalf("applied_vats count = %d, want 5", len(applied))
	}

	// Verify TrialBalance balances and matches expected net balances.
	report, err := b.ledger.TrialBalance(ctx, "2026-12-03")
	if err != nil {
		t.Fatal(err)
	}
	expect := map[int64][2]ifrs.Amount{
		b.bank.ID:      {amount(t, "50"), 0},
		receivable.ID:  {amount(t, "216"), 0},
		payable.ID:     {0, amount(t, "112.35")},
		vatControl1.ID: {0, amount(t, "24.7931")}, // 16 + 13.7931 - 5 = 24.7931
		vatControl2.ID: {amount(t, "7.35"), 0},
		b.revenue.ID:   {0, amount(t, "236.2069")}, // 100 + 86.2069 + 50
		expense.ID:     {amount(t, "100"), 0},
	}
	for _, row := range report.Rows {
		if [2]ifrs.Amount{row.Debit, row.Credit} != expect[row.Account.ID] {
			t.Fatalf("account %s (%d): got [%s, %s], want %v", row.Account.Code, row.Account.ID, row.Debit, row.Credit, expect[row.Account.ID])
		}
	}
	if report.TotalDebit != report.TotalCredit || report.TotalDebit != amount(t, "373.35") {
		t.Fatalf("trial balance totals = %s / %s, want 373.35", report.TotalDebit, report.TotalCredit)
	}

	// Disallowed transaction types reject VAT.
	if _, err := b.ledger.Post(ctx, ifrs.Journal{
		Type:          ifrs.ClientReceipt,
		MainAccountID: receivable.ID,
		Reference:     "RC-VAT",
		Date:          "2026-12-03",
		Lines: []ifrs.Line{
			{AccountID: receivable.ID, Credit: amount(t, "116")},
			{AccountID: b.bank.ID, Debit: amount(t, "100"), VATIDs: []int64{vat16.ID}},
		},
	}); !errors.Is(err, ifrs.ErrVATNotAllowed) {
		t.Fatalf("receipt VAT error = %v, want %v", err, ifrs.ErrVATNotAllowed)
	}

	// Unbalanced VAT journal is rejected.
	if _, err := b.ledger.Post(ctx, ifrs.Journal{
		Reference: "UNBAL-VAT",
		Date:      "2026-12-03",
		Lines: []ifrs.Line{
			{AccountID: b.bank.ID, Debit: amount(t, "115")},
			{AccountID: b.revenue.ID, Credit: amount(t, "100"), VATIDs: []int64{vat16.ID}},
		},
	}); !errors.Is(err, ifrs.ErrUnbalanced) {
		t.Fatalf("unbalanced VAT error = %v, want %v", err, ifrs.ErrUnbalanced)
	}
}

func TestVATInclusiveNoNetAmountRejected(t *testing.T) {
	ctx := database(t, false)
	b := setup(t, ctx)

	control, err := b.ledger.CreateAccount(ctx, "2100", "VAT Control", ifrs.Control)
	if err != nil {
		t.Fatal(err)
	}
	vat100, err := b.ledger.CreateVAT(ctx, "H", "Hundred", amount(t, "100"), control.ID)
	if err != nil {
		t.Fatal(err)
	}

	_, err = b.ledger.Post(ctx, ifrs.Journal{
		Reference: "INC-NO-NET",
		Date:      "2026-12-03",
		Lines: []ifrs.Line{
			{AccountID: b.bank.ID, Debit: amount(t, "0.0001")},
			{AccountID: b.revenue.ID, Credit: amount(t, "0.0001"), VATIDs: []int64{vat100.ID}, VATInclusive: true},
		},
	})
	if !errors.Is(err, ifrs.ErrInvalid) {
		t.Fatalf("inclusive VAT with no net amount: got %v, want %v", err, ifrs.ErrInvalid)
	}
}

func TestVATMigrationRetryableAndUpgrades(t *testing.T) {
	conn, err := db.Open(db.Config{URL: "sqlite:" + filepath.ToSlash(filepath.Join(t.TempDir(), "vat-upgrade.sqlite"))}, sqlite.Driver)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx := conn.Context(context.Background())

	migrations := ifrs.Migrations()
	if _, err := (db.Migrator{DB: conn, Migrations: migrations[:5]}).Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	b := setup(t, ctx)

	// Upgrade to VAT migration.
	if _, err := (db.Migrator{DB: conn, Migrations: migrations}).Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	// Re-running the VAT migration callback directly must be idempotent (retryable).
	if err := migrations[5].Run(ctx); err != nil {
		t.Fatalf("retryable migration failed: %v", err)
	}

	control, err := b.ledger.CreateAccount(ctx, "2100", "VAT Control", ifrs.Control)
	if err != nil {
		t.Fatal(err)
	}
	vat, err := b.ledger.CreateVAT(ctx, "S", "Standard", amount(t, "16"), control.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.ledger.Post(ctx, ifrs.Journal{
		Reference: "after-vat-upgrade",
		Date:      "2026-12-03",
		Lines: []ifrs.Line{
			{AccountID: b.bank.ID, Debit: amount(t, "116")},
			{AccountID: b.revenue.ID, Credit: amount(t, "100"), VATIDs: []int64{vat.ID}},
		},
	}); err != nil {
		t.Fatal(err)
	}
}
