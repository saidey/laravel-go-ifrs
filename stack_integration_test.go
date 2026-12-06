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

func TestCrossFeatureOpeningBalanceInAdjustingAndClosedPeriod(t *testing.T) {
	ctx := database(t, false)
	entity, err := ifrs.CreateEntity(ctx, "PeriodBalance Co", "USD")
	if err != nil {
		t.Fatal(err)
	}
	ledger := ifrs.ForEntity(entity.ID)
	period, err := ledger.OpenFiscalYear(ctx, 2026)
	if err != nil {
		t.Fatal(err)
	}
	bank, err := ledger.CreateAccount(ctx, "1000", "Bank", ifrs.Bank)
	if err != nil {
		t.Fatal(err)
	}
	equity, err := ledger.CreateAccount(ctx, "3000", "Equity", ifrs.Equity)
	if err != nil {
		t.Fatal(err)
	}
	rec, err := ledger.CreateAccount(ctx, "1100", "Receivable", ifrs.Receivable)
	if err != nil {
		t.Fatal(err)
	}
	rev, err := ledger.CreateAccount(ctx, "4000", "Revenue", ifrs.OperatingRevenue)
	if err != nil {
		t.Fatal(err)
	}

	// Transition to ADJUSTING: non-JN posting is refused, but opening balances follow PHP's Balance::save rules and succeed.
	if _, err := ledger.TransitionPeriod(ctx, period.ID, ifrs.PeriodAdjusting); err != nil {
		t.Fatal(err)
	}
	if _, err := ledger.Post(ctx, ifrs.Journal{
		Type:          ifrs.ClientInvoice,
		MainAccountID: rec.ID,
		Reference:     "INV-ADJ-REFUSED",
		Date:          "2026-02-01",
		Lines: []ifrs.Line{
			{AccountID: rec.ID, Debit: amount(t, "100")},
			{AccountID: rev.ID, Credit: amount(t, "100")},
		},
	}); !errors.Is(err, ifrs.ErrPeriodAdjusting) {
		t.Fatalf("invoice in ADJUSTING = %v, want ErrPeriodAdjusting", err)
	}
	if _, err := ledger.CreateBalance(ctx, ifrs.Balance{
		AccountID:   bank.ID,
		PeriodID:    period.ID,
		Date:        "2026-01-01",
		Reference:   "OB-ADJ",
		BalanceType: ifrs.BalanceDebit,
		Amount:      amount(t, "250"),
	}); err != nil {
		t.Fatalf("CreateBalance in ADJUSTING: %v", err)
	}

	// Transition to CLOSED: all postings are refused, while opening balances still follow PHP's Balance::save rules.
	if _, err := ledger.TransitionPeriod(ctx, period.ID, ifrs.PeriodClosed); err != nil {
		t.Fatal(err)
	}
	if _, err := ledger.Post(ctx, ifrs.Journal{
		Reference: "JN-CLOSED-REFUSED",
		Date:      "2026-02-01",
		Lines: []ifrs.Line{
			{AccountID: bank.ID, Debit: amount(t, "10")},
			{AccountID: equity.ID, Credit: amount(t, "10")},
		},
	}); !errors.Is(err, ifrs.ErrPeriodClosed) {
		t.Fatalf("journal in CLOSED = %v, want ErrPeriodClosed", err)
	}
	if _, err := ledger.CreateBalance(ctx, ifrs.Balance{
		AccountID:   equity.ID,
		PeriodID:    period.ID,
		Date:        "2026-01-01",
		Reference:   "OB-CLOSED",
		BalanceType: ifrs.BalanceCredit,
		Amount:      amount(t, "250"),
	}); err != nil {
		t.Fatalf("CreateBalance in CLOSED: %v", err)
	}

	tb, err := ledger.TrialBalance(ctx, "2026-12-31")
	if err != nil {
		t.Fatal(err)
	}
	if tb.TotalDebit != amount(t, "250") || tb.TotalCredit != amount(t, "250") {
		t.Fatalf("TB = %s/%s, want 250/250", tb.TotalDebit, tb.TotalCredit)
	}
	bs, err := ledger.BalanceSheet(ctx, "2026-12-31")
	if err != nil {
		t.Fatal(err)
	}
	if !bs.Results.Balanced || bs.Results.NetAssets != amount(t, "250") || bs.Results.TotalEquity != amount(t, "250") {
		t.Fatalf("BS = %+v", bs.Results)
	}
}

func TestCrossFeatureAssignmentAgainstSoftDeletedTransactionRefused(t *testing.T) {
	ctx := database(t, false)
	b := setup(t, ctx)

	rec, err := b.ledger.CreateAccount(ctx, "1100", "Receivable", ifrs.Receivable)
	if err != nil {
		t.Fatal(err)
	}
	inv := postTyped(t, b.ledger, ctx, ifrs.ClientInvoice, rec.ID, b.revenue.ID, "INV-DEL", "100.00", true)
	rc := postTyped(t, b.ledger, ctx, ifrs.ClientReceipt, rec.ID, b.bank.ID, "RC-DEL", "100.00", false)

	if _, err := db.Exec(ctx, "UPDATE ifrs_journals SET deleted_at = CURRENT_TIMESTAMP WHERE id = ?", inv); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ledger.Assign(ctx, ifrs.AssignmentRequest{
		TransactionID: rc,
		ClearedID:     inv,
		Date:          "2026-12-06",
		Amount:        amount(t, "50.00"),
	}); !errors.Is(err, ifrs.ErrNotFound) {
		t.Fatalf("assign against soft-deleted cleared txn = %v, want ErrNotFound", err)
	}

	if _, err := db.Exec(ctx, "UPDATE ifrs_journals SET deleted_at = NULL WHERE id = ?", inv); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, "UPDATE ifrs_journals SET deleted_at = CURRENT_TIMESTAMP WHERE id = ?", rc); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ledger.Assign(ctx, ifrs.AssignmentRequest{
		TransactionID: rc,
		ClearedID:     inv,
		Date:          "2026-12-06",
		Amount:        amount(t, "50.00"),
	}); !errors.Is(err, ifrs.ErrNotFound) {
		t.Fatalf("assign with soft-deleted clearing txn = %v, want ErrNotFound", err)
	}
}

func TestCrossFeatureTrialBalanceAndBalanceSheetWithAllFeatures(t *testing.T) {
	ctx := database(t, false)
	entity, err := ifrs.CreateEntity(ctx, "Full Stack Co", "USD")
	if err != nil {
		t.Fatal(err)
	}
	ledger := ifrs.ForEntity(entity.ID)
	if err := ledger.SetYearStart(ctx, 4); err != nil {
		t.Fatal(err)
	}
	period, err := ledger.OpenFiscalYear(ctx, 2026)
	if err != nil {
		t.Fatal(err)
	}

	bankUSD, err := ledger.CreateAccount(ctx, "1000", "USD Bank", ifrs.Bank)
	if err != nil {
		t.Fatal(err)
	}
	bankEUR, err := ledger.CreateAccount(ctx, "1010", "EUR Bank", ifrs.Bank)
	if err != nil {
		t.Fatal(err)
	}
	rec, err := ledger.CreateAccount(ctx, "1100", "Receivable", ifrs.Receivable)
	if err != nil {
		t.Fatal(err)
	}
	vatControl, err := ledger.CreateAccount(ctx, "2100", "VAT Control", ifrs.Control)
	if err != nil {
		t.Fatal(err)
	}
	equity, err := ledger.CreateAccount(ctx, "3000", "Share Capital", ifrs.Equity)
	if err != nil {
		t.Fatal(err)
	}
	revenue, err := ledger.CreateAccount(ctx, "4000", "Sales", ifrs.OperatingRevenue)
	if err != nil {
		t.Fatal(err)
	}
	expense, err := ledger.CreateAccount(ctx, "5000", "Hosting", ifrs.OperatingExpense)
	if err != nil {
		t.Fatal(err)
	}

	// Opening balances in reporting currency (1000.00 USD bank = 1000.00 equity).
	if _, err := ledger.CreateBalance(ctx, ifrs.Balance{
		AccountID: bankUSD.ID, PeriodID: period.ID, Date: "2026-04-01", Reference: "OB-BANK",
		BalanceType: ifrs.BalanceDebit, Amount: amount(t, "1000"),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := ledger.CreateBalance(ctx, ifrs.Balance{
		AccountID: equity.ID, PeriodID: period.ID, Date: "2026-04-01", Reference: "OB-EQ",
		BalanceType: ifrs.BalanceCredit, Amount: amount(t, "1000"),
	}); err != nil {
		t.Fatal(err)
	}

	// FX currency + rate + single-currency EUR bank.
	eur, err := ledger.CreateCurrency(ctx, "EUR", "Euro")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ledger.CreateExchangeRate(ctx, eur.ID, "2026-04-01", "", parseRate(t, "1.20000000")); err != nil {
		t.Fatal(err)
	}
	if err := ledger.SetAccountCurrency(ctx, bankEUR.ID, eur.ID); err != nil {
		t.Fatal(err)
	}

	// VAT rate 16%.
	vat16, err := ledger.CreateVAT(ctx, "S16", "Standard 16%", amount(t, "16"), vatControl.ID)
	if err != nil {
		t.Fatal(err)
	}

	// 1) USD ClientInvoice with 16% exclusive VAT: 116 Receivable, 100 Revenue, 16 VAT Control.
	invID, err := ledger.Post(ctx, ifrs.Journal{
		Type:          ifrs.ClientInvoice,
		MainAccountID: rec.ID,
		Reference:     "INV-ALL-1",
		Date:          "2026-05-10",
		Lines: []ifrs.Line{
			{AccountID: rec.ID, Debit: amount(t, "116")},
			{AccountID: revenue.ID, Credit: amount(t, "100"), VATIDs: []int64{vat16.ID}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// 2) USD ClientReceipt settling 66 of the invoice via Assign.
	rcID, err := ledger.Post(ctx, ifrs.Journal{
		Type:          ifrs.ClientReceipt,
		MainAccountID: rec.ID,
		Reference:     "RC-ALL-1",
		Date:          "2026-05-20",
		Lines: []ifrs.Line{
			{AccountID: bankUSD.ID, Debit: amount(t, "66")},
			{AccountID: rec.ID, Credit: amount(t, "66")},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ledger.Assign(ctx, ifrs.AssignmentRequest{
		TransactionID: rcID,
		ClearedID:     invID,
		Date:          "2026-05-20",
		Amount:        amount(t, "66"),
	}); err != nil {
		t.Fatal(err)
	}

	// 3) EUR FX journal with 16% exclusive VAT: 116 EUR Bank (= 139.20 USD), 100 EUR Revenue (= 120 USD), 16 EUR VAT (= 19.20 USD).
	if _, err := ledger.Post(ctx, ifrs.Journal{
		CurrencyID: eur.ID,
		Reference:  "FX-ALL-1",
		Date:       "2026-06-15",
		Lines: []ifrs.Line{
			{AccountID: bankEUR.ID, Debit: amount(t, "116")},
			{AccountID: revenue.ID, Credit: amount(t, "100"), VATIDs: []int64{vat16.ID}},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// 4) Transition period to ADJUSTING and post an adjusting JournalEntry for 20 USD expense.
	if _, err := ledger.TransitionPeriod(ctx, period.ID, ifrs.PeriodAdjusting); err != nil {
		t.Fatal(err)
	}
	if _, err := ledger.Post(ctx, ifrs.Journal{
		Type:          ifrs.JournalEntry,
		MainAccountID: bankUSD.ID,
		Reference:     "ADJ-ALL-1",
		Date:          "2027-03-31",
		Lines: []ifrs.Line{
			{AccountID: expense.ID, Debit: amount(t, "20")},
			{AccountID: bankUSD.ID, Credit: amount(t, "20")},
		},
	}); err != nil {
		t.Fatal(err)
	}

	tb, err := ledger.TrialBalance(ctx, "2027-03-31")
	if err != nil {
		t.Fatal(err)
	}
	if tb.TotalDebit == 0 || tb.TotalDebit != tb.TotalCredit {
		t.Fatalf("TB unbalanced: debit=%s credit=%s", tb.TotalDebit, tb.TotalCredit)
	}

	bs, err := ledger.BalanceSheet(ctx, "2027-03-31")
	if err != nil {
		t.Fatal(err)
	}
	if !bs.Results.Balanced {
		t.Fatalf("BS not balanced: %+v", bs.Results)
	}
	// Assets = 1000 + 66 - 20 (bankUSD) + 139.20 (bankEUR) + 50 (rec) = 1235.20
	// Liabilities = -35.20 (VAT control: -16 - 19.20)
	// NetAssets = 1200.00; Equity = 1000.00; NetProfit = 200.00 (220 revenue - 20 expense); TotalEquity = 1200.00
	if bs.Results.NetAssets != amount(t, "1200") || bs.Results.TotalEquity != amount(t, "1200") || bs.Results.NetProfit != amount(t, "-200") {
		t.Fatalf("BS Results = %+v, want NetAssets=1200 TotalEquity=1200 NetProfit=-200", bs.Results)
	}
}
