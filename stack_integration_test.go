package ifrs_test

import (
	"errors"
	"testing"

	"github.com/saidey/laravel-go-ifrs"
	"go.laravel.com/db"
)

func TestCrossFeatureForeignCurrencyVATPostingAndTrialBalance(t *testing.T) {
	ctx := database(t, false)
	b := setup(t, ctx)

	eur, err := b.ledger.CreateCurrency(ctx, "EUR", "Euro")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.ledger.CreateExchangeRate(ctx, eur.ID, "2026-01-01", "2026-06-30", parseRate(t, "1.25000000")); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ledger.CreateExchangeRate(ctx, eur.ID, "2026-07-01", "", parseRate(t, "1.12345678")); err != nil {
		t.Fatal(err)
	}
	if err := b.ledger.SetAccountCurrency(ctx, b.bank.ID, eur.ID); err != nil {
		t.Fatal(err)
	}

	vatControl, err := b.ledger.CreateAccount(ctx, "2100", "VAT Control", ifrs.Control)
	if err != nil {
		t.Fatal(err)
	}
	vat16, err := b.ledger.CreateVAT(ctx, "S", "Standard 16%", amount(t, "16"), vatControl.ID)
	if err != nil {
		t.Fatal(err)
	}

	// Exclusive VAT in foreign currency: VAT is computed on the foreign amount and then converted.
	jExclID, err := b.ledger.Post(ctx, ifrs.Journal{
		CurrencyID: eur.ID,
		Reference:  "FX-VAT-EXCL",
		Date:       "2026-03-15",
		Narration:  "EUR sale with exclusive VAT",
		Lines: []ifrs.Line{
			{AccountID: b.bank.ID, Debit: amount(t, "116")},
			{AccountID: b.revenue.ID, Credit: amount(t, "100"), VATIDs: []int64{vat16.ID}},
		},
	})
	if err != nil {
		t.Fatalf("post exclusive FX VAT: %v", err)
	}

	type entryRow struct {
		AccountID     int64  `db:"account_id"`
		Debit         int64  `db:"debit"`
		Credit        int64  `db:"credit"`
		ForeignDebit  int64  `db:"foreign_debit"`
		ForeignCredit int64  `db:"foreign_credit"`
		VATID         *int64 `db:"vat_id"`
	}
	var exclEntries []entryRow
	if err := db.Table("ifrs_entries").
		WhereEq("entity_id", b.entity.ID).
		WhereEq("journal_id", jExclID).
		OrderBy("id").
		GetInto(ctx, &exclEntries); err != nil {
		t.Fatal(err)
	}
	if len(exclEntries) != 3 {
		t.Fatalf("exclusive FX VAT entries = %d, want 3", len(exclEntries))
	}
	wantExcl := []entryRow{
		{AccountID: b.revenue.ID, Credit: int64(amount(t, "125")), ForeignCredit: int64(amount(t, "100"))},
		{AccountID: b.bank.ID, Debit: int64(amount(t, "145")), ForeignDebit: int64(amount(t, "116"))},
		{AccountID: vatControl.ID, Credit: int64(amount(t, "20")), ForeignCredit: int64(amount(t, "16"))},
	}
	for i, got := range exclEntries {
		want := wantExcl[i]
		if got.AccountID != want.AccountID || got.Debit != want.Debit || got.Credit != want.Credit ||
			got.ForeignDebit != want.ForeignDebit || got.ForeignCredit != want.ForeignCredit {
			t.Fatalf("excl entry[%d] = %+v, want %+v", i, got, want)
		}
		if i == 2 && (got.VATID == nil || *got.VATID != vat16.ID) {
			t.Fatalf("excl VAT entry vat_id = %v, want %d", got.VATID, vat16.ID)
		}
	}

	var applied struct {
		Amount int64 `db:"amount"`
	}
	if err := db.Table("ifrs_applied_vats").
		WhereEq("entity_id", b.entity.ID).
		OrderBy("id").
		FirstInto(ctx, &applied); err != nil {
		t.Fatal(err)
	}
	if applied.Amount != int64(amount(t, "16")) {
		t.Fatalf("applied VAT amount = %d, want %d (foreign currency)", applied.Amount, amount(t, "16"))
	}

	// Inclusive VAT in foreign currency with non-exact rate: net amount and VAT both convert and balance.
	jInclID, err := b.ledger.Post(ctx, ifrs.Journal{
		CurrencyID: eur.ID,
		Reference:  "FX-VAT-INCL",
		Date:       "2026-08-10",
		Narration:  "EUR sale with inclusive VAT",
		Lines: []ifrs.Line{
			{AccountID: b.bank.ID, Debit: amount(t, "116")},
			{AccountID: b.revenue.ID, Credit: amount(t, "116"), VATIDs: []int64{vat16.ID}, VATInclusive: true},
		},
	})
	if err != nil {
		t.Fatalf("post inclusive FX VAT: %v", err)
	}
	var inclEntries []entryRow
	if err := db.Table("ifrs_entries").
		WhereEq("entity_id", b.entity.ID).
		WhereEq("journal_id", jInclID).
		OrderBy("id").
		GetInto(ctx, &inclEntries); err != nil {
		t.Fatal(err)
	}
	if len(inclEntries) != 3 {
		t.Fatalf("inclusive FX VAT entries = %d, want 3", len(inclEntries))
	}
	if inclEntries[0].ForeignCredit != int64(amount(t, "100")) || inclEntries[2].ForeignCredit != int64(amount(t, "16")) {
		t.Fatalf("inclusive foreign split = [%d, %d], want [100.0000, 16.0000]", inclEntries[0].ForeignCredit, inclEntries[2].ForeignCredit)
	}

	// Soft-delete an unused account, then restore it, and verify trial balance across recycling + FX + VAT.
	unused, err := b.ledger.CreateAccount(ctx, "9999", "Unused", ifrs.OperatingExpense)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.ledger.Delete(ctx, ifrs.Recyclable{Type: ifrs.RecyclableAccount, ID: unused.ID}, nil); err != nil {
		t.Fatalf("delete unused account: %v", err)
	}
	if err := b.ledger.Restore(ctx, ifrs.Recyclable{Type: ifrs.RecyclableAccount, ID: unused.ID}); err != nil {
		t.Fatalf("restore unused account: %v", err)
	}

	report, err := b.ledger.TrialBalance(ctx, "2026-12-31")
	if err != nil {
		t.Fatal(err)
	}
	if report.TotalDebit == 0 || report.TotalDebit != report.TotalCredit {
		t.Fatalf("trial balance unbalanced: debit=%s credit=%s", report.TotalDebit, report.TotalCredit)
	}
}

func TestCrossFeatureSoftDeleteAccountWithFXOrVATRefused(t *testing.T) {
	ctx := database(t, false)
	b := setup(t, ctx)

	eur, err := b.ledger.CreateCurrency(ctx, "EUR", "Euro")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.ledger.CreateExchangeRate(ctx, eur.ID, "2026-01-01", "", parseRate(t, "1.20000000")); err != nil {
		t.Fatal(err)
	}
	if err := b.ledger.SetAccountCurrency(ctx, b.bank.ID, eur.ID); err != nil {
		t.Fatal(err)
	}
	vatControl, err := b.ledger.CreateAccount(ctx, "2100", "VAT Control", ifrs.Control)
	if err != nil {
		t.Fatal(err)
	}
	vat16, err := b.ledger.CreateVAT(ctx, "S", "Standard 16%", amount(t, "16"), vatControl.ID)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := b.ledger.Post(ctx, ifrs.Journal{
		CurrencyID: eur.ID,
		Reference:  "FX-VAT-DEL-GUARD",
		Date:       "2026-03-15",
		Lines: []ifrs.Line{
			{AccountID: b.bank.ID, Debit: amount(t, "116")},
			{AccountID: b.revenue.ID, Credit: amount(t, "100"), VATIDs: []int64{vat16.ID}},
		},
	}); err != nil {
		t.Fatal(err)
	}

	if err := b.ledger.Delete(ctx, ifrs.Recyclable{Type: ifrs.RecyclableAccount, ID: b.bank.ID}, nil); !errors.Is(err, ifrs.ErrHangingTransactions) {
		t.Fatalf("delete FX account: got %v, want %v", err, ifrs.ErrHangingTransactions)
	}
	if err := b.ledger.Delete(ctx, ifrs.Recyclable{Type: ifrs.RecyclableAccount, ID: vatControl.ID}, nil); !errors.Is(err, ifrs.ErrHangingTransactions) {
		t.Fatalf("delete VAT control account: got %v, want %v", err, ifrs.ErrHangingTransactions)
	}
}
