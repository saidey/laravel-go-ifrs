package ifrs_test

import (
	"errors"
	"sync"
	"testing"

	ifrs "github.com/saidey/laravel-go-ifrs"
	"go.laravel.com/db"
)

// Expected translation entries are derived from upstream Eloquent IFRS
// ReportingPeriod::prepareBalancesTranslation / ReportingPeriodTest::testBalancesTranslation
// (difference = foreignBalance - localBalance, posted to the Equity forex account).
func TestClosingTranslationParity(t *testing.T) {
	ctx := database(t, false)
	entity, err := ifrs.CreateEntity(ctx, "Closing Co", "USD")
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
	rate110, err := l.CreateExchangeRate(ctx, eur.ID, "2026-01-01", "2026-12-30", parseRate(t, "1.10"))
	if err != nil {
		t.Fatal(err)
	}
	rate090, err := l.CreateExchangeRate(ctx, eur.ID, "2026-12-31", "2026-12-31", parseRate(t, "0.90"))
	if err != nil {
		t.Fatal(err)
	}
	// Closing rate for 2026: 1.00 USD/EUR.
	rate100, err := l.CreateExchangeRate(ctx, eur.ID, "2027-01-01", "", parseRate(t, "1.00"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.CreateClosingRate(ctx, period.ID, rate100.ID); err != nil {
		t.Fatal(err)
	}

	ar1, err := l.CreateAccount(ctx, "1100", "EUR Receivable 1", ifrs.Receivable)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.SetAccountCurrency(ctx, ar1.ID, eur.ID); err != nil {
		t.Fatal(err)
	}
	bankEUR, err := l.CreateAccount(ctx, "1000", "EUR Bank", ifrs.Bank)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.SetAccountCurrency(ctx, bankEUR.ID, eur.ID); err != nil {
		t.Fatal(err)
	}
	ap1, err := l.CreateAccount(ctx, "2000", "EUR Payable 1", ifrs.Payable)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.SetAccountCurrency(ctx, ap1.ID, eur.ID); err != nil {
		t.Fatal(err)
	}
	equipEUR, err := l.CreateAccount(ctx, "1500", "EUR Equipment", ifrs.NonCurrentAsset)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.SetAccountCurrency(ctx, equipEUR.ID, eur.ID); err != nil {
		t.Fatal(err)
	}
	forex, err := l.CreateAccount(ctx, "3900", "Forex Translation", ifrs.Equity)
	if err != nil {
		t.Fatal(err)
	}

	// 1) ClientReceipt on ar1 at rate 1.10: ar1 credited 100 EUR (-110.0000 USD),
	//    bankEUR debited 100 EUR (+110.0000 USD).
	//    At closing rate 1.00:
	//      ar1: foreignBalance = -100.0000, localBalance = -110.0000 => diff = +10.0000 (debit ar1 10, credit forex 10)
	//      bankEUR: foreignBalance = +100.0000, localBalance = +110.0000 => diff = -10.0000 (credit bankEUR 10, debit forex 10)
	if _, err := l.Post(ctx, ifrs.Journal{
		Type:           ifrs.ClientReceipt,
		MainAccountID:  ar1.ID,
		CurrencyID:     eur.ID,
		ExchangeRateID: rate110.ID,
		Reference:      "RC-EUR-1",
		Date:           "2026-06-15",
		Narration:      "EUR receipt",
		Lines: []ifrs.Line{
			{AccountID: bankEUR.ID, Debit: amount(t, "100")},
			{AccountID: ar1.ID, Credit: amount(t, "100")},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// 2) SupplierBill on ap1 at rate 0.90: ap1 credited 100 EUR (-90.0000 USD),
	//    equipEUR debited 100 EUR (+90.0000 USD).
	//    At closing rate 1.00:
	//      ap1: foreignBalance = -100.0000, localBalance = -90.0000 => diff = -10.0000 (credit ap1 10, debit forex 10)
	//      equipEUR: foreignBalance = +100.0000, localBalance = +90.0000 => diff = +10.0000 (debit equipEUR 10, credit forex 10)
	if _, err := l.Post(ctx, ifrs.Journal{
		Type:           ifrs.SupplierBill,
		MainAccountID:  ap1.ID,
		CurrencyID:     eur.ID,
		ExchangeRateID: rate090.ID,
		Reference:      "BL-EUR-1",
		Date:           "2026-12-31",
		Narration:      "EUR bill",
		Lines: []ifrs.Line{
			{AccountID: equipEUR.ID, Debit: amount(t, "100")},
			{AccountID: ap1.ID, Credit: amount(t, "100")},
		},
	}); err != nil {
		t.Fatal(err)
	}

	if err := l.AdjustPeriod(ctx, period.ID); err != nil {
		t.Fatal(err)
	}

	txs, err := l.TranslateBalances(ctx, period.ID, forex.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(txs) != 4 {
		t.Fatalf("expected 4 closing transactions, got %d", len(txs))
	}

	// Verify each account's reporting-currency closing balance now equals foreignNet * closingRate.
	wantBalances := map[int64]ifrs.Amount{
		bankEUR.ID:  amount(t, "100"),
		ar1.ID:      amount(t, "-100"),
		equipEUR.ID: amount(t, "100"),
		ap1.ID:      amount(t, "-100"),
		forex.ID:    0,
	}
	for acctID, want := range wantBalances {
		got, err := l.ClosingBalance(ctx, acctID, "2026-12-31")
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("account %d closing balance = %s, want %s", acctID, got, want)
		}
	}

	// Verify BalanceSheet still balances after translation entries.
	bs, err := l.BalanceSheet(ctx, "2026-12-31")
	if err != nil {
		t.Fatal(err)
	}
	if !bs.Results.Balanced {
		t.Fatalf("expected balanced sheet after translation, got %+v", bs.Results)
	}

	// Second run must be idempotent and post nothing new.
	again, err := l.TranslateBalances(ctx, period.ID, forex.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(again) != 0 {
		t.Fatalf("expected 0 new closing transactions on second run, got %d", len(again))
	}
	allCT, err := l.ClosingTransactions(ctx, period.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(allCT) != 4 {
		t.Fatalf("expected 4 total closing transactions, got %d", len(allCT))
	}
}

func TestClosingGuardsAndValidation(t *testing.T) {
	ctx := database(t, false)
	entity, err := ifrs.CreateEntity(ctx, "Guard Co", "USD")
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
	er1, err := l.CreateExchangeRate(ctx, eur.ID, "2026-01-01", "", parseRate(t, "1.10"))
	if err != nil {
		t.Fatal(err)
	}
	er2, err := l.CreateExchangeRate(ctx, eur.ID, "2025-01-01", "2025-12-31", parseRate(t, "1.05"))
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
	sales, err := l.CreateAccount(ctx, "4000", "Sales", ifrs.OperatingRevenue)
	if err != nil {
		t.Fatal(err)
	}
	forex, err := l.CreateAccount(ctx, "3900", "Forex", ifrs.Equity)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := l.Post(ctx, ifrs.Journal{
		CurrencyID: eur.ID,
		Reference:  "EUR-SALE-1",
		Date:       "2026-05-01",
		Narration:  "EUR sale",
		Lines: []ifrs.Line{
			{AccountID: bankEUR.ID, Debit: amount(t, "50")},
			{AccountID: sales.ID, Credit: amount(t, "50")},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Refused outside ADJUSTING (OPEN).
	if _, err := l.TranslateBalances(ctx, period.ID, forex.ID, 0); !errors.Is(err, ifrs.ErrInvalidPeriodStatus) {
		t.Fatalf("expected ErrInvalidPeriodStatus in OPEN, got %v", err)
	}

	// Invalid forex account type refused.
	if _, err := l.TranslateBalances(ctx, period.ID, sales.ID, 0); !errors.Is(err, ifrs.ErrInvalidForexAccount) {
		t.Fatalf("expected ErrInvalidForexAccount, got %v", err)
	}

	// Transition to ADJUSTING; missing closing rate must be refused.
	if err := l.AdjustPeriod(ctx, period.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := l.TranslateBalances(ctx, period.ID, forex.ID, 0); !errors.Is(err, ifrs.ErrMissingClosingRate) {
		t.Fatalf("expected ErrMissingClosingRate, got %v", err)
	}

	// Record closing rate, then verify duplicate closing rate for same currency/period is refused.
	if _, err := l.CreateClosingRate(ctx, period.ID, er1.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := l.CreateClosingRate(ctx, period.ID, er2.ID); !errors.Is(err, ifrs.ErrDuplicateClosingRate) {
		t.Fatalf("expected ErrDuplicateClosingRate, got %v", err)
	}

	// Close period; closing in CLOSED status must also be refused.
	if err := l.ClosePeriod(ctx, period.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := l.TranslateBalances(ctx, period.ID, forex.ID, 0); !errors.Is(err, ifrs.ErrInvalidPeriodStatus) {
		t.Fatalf("expected ErrInvalidPeriodStatus in CLOSED, got %v", err)
	}
}

func TestClosingEntityIsolation(t *testing.T) {
	ctx := database(t, false)
	e1, err := ifrs.CreateEntity(ctx, "Entity One", "USD")
	if err != nil {
		t.Fatal(err)
	}
	e2, err := ifrs.CreateEntity(ctx, "Entity Two", "USD")
	if err != nil {
		t.Fatal(err)
	}
	l1 := ifrs.ForEntity(e1.ID)
	l2 := ifrs.ForEntity(e2.ID)

	p1, err := l1.OpenFiscalYear(ctx, 2026)
	if err != nil {
		t.Fatal(err)
	}
	p2, err := l2.OpenFiscalYear(ctx, 2026)
	if err != nil {
		t.Fatal(err)
	}
	if err := l1.AdjustPeriod(ctx, p1.ID); err != nil {
		t.Fatal(err)
	}
	if err := l2.AdjustPeriod(ctx, p2.ID); err != nil {
		t.Fatal(err)
	}

	eur2, err := l2.CreateCurrency(ctx, "EUR", "Euro")
	if err != nil {
		t.Fatal(err)
	}
	er2, err := l2.CreateExchangeRate(ctx, eur2.ID, "2026-01-01", "", parseRate(t, "1.20"))
	if err != nil {
		t.Fatal(err)
	}
	forex1, err := l1.CreateAccount(ctx, "3900", "Forex 1", ifrs.Equity)
	if err != nil {
		t.Fatal(err)
	}
	forex2, err := l2.CreateAccount(ctx, "3900", "Forex 2", ifrs.Equity)
	if err != nil {
		t.Fatal(err)
	}

	// Cross-entity CreateClosingRate must fail with ErrNotFound.
	if _, err := l1.CreateClosingRate(ctx, p1.ID, er2.ID); !errors.Is(err, ifrs.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for cross-entity exchange rate, got %v", err)
	}
	if _, err := l1.CreateClosingRate(ctx, p2.ID, er2.ID); !errors.Is(err, ifrs.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for cross-entity period, got %v", err)
	}

	// Cross-entity TranslateBalances must fail with ErrNotFound.
	if _, err := l1.TranslateBalances(ctx, p2.ID, forex1.ID, 0); !errors.Is(err, ifrs.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for cross-entity period in TranslateBalances, got %v", err)
	}
	if _, err := l1.TranslateBalances(ctx, p1.ID, forex2.ID, 0); !errors.Is(err, ifrs.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for cross-entity forex account, got %v", err)
	}
	if _, err := l1.ClosingRates(ctx, p2.ID); !errors.Is(err, ifrs.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for cross-entity ClosingRates, got %v", err)
	}
	if _, err := l1.ClosingTransactions(ctx, p2.ID); !errors.Is(err, ifrs.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for cross-entity ClosingTransactions, got %v", err)
	}
}

func TestClosingMigrationRetry(t *testing.T) {
	ctx := database(t, false)
	// Re-running the closing migration function directly must be idempotent.
	found := false
	for _, migration := range ifrs.Migrations() {
		if migration.Name == "2026_12_06_000010_create_closing_rates_and_transactions" {
			found = true
			if err := migration.Run(ctx); err != nil {
				t.Fatalf("re-running %s failed: %v", migration.Name, err)
			}
		}
	}
	if !found {
		t.Fatal("closing migration not found")
	}
	if err := db.Table("ifrs_closing_rates").WhereEq("id", 0).FirstInto(ctx, &struct{}{}); err == nil {
		t.Fatal("expected no rows")
	}
}

func TestClosingSingleAccountTranslation(t *testing.T) {
	ctx := database(t, false)
	entity, err := ifrs.CreateEntity(ctx, "Single Acct Co", "USD")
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
	histRate, err := l.CreateExchangeRate(ctx, eur.ID, "2026-01-01", "2026-12-30", parseRate(t, "1.10"))
	if err != nil {
		t.Fatal(err)
	}
	closeRate, err := l.CreateExchangeRate(ctx, eur.ID, "2026-12-31", "", parseRate(t, "1.00"))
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
	arEUR, err := l.CreateAccount(ctx, "1100", "EUR AR", ifrs.Receivable)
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
	forex, err := l.CreateAccount(ctx, "3900", "Forex", ifrs.Equity)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := l.Post(ctx, ifrs.Journal{
		CurrencyID:     eur.ID,
		ExchangeRateID: histRate.ID,
		Reference:      "EUR-1",
		Date:           "2026-06-01",
		Narration:      "EUR deposit",
		Lines: []ifrs.Line{
			{AccountID: bankEUR.ID, Debit: amount(t, "100")},
			{AccountID: sales.ID, Credit: amount(t, "100")},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Post(ctx, ifrs.Journal{
		CurrencyID:     eur.ID,
		ExchangeRateID: histRate.ID,
		Reference:      "EUR-2",
		Date:           "2026-06-02",
		Narration:      "EUR receivable",
		Lines: []ifrs.Line{
			{AccountID: arEUR.ID, Debit: amount(t, "200")},
			{AccountID: sales.ID, Credit: amount(t, "200")},
		},
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := l.CreateClosingRate(ctx, period.ID, closeRate.ID); err != nil {
		t.Fatal(err)
	}
	if err := l.AdjustPeriod(ctx, period.ID); err != nil {
		t.Fatal(err)
	}

	// Translate only bankEUR.
	single, err := l.TranslateBalances(ctx, period.ID, forex.ID, bankEUR.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(single) != 1 {
		t.Fatalf("expected 1 closing transaction for single account, got %d", len(single))
	}
	gotBank, err := l.ClosingBalance(ctx, bankEUR.ID, "2026-12-31")
	if err != nil {
		t.Fatal(err)
	}
	if gotBank != amount(t, "100") {
		t.Fatalf("bankEUR closing balance = %s, want 100.0000", gotBank)
	}
	// arEUR must remain untranslated (200 * 1.10 = 220).
	gotAR, err := l.ClosingBalance(ctx, arEUR.ID, "2026-12-31")
	if err != nil {
		t.Fatal(err)
	}
	if gotAR != amount(t, "220") {
		t.Fatalf("arEUR closing balance = %s, want 220.0000", gotAR)
	}

	// Translating all accounts should now translate only arEUR.
	rest, err := l.TranslateBalances(ctx, period.ID, forex.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(rest) != 1 {
		t.Fatalf("expected 1 remaining closing transaction, got %d", len(rest))
	}
	gotAR, err = l.ClosingBalance(ctx, arEUR.ID, "2026-12-31")
	if err != nil {
		t.Fatal(err)
	}
	if gotAR != amount(t, "200") {
		t.Fatalf("arEUR closing balance after full run = %s, want 200.0000", gotAR)
	}
}

func TestClosingConcurrentTranslation(t *testing.T) {
	ctx := database(t, false)
	entity, err := ifrs.CreateEntity(ctx, "Concurrent Close Co", "USD")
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
	histRate, err := l.CreateExchangeRate(ctx, eur.ID, "2026-01-01", "2026-12-30", parseRate(t, "1.10"))
	if err != nil {
		t.Fatal(err)
	}
	closeRate, err := l.CreateExchangeRate(ctx, eur.ID, "2026-12-31", "", parseRate(t, "1.00"))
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
	sales, err := l.CreateAccount(ctx, "4000", "Sales", ifrs.OperatingRevenue)
	if err != nil {
		t.Fatal(err)
	}
	forex, err := l.CreateAccount(ctx, "3900", "Forex", ifrs.Equity)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := l.Post(ctx, ifrs.Journal{
		CurrencyID:     eur.ID,
		ExchangeRateID: histRate.ID,
		Reference:      "EUR-CONC-1",
		Date:           "2026-06-01",
		Narration:      "EUR deposit",
		Lines: []ifrs.Line{
			{AccountID: bankEUR.ID, Debit: amount(t, "100")},
			{AccountID: sales.ID, Credit: amount(t, "100")},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.CreateClosingRate(ctx, period.ID, closeRate.ID); err != nil {
		t.Fatal(err)
	}
	if err := l.AdjustPeriod(ctx, period.ID); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	results := make([][]ifrs.ClosingTransaction, 2)
	errs := make([]error, 2)
	for i := range 2 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx], errs[idx] = l.TranslateBalances(ctx, period.ID, forex.ID, 0)
		}(i)
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("goroutine %d TranslateBalances failed: %v", i, err)
		}
	}
	if totalCreated := len(results[0]) + len(results[1]); totalCreated != 1 {
		t.Fatalf("expected exactly 1 closing transaction across both goroutines, got %d (%d + %d)", totalCreated, len(results[0]), len(results[1]))
	}
	allCT, err := l.ClosingTransactions(ctx, period.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(allCT) != 1 {
		t.Fatalf("expected 1 persisted closing transaction, got %d", len(allCT))
	}
	gotBank, err := l.ClosingBalance(ctx, bankEUR.ID, "2026-12-31")
	if err != nil {
		t.Fatal(err)
	}
	if gotBank != amount(t, "100") {
		t.Fatalf("bankEUR closing balance = %s, want 100.0000", gotBank)
	}
}
