package ifrs_test

import (
	"errors"
	"fmt"
	"strings"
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

func TestCrossFeatureAgingScheduleExcludesNonReceivableClosingTranslations(t *testing.T) {
	ctx := database(t, false)
	entity, err := ifrs.CreateEntity(ctx, "Closing Aging Co", "USD")
	if err != nil {
		t.Fatal(err)
	}
	l := ifrs.ForEntity(entity.ID)
	period, err := l.OpenFiscalYear(ctx, 2026)
	if err != nil {
		t.Fatal(err)
	}
	eur, err := l.CreateCurrency(ctx, "EUR", "Euro")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.CreateExchangeRate(ctx, eur.ID, "2026-01-01", "2026-12-30", parseRate(t, "1.10")); err != nil {
		t.Fatal(err)
	}
	closingRate, err := l.CreateExchangeRate(ctx, eur.ID, "2026-12-31", "", parseRate(t, "1.25"))
	if err != nil {
		t.Fatal(err)
	}

	bankEUR, err := l.CreateAccount(ctx, "1000", "EUR Bank", ifrs.Bank)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.SetAccountCurrency(ctx, bankEUR.ID, eur.ID); err != nil {
		t.Fatal(err)
	}
	recUSD, err := l.CreateAccount(ctx, "1100", "USD Receivable", ifrs.Receivable)
	if err != nil {
		t.Fatal(err)
	}
	payUSD, err := l.CreateAccount(ctx, "2000", "USD Payable", ifrs.Payable)
	if err != nil {
		t.Fatal(err)
	}
	sales, err := l.CreateAccount(ctx, "4000", "Sales", ifrs.OperatingRevenue)
	if err != nil {
		t.Fatal(err)
	}
	expense, err := l.CreateAccount(ctx, "5000", "Expense", ifrs.OperatingExpense)
	if err != nil {
		t.Fatal(err)
	}
	forex, err := l.CreateAccount(ctx, "3900", "Forex Reserve", ifrs.Equity)
	if err != nil {
		t.Fatal(err)
	}

	// Post a foreign-currency bank transaction (100 EUR @ 1.10 = 110 USD).
	if _, err := l.Post(ctx, ifrs.Journal{
		CurrencyID: eur.ID,
		Reference:  "BNK-EUR-1",
		Date:       "2026-11-15",
		Narration:  "EUR receipt",
		Lines: []ifrs.Line{
			{AccountID: bankEUR.ID, Debit: amount(t, "100")},
			{AccountID: sales.ID, Credit: amount(t, "100")},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Post reporting-currency receivable invoice and payable bill.
	if _, err := l.Post(ctx, ifrs.Journal{
		Type:          ifrs.ClientInvoice,
		MainAccountID: recUSD.ID,
		Reference:     "INV-USD-1",
		Date:          "2026-11-01",
		Narration:     "USD invoice",
		Lines: []ifrs.Line{
			{AccountID: recUSD.ID, Debit: amount(t, "250")},
			{AccountID: sales.ID, Credit: amount(t, "250")},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Post(ctx, ifrs.Journal{
		Type:          ifrs.SupplierBill,
		MainAccountID: payUSD.ID,
		Reference:     "BILL-USD-1",
		Date:          "2026-12-01",
		Narration:     "USD bill",
		Lines: []ifrs.Line{
			{AccountID: expense.ID, Debit: amount(t, "80")},
			{AccountID: payUSD.ID, Credit: amount(t, "80")},
		},
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := l.TransitionPeriod(ctx, period.ID, ifrs.PeriodAdjusting); err != nil {
		t.Fatal(err)
	}
	if _, err := l.CreateClosingRate(ctx, period.ID, closingRate.ID); err != nil {
		t.Fatal(err)
	}
	cts, err := l.TranslateBalances(ctx, period.ID, forex.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(cts) != 1 {
		t.Fatalf("len(closingTransactions) = %d, want 1", len(cts))
	}

	// Closing journals on bank/equity accounts must NOT appear in receivable or payable schedules.
	agingRec, err := l.AgingSchedule(ctx, ifrs.Receivable, "2026-12-31", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(agingRec.Accounts) != 1 || agingRec.Accounts[0].Account.ID != recUSD.ID {
		t.Fatalf("AgingSchedule(Receivable) accounts = %+v, want only recUSD (%d)", agingRec.Accounts, recUSD.ID)
	}
	if agingRec.Total != amount(t, "250") {
		t.Fatalf("AgingSchedule(Receivable) Total = %s, want 250.0000", agingRec.Total)
	}

	schedRec, err := l.AccountSchedule(ctx, recUSD.ID, "2026-12-31")
	if err != nil {
		t.Fatal(err)
	}
	if len(schedRec.Transactions) != 1 || strings.HasPrefix(schedRec.Transactions[0].Reference, "FX-CLOSE-") {
		t.Fatalf("AccountSchedule(recUSD) unexpected transactions: %+v", schedRec.Transactions)
	}

	agingPay, err := l.AgingSchedule(ctx, ifrs.Payable, "2026-12-31", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(agingPay.Accounts) != 1 || agingPay.Accounts[0].Account.ID != payUSD.ID {
		t.Fatalf("AgingSchedule(Payable) accounts = %+v, want only payUSD (%d)", agingPay.Accounts, payUSD.ID)
	}
	if agingPay.Total != amount(t, "80") {
		t.Fatalf("AgingSchedule(Payable) Total = %s, want 80.0000", agingPay.Total)
	}

	schedPay, err := l.AccountSchedule(ctx, payUSD.ID, "2026-12-31")
	if err != nil {
		t.Fatal(err)
	}
	if len(schedPay.Transactions) != 1 || strings.HasPrefix(schedPay.Transactions[0].Reference, "FX-CLOSE-") {
		t.Fatalf("AccountSchedule(payUSD) unexpected transactions: %+v", schedPay.Transactions)
	}
}

func TestCrossFeatureForeignCurrencyReceivableAccountScheduleAfterTranslation(t *testing.T) {
	for _, tc := range []struct{ name, closingRate, closingBalance string }{
		{"positive", "1.25", "125"},
		{"negative", "0.95", "95"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := database(t, false)
			entity, err := ifrs.CreateEntity(ctx, "FX Rec Schedule Co", "USD")
			if err != nil {
				t.Fatal(err)
			}
			l := ifrs.ForEntity(entity.ID)
			period, err := l.OpenFiscalYear(ctx, 2026)
			if err != nil {
				t.Fatal(err)
			}
			eur, err := l.CreateCurrency(ctx, "EUR", "Euro")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := l.CreateExchangeRate(ctx, eur.ID, "2026-01-01", "2026-12-30", parseRate(t, "1.10")); err != nil {
				t.Fatal(err)
			}
			closingRate, err := l.CreateExchangeRate(ctx, eur.ID, "2026-12-31", "", parseRate(t, tc.closingRate))
			if err != nil {
				t.Fatal(err)
			}

			arEUR, err := l.CreateAccount(ctx, "1100", "EUR Receivable", ifrs.Receivable)
			if err != nil {
				t.Fatal(err)
			}
			if err := l.SetAccountCurrency(ctx, arEUR.ID, eur.ID); err != nil {
				t.Fatal(err)
			}
			sales, err := l.CreateAccount(ctx, "4000", "Sales", ifrs.OperatingRevenue)
			if err != nil {
				t.Fatal(err)
			}
			forex, err := l.CreateAccount(ctx, "3900", "Forex Reserve", ifrs.Equity)
			if err != nil {
				t.Fatal(err)
			}

			// Post 100 EUR invoice @ 1.10 = 110.0000 USD.
			if _, err := l.Post(ctx, ifrs.Journal{
				Type:          ifrs.ClientInvoice,
				MainAccountID: arEUR.ID,
				CurrencyID:    eur.ID,
				Reference:     "INV-EUR-1",
				Date:          "2026-11-01",
				Narration:     "EUR invoice",
				Lines: []ifrs.Line{
					{AccountID: arEUR.ID, Debit: amount(t, "100")},
					{AccountID: sales.ID, Credit: amount(t, "100")},
				},
			}); err != nil {
				t.Fatal(err)
			}

			// Translate at the year-end rate.
			if _, err := l.TransitionPeriod(ctx, period.ID, ifrs.PeriodAdjusting); err != nil {
				t.Fatal(err)
			}
			if _, err := l.CreateClosingRate(ctx, period.ID, closingRate.ID); err != nil {
				t.Fatal(err)
			}
			cts, err := l.TranslateBalances(ctx, period.ID, forex.ID, arEUR.ID)
			if err != nil {
				t.Fatal(err)
			}
			if len(cts) != 1 {
				t.Fatalf("len(closingTransactions) = %d, want 1", len(cts))
			}

			closingBalance, err := l.ClosingBalance(ctx, arEUR.ID, "2026-12-31")
			if err != nil || closingBalance != amount(t, tc.closingBalance) {
				t.Fatalf("ClosingBalance = %s, %v; want %s", closingBalance, err, tc.closingBalance)
			}
			sched, err := l.AccountSchedule(ctx, arEUR.ID, "2026-12-31")
			if err != nil {
				t.Fatal(err)
			}
			if sched.Currency != "USD" || sched.Balances.OriginalAmount != amount(t, "110") || sched.Balances.UnclearedAmount != amount(t, "110") || len(sched.Transactions) != 1 {
				t.Fatalf("AccountSchedule = %+v, want only invoice for 110", sched)
			}
			if sched.Transactions[0].TransactionType != ifrs.ClientInvoice || sched.Transactions[0].UnclearedAmount != amount(t, "110") {
				t.Fatalf("item = %+v, want ClientInvoice 110", sched.Transactions[0])
			}
			aging, err := l.AgingSchedule(ctx, ifrs.Receivable, "2026-12-31", nil)
			if err != nil {
				t.Fatal(err)
			}
			if aging.Total != amount(t, "110") || aging.Balances["31 - 90 days"] != amount(t, "110") || aging.Balances["current"] != 0 {
				t.Fatalf("AgingSchedule = %+v, want 31-90 days=110 current=0", aging)
			}
		})
	}
}

func TestCrossFeatureForeignCurrencyScheduleClearances(t *testing.T) {
	ctx := database(t, false)
	f := setupAssignments(t, ctx)
	eur, err := f.ledger.CreateCurrency(ctx, "EUR", "Euro")
	if err != nil {
		t.Fatal(err)
	}
	fx, err := f.ledger.CreateExchangeRate(ctx, eur.ID, "2026-01-01", "", rate(t, "1.5"))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.ledger.SetAccountCurrency(ctx, f.bank.ID, eur.ID); err != nil {
		t.Fatal(err)
	}
	invoice := postTypedFX(t, f.ledger, ctx, ifrs.ClientInvoice, f.receivable.ID, f.revenue.ID, eur.ID, fx.ID, "FX-INV", "2026-01-01", "1.0001", true)
	receipt := postTypedFX(t, f.ledger, ctx, ifrs.ClientReceipt, f.receivable.ID, f.bank.ID, eur.ID, fx.ID, "FX-RC", "2026-01-02", "1.0001", false)
	assign := func(value, date string) {
		t.Helper()
		_, err := f.ledger.Assign(ctx, ifrs.AssignmentRequest{TransactionID: receipt, ClearedID: invoice, Date: date, Amount: amount(t, value)})
		if err != nil {
			t.Fatal(err)
		}
	}
	assign("0.0001", "2026-01-03")
	schedule, err := f.ledger.AccountSchedule(ctx, f.receivable.ID, "2026-01-03")
	if err != nil {
		t.Fatal(err)
	}
	if len(schedule.Transactions) != 1 {
		t.Fatalf("transactions = %+v", schedule.Transactions)
	}
	item := schedule.Transactions[0]
	if item.OriginalAmount != amount(t, "1.5002") || item.ClearedAmount != amount(t, "0.0002") || item.UnclearedAmount != amount(t, "1.5000") {
		t.Fatalf("partial schedule item = %+v", item)
	}
	aging, err := f.ledger.AgingSchedule(ctx, ifrs.Receivable, "2026-01-03", nil)
	if err != nil {
		t.Fatal(err)
	}
	if aging.Total != amount(t, "1.5000") || aging.Balances["current"] != amount(t, "1.5000") {
		t.Fatalf("partial aging = %+v", aging)
	}
	assign("1.0000", "2026-01-04")
	schedule, err = f.ledger.AccountSchedule(ctx, f.receivable.ID, "2026-01-04")
	if err != nil {
		t.Fatal(err)
	}
	if len(schedule.Transactions) != 0 || schedule.Balances.UnclearedAmount != 0 {
		t.Fatalf("full schedule = %+v", schedule)
	}
	aging, err = f.ledger.AgingSchedule(ctx, ifrs.Receivable, "2026-01-04", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(aging.Accounts) != 0 || aging.Total != 0 {
		t.Fatalf("full aging = %+v", aging)
	}
}

func TestScheduleCarryingAllocationRounding(t *testing.T) {
	for _, tc := range []struct {
		name, invoice string
		parts         []string
		want          []string
	}{
		{"half", "0.0002", []string{"0.0001", "0.0001"}, []string{"0.0001", "0"}},
		{"three-way", "0.0003", []string{"0.0001", "0.0001", "0.0001"}, []string{"0.0003", "0.0001", "0"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := database(t, false)
			f := setupAssignments(t, ctx)
			eur, err := f.ledger.CreateCurrency(ctx, "EUR", "Euro")
			if err != nil {
				t.Fatal(err)
			}
			fxRate, err := f.ledger.CreateExchangeRate(ctx, eur.ID, "2026-01-01", "", rate(t, "1.4"))
			if err != nil {
				t.Fatal(err)
			}
			if err := f.ledger.SetAccountCurrency(ctx, f.bank.ID, eur.ID); err != nil {
				t.Fatal(err)
			}
			fx, err := f.ledger.CreateAccount(ctx, "7100", "Realised", ifrs.NonOperatingRevenue)
			if err != nil {
				t.Fatal(err)
			}
			invoice := postTypedFX(t, f.ledger, ctx, ifrs.ClientInvoice, f.receivable.ID, f.revenue.ID, eur.ID, fxRate.ID, "INV", "2026-01-01", tc.invoice, true)
			for i, part := range tc.parts {
				date := fmt.Sprintf("2026-01-%02d", i+2)
				receipt := postTypedFX(t, f.ledger, ctx, ifrs.ClientReceipt, f.receivable.ID, f.bank.ID, eur.ID, fxRate.ID, fmt.Sprintf("RC-%d", i), date, part, false)
				if _, err := f.ledger.Assign(ctx, ifrs.AssignmentRequest{TransactionID: receipt, ClearedID: invoice, Date: date, Amount: amount(t, part), ForexAccountID: fx.ID}); err != nil {
					t.Fatal(err)
				}
			}
			for i, want := range tc.want {
				date := fmt.Sprintf("2026-01-%02d", i+2)
				ledger, err := f.ledger.ClosingBalance(ctx, f.receivable.ID, date)
				if err != nil {
					t.Fatal(err)
				}
				schedule, err := f.ledger.AccountSchedule(ctx, f.receivable.ID, date)
				if err != nil {
					t.Fatal(err)
				}
				aging, err := f.ledger.AgingSchedule(ctx, ifrs.Receivable, date, nil)
				if err != nil {
					t.Fatal(err)
				}
				if expected := amount(t, want); ledger != expected || schedule.Balances.UnclearedAmount != ledger || aging.Total != ledger {
					t.Fatalf("%s: ledger=%s schedule=%s aging=%s want=%s", date, ledger, schedule.Balances.UnclearedAmount, aging.Total, expected)
				}
			}
		})
	}
}

func TestScheduleBackdatedClearancesMatchLedger(t *testing.T) {
	ctx := database(t, false)
	f := setupAssignments(t, ctx)
	eur, err := f.ledger.CreateCurrency(ctx, "EUR", "Euro")
	if err != nil {
		t.Fatal(err)
	}
	fxRate, err := f.ledger.CreateExchangeRate(ctx, eur.ID, "2026-01-01", "", rate(t, "1.4"))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.ledger.SetAccountCurrency(ctx, f.bank.ID, eur.ID); err != nil {
		t.Fatal(err)
	}
	fx, err := f.ledger.CreateAccount(ctx, "7100", "Realised", ifrs.NonOperatingRevenue)
	if err != nil {
		t.Fatal(err)
	}
	invoice := postTypedFX(t, f.ledger, ctx, ifrs.ClientInvoice, f.receivable.ID, f.revenue.ID, eur.ID, fxRate.ID, "INV", "2026-01-01", "0.0002", true)
	for i, date := range []string{"2026-01-03", "2026-01-02"} {
		receipt := postTypedFX(t, f.ledger, ctx, ifrs.ClientReceipt, f.receivable.ID, f.bank.ID, eur.ID, fxRate.ID, fmt.Sprintf("RC-%d", i), date, "0.0001", false)
		if _, err := f.ledger.Assign(ctx, ifrs.AssignmentRequest{TransactionID: receipt, ClearedID: invoice, Date: date, Amount: amount(t, "0.0001"), ForexAccountID: fx.ID}); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ date, want string }{{"2026-01-02", "0.0002"}, {"2026-01-03", "0"}} {
		ledger, err := f.ledger.ClosingBalance(ctx, f.receivable.ID, tc.date)
		if err != nil {
			t.Fatal(err)
		}
		schedule, err := f.ledger.AccountSchedule(ctx, f.receivable.ID, tc.date)
		if err != nil {
			t.Fatal(err)
		}
		aging, err := f.ledger.AgingSchedule(ctx, ifrs.Receivable, tc.date, nil)
		if err != nil {
			t.Fatal(err)
		}
		if want := amount(t, tc.want); ledger != want || schedule.Balances.UnclearedAmount != ledger || aging.Total != ledger {
			t.Fatalf("%s: ledger=%s schedule=%s aging=%s want=%s", tc.date, ledger, schedule.Balances.UnclearedAmount, aging.Total, want)
		}
	}
}
