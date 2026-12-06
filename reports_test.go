package ifrs_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/saidey/laravel-go-ifrs"
	"go.laravel.com/db"
	"go.laravel.com/db/mysql"
	"go.laravel.com/db/postgres"
	"go.laravel.com/db/sqlite"
)

func TestIncomeStatementAndBalanceSheetParityFixture(t *testing.T) {
	ctx := database(t, false)
	b := setup(t, ctx)

	// Categories across sections (matching PHP Account::sectionBalances grouping).
	catStock, err := b.ledger.CreateCategory(ctx, "Stock", ifrs.Inventory)
	if err != nil {
		t.Fatal(err)
	}
	catFixed, err := b.ledger.CreateCategory(ctx, "Fixed Assets", ifrs.NonCurrentAsset)
	if err != nil {
		t.Fatal(err)
	}
	catContra, err := b.ledger.CreateCategory(ctx, "Accumulated Depreciation", ifrs.ContraAsset)
	if err != nil {
		t.Fatal(err)
	}
	catPayables, err := b.ledger.CreateCategory(ctx, "Trade Payables", ifrs.Payable)
	if err != nil {
		t.Fatal(err)
	}
	catCapital, err := b.ledger.CreateCategory(ctx, "Share Capital", ifrs.Equity)
	if err != nil {
		t.Fatal(err)
	}
	catSales, err := b.ledger.CreateCategory(ctx, "Product Sales", ifrs.OperatingRevenue)
	if err != nil {
		t.Fatal(err)
	}
	catCOGS, err := b.ledger.CreateCategory(ctx, "Cost of Goods Sold", ifrs.OperatingExpense)
	if err != nil {
		t.Fatal(err)
	}
	catDirect, err := b.ledger.CreateCategory(ctx, "Direct Costs", ifrs.DirectExpense)
	if err != nil {
		t.Fatal(err)
	}

	// Accounts across all 8 statement sections (mix of categorized and uncategorized).
	inventory, err := b.ledger.CreateAccount(ctx, "1200", "Inventory", ifrs.Inventory)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.ledger.AssignCategory(ctx, inventory.ID, catStock.ID); err != nil {
		t.Fatal(err)
	}
	equipment, err := b.ledger.CreateAccount(ctx, "1500", "Equipment", ifrs.NonCurrentAsset)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.ledger.AssignCategory(ctx, equipment.ID, catFixed.ID); err != nil {
		t.Fatal(err)
	}
	accumDep, err := b.ledger.CreateAccount(ctx, "1590", "Accumulated Depreciation", ifrs.ContraAsset)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.ledger.AssignCategory(ctx, accumDep.ID, catContra.ID); err != nil {
		t.Fatal(err)
	}

	vatControl, err := b.ledger.CreateAccount(ctx, "2100", "VAT Control", ifrs.Control)
	if err != nil {
		t.Fatal(err)
	}
	accruedLiab, err := b.ledger.CreateAccount(ctx, "2200", "Accrued Expenses", ifrs.CurrentLiability)
	if err != nil {
		t.Fatal(err)
	}
	payable, err := b.ledger.CreateAccount(ctx, "2400", "Suppliers", ifrs.Payable)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.ledger.AssignCategory(ctx, payable.ID, catPayables.ID); err != nil {
		t.Fatal(err)
	}

	shareCapital, err := b.ledger.CreateAccount(ctx, "3000", "Ordinary Shares", ifrs.Equity)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.ledger.AssignCategory(ctx, shareCapital.ID, catCapital.ID); err != nil {
		t.Fatal(err)
	}

	if err := b.ledger.AssignCategory(ctx, b.revenue.ID, catSales.ID); err != nil {
		t.Fatal(err)
	}
	interestInc, err := b.ledger.CreateAccount(ctx, "4500", "Interest Income", ifrs.NonOperatingRevenue)
	if err != nil {
		t.Fatal(err)
	}
	cogs, err := b.ledger.CreateAccount(ctx, "5000", "Purchases COGS", ifrs.OperatingExpense)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.ledger.AssignCategory(ctx, cogs.ID, catCOGS.ID); err != nil {
		t.Fatal(err)
	}
	directExp, err := b.ledger.CreateAccount(ctx, "6000", "Freight In", ifrs.DirectExpense)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.ledger.AssignCategory(ctx, directExp.ID, catDirect.ID); err != nil {
		t.Fatal(err)
	}
	overheadExp, err := b.ledger.CreateAccount(ctx, "7000", "Office Rent", ifrs.OverheadExpense)
	if err != nil {
		t.Fatal(err)
	}
	otherExp, err := b.ledger.CreateAccount(ctx, "8000", "Bank Charges", ifrs.OtherExpense)
	if err != nil {
		t.Fatal(err)
	}
	reconciliation, err := b.ledger.CreateAccount(ctx, "9000", "Suspense", ifrs.Reconciliation)
	if err != nil {
		t.Fatal(err)
	}

	// Post journals across all sections:
	// J1: Capital injection 500 -> Bank +500, Share Capital -500.
	// J2: Buy equipment 200 on credit -> Equipment +200, Payable -200; plus depreciation 20 -> Overhead +20 (or Direct/Other) -> let's use OtherExp or Depreciation:
	//     Wait: let's keep it crystal clear with 5 journals:
	// J1 (2026-03-01): Share capital 500 -> Debit Bank 500, Credit ShareCapital 500
	// J2 (2026-03-02): Buy inventory 120 & equipment 200 -> Debit Inventory 120, Debit Equipment 200, Credit Payable 320
	// J3 (2026-03-03): Cash sale 400 + 16% VAT (64) -> Debit Bank 464, Credit Sales 400, Credit VAT Control 64
	// J4 (2026-03-04): COGS 150, Direct 30, Overhead 50, Other 10 -> Debit COGS 150, Debit Direct 30, Debit Overhead 50, Debit Other 10, Credit Inventory 120, Credit Accrued 120
	// J5 (2026-03-05): Interest 40, AccumDep 25, Suspense 15 -> Debit Bank 40, Debit Suspense 15, Credit InterestInc 40, Credit AccumDep 25, plus Debit Bank 10?
	// Let's balance J5 cleanly: Debit Bank 40, Credit InterestInc 40; Debit Other 25? No, let's do:
	// J5 (2026-03-05): Debit Bank 40, Credit InterestInc 40 (non-op rev -40)
	// J6 (2026-03-06): Debit OtherExp 25, Credit AccumDep 25 (contra asset -25, other exp +25)
	// J7 (2026-03-07): Debit Bank 15, Credit Reconciliation 15 (reconciliation -15)
	journals := []ifrs.Journal{
		{
			Reference: "REP-1", Date: "2026-03-01", Narration: "Capital",
			Lines: []ifrs.Line{
				{AccountID: b.bank.ID, Debit: amount(t, "500")},
				{AccountID: shareCapital.ID, Credit: amount(t, "500")},
			},
		},
		{
			Reference: "REP-2", Date: "2026-03-02", Narration: "Inventory and equipment",
			Lines: []ifrs.Line{
				{AccountID: inventory.ID, Debit: amount(t, "120")},
				{AccountID: equipment.ID, Debit: amount(t, "200")},
				{AccountID: payable.ID, Credit: amount(t, "320")},
			},
		},
		{
			Reference: "REP-3", Date: "2026-03-03", Narration: "Sale with VAT",
			Lines: []ifrs.Line{
				{AccountID: b.bank.ID, Debit: amount(t, "464")},
				{AccountID: b.revenue.ID, Credit: amount(t, "400")},
				{AccountID: vatControl.ID, Credit: amount(t, "64")},
			},
		},
		{
			Reference: "REP-4", Date: "2026-03-04", Narration: "Expenses",
			Lines: []ifrs.Line{
				{AccountID: cogs.ID, Debit: amount(t, "150")},
				{AccountID: directExp.ID, Debit: amount(t, "30")},
				{AccountID: overheadExp.ID, Debit: amount(t, "50")},
				{AccountID: otherExp.ID, Debit: amount(t, "10")},
				{AccountID: inventory.ID, Credit: amount(t, "120")},
				{AccountID: accruedLiab.ID, Credit: amount(t, "120")},
			},
		},
		{
			Reference: "REP-5", Date: "2026-03-05", Narration: "Interest income",
			Lines: []ifrs.Line{
				{AccountID: b.bank.ID, Debit: amount(t, "40")},
				{AccountID: interestInc.ID, Credit: amount(t, "40")},
			},
		},
		{
			Reference: "REP-6", Date: "2026-03-06", Narration: "Depreciation",
			Lines: []ifrs.Line{
				{AccountID: otherExp.ID, Debit: amount(t, "25")},
				{AccountID: accumDep.ID, Credit: amount(t, "25")},
			},
		},
		{
			Reference: "REP-7", Date: "2026-03-07", Narration: "Suspense",
			Lines: []ifrs.Line{
				{AccountID: b.bank.ID, Debit: amount(t, "15")},
				{AccountID: reconciliation.ID, Credit: amount(t, "15")},
			},
		},
	}
	for _, j := range journals {
		if _, err := b.ledger.Post(ctx, j); err != nil {
			t.Fatalf("post %s: %v", j.Reference, err)
		}
	}

	// Expected values derived from PHP eloquent-ifrs logic
	// (IncomeStatement.php:195-215, BalanceSheet.php:118-150, Account.php::sectionBalances):
	//
	// IncomeStatement (debit - credit):
	//   OPERATING_REVENUES:     Sales = -400
	//   NON_OPERATING_REVENUES: Interest = -40
	//   OPERATING_EXPENSES:     COGS = +150
	//   NON_OPERATING_EXPENSES: Direct +30, Overhead +50, Other +35 (10+25) => Total = +115
	//   GROSS_PROFIT  = -(-400 + 150) = +250
	//   TOTAL_REVENUE = 250 + (-(-40)) = +290
	//   NET_PROFIT    = 290 - 115 = +175
	is, err := b.ledger.IncomeStatement(ctx, "2026-03-01", "2026-03-31")
	if err != nil {
		t.Fatalf("IncomeStatement: %v", err)
	}
	if is.Currency != "USD" || is.EntityID != b.entity.ID {
		t.Fatalf("IS header = %+v", is)
	}
	if is.Totals[ifrs.OperatingRevenues] != amount(t, "-400") {
		t.Fatalf("IS OperatingRevenues = %s, want -400.0000", is.Totals[ifrs.OperatingRevenues])
	}
	if is.Totals[ifrs.NonOperatingRevenues] != amount(t, "-40") {
		t.Fatalf("IS NonOperatingRevenues = %s, want -40.0000", is.Totals[ifrs.NonOperatingRevenues])
	}
	if is.Totals[ifrs.OperatingExpenses] != amount(t, "150") {
		t.Fatalf("IS OperatingExpenses = %s, want 150.0000", is.Totals[ifrs.OperatingExpenses])
	}
	if is.Totals[ifrs.NonOperatingExpenses] != amount(t, "115") {
		t.Fatalf("IS NonOperatingExpenses = %s, want 115.0000", is.Totals[ifrs.NonOperatingExpenses])
	}
	if is.Results.GrossProfit != amount(t, "250") {
		t.Fatalf("IS GrossProfit = %s, want 250.0000", is.Results.GrossProfit)
	}
	if is.Results.TotalRevenue != amount(t, "290") {
		t.Fatalf("IS TotalRevenue = %s, want 290.0000", is.Results.TotalRevenue)
	}
	if is.Results.NetProfit != amount(t, "175") {
		t.Fatalf("IS NetProfit = %s, want 175.0000", is.Results.NetProfit)
	}

	// Verify uncategorized fallback label on Interest Income ("Non Operating Revenue").
	nonOpRevSec, ok := is.Section(ifrs.NonOperatingRevenues)
	if !ok || nonOpRevSec.Name != "Non Operating Revenues" || len(nonOpRevSec.Categories) != 1 {
		t.Fatalf("IS NonOperatingRevenues section = %+v", nonOpRevSec)
	}
	if nonOpRevSec.Categories[0].ID != 0 || nonOpRevSec.Categories[0].Name != "Non Operating Revenue" {
		t.Fatalf("IS NonOperatingRevenue fallback category = %+v", nonOpRevSec.Categories[0])
	}

	// BalanceSheet (debit - credit, through 2026-03-31):
	//   ASSETS: Bank = 500 + 464 + 40 + 15 = 1019; Inventory = 120 - 120 = 0 (omitted);
	//           Equipment = +200; AccumDep = -25 => Total ASSETS = +1194
	//   LIABILITIES: VAT Control = -64; Accrued = -120; Payable = -320 => Total LIABILITIES = -504
	//   EQUITY: ShareCapital = -500; NetProfit (debit-credit of IS) = -175
	//   RECONCILIATION: Suspense = -15
	//   NET_ASSETS = 1194 + (-504 + -15) = +675
	//   TOTAL_EQUITY = -(-500 + -175) = +675
	bs, err := b.ledger.BalanceSheet(ctx, "2026-03-31")
	if err != nil {
		t.Fatalf("BalanceSheet: %v", err)
	}
	if !bs.Results.Balanced {
		t.Fatalf("BalanceSheet not balanced")
	}
	if bs.Totals[ifrs.Assets] != amount(t, "1194") {
		t.Fatalf("BS Assets = %s, want 1194.0000", bs.Totals[ifrs.Assets])
	}
	if bs.Totals[ifrs.Liabilities] != amount(t, "-504") {
		t.Fatalf("BS Liabilities = %s, want -504.0000", bs.Totals[ifrs.Liabilities])
	}
	if bs.Totals[ifrs.StatementEquity] != amount(t, "-500") {
		t.Fatalf("BS Equity = %s, want -500.0000", bs.Totals[ifrs.StatementEquity])
	}
	if bs.Totals[ifrs.StatementReconciliation] != amount(t, "-15") {
		t.Fatalf("BS Reconciliation = %s, want -15.0000", bs.Totals[ifrs.StatementReconciliation])
	}
	if bs.Results.NetAssets != amount(t, "675") {
		t.Fatalf("BS NetAssets = %s, want 675.0000", bs.Results.NetAssets)
	}
	if bs.Results.NetProfit != amount(t, "-175") {
		t.Fatalf("BS NetProfit = %s, want -175.0000", bs.Results.NetProfit)
	}
	if bs.Results.TotalEquity != amount(t, "675") {
		t.Fatalf("BS TotalEquity = %s, want 675.0000", bs.Results.TotalEquity)
	}

	// Verify Inventory (net 0) is omitted from Assets and Net Profit is in Equity categories.
	assetsSec, ok := bs.Section(ifrs.Assets)
	if !ok || assetsSec.Name != "Assets" {
		t.Fatalf("BS Assets section missing")
	}
	for _, cat := range assetsSec.Categories {
		if cat.Name == "Stock" {
			t.Fatalf("zero-balance Inventory category Stock should be omitted, got %+v", cat)
		}
	}
	eqSec, ok := bs.Section(ifrs.StatementEquity)
	if !ok || len(eqSec.Categories) != 2 {
		t.Fatalf("BS Equity categories = %+v, want Share Capital + Net Profit", eqSec.Categories)
	}
	lastCat := eqSec.Categories[len(eqSec.Categories)-1]
	if lastCat.ID != 0 || lastCat.Name != "Net Profit" || lastCat.Total != amount(t, "-175") {
		t.Fatalf("BS Net Profit category = %+v", lastCat)
	}
}

func TestReportsPeriodBoundaries(t *testing.T) {
	ctx := database(t, false)
	b := setup(t, ctx)

	if _, err := b.ledger.Post(ctx, ifrs.Journal{
		Reference: "PB-1", Date: "2026-01-31", Narration: "Before from",
		Lines: []ifrs.Line{{AccountID: b.bank.ID, Debit: amount(t, "10")}, {AccountID: b.revenue.ID, Credit: amount(t, "10")}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ledger.Post(ctx, ifrs.Journal{
		Reference: "PB-2", Date: "2026-02-01", Narration: "On from",
		Lines: []ifrs.Line{{AccountID: b.bank.ID, Debit: amount(t, "20")}, {AccountID: b.revenue.ID, Credit: amount(t, "20")}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ledger.Post(ctx, ifrs.Journal{
		Reference: "PB-3", Date: "2026-02-28", Narration: "On to",
		Lines: []ifrs.Line{{AccountID: b.bank.ID, Debit: amount(t, "30")}, {AccountID: b.revenue.ID, Credit: amount(t, "30")}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ledger.Post(ctx, ifrs.Journal{
		Reference: "PB-4", Date: "2026-03-01", Narration: "After to",
		Lines: []ifrs.Line{{AccountID: b.bank.ID, Debit: amount(t, "40")}, {AccountID: b.revenue.ID, Credit: amount(t, "40")}},
	}); err != nil {
		t.Fatal(err)
	}

	is, err := b.ledger.IncomeStatement(ctx, "2026-02-01", "2026-02-28")
	if err != nil {
		t.Fatal(err)
	}
	if is.Results.NetProfit != amount(t, "50") {
		t.Fatalf("IS NetProfit for [2026-02-01, 2026-02-28] = %s, want 50.0000", is.Results.NetProfit)
	}

	bs, err := b.ledger.BalanceSheet(ctx, "2026-02-28")
	if err != nil {
		t.Fatal(err)
	}
	if bs.Totals[ifrs.Assets] != amount(t, "60") || bs.Results.NetProfit != amount(t, "-60") || !bs.Results.Balanced {
		t.Fatalf("BS asAt 2026-02-28 = %+v", bs)
	}

	if _, err := b.ledger.IncomeStatement(ctx, "2026-03-01", "2026-02-01"); !errors.Is(err, ifrs.ErrInvalid) {
		t.Fatalf("inverted range err = %v, want ErrInvalid", err)
	}
	if _, err := b.ledger.IncomeStatement(ctx, "bad", "2026-02-01"); !errors.Is(err, ifrs.ErrInvalid) {
		t.Fatalf("invalid from err = %v, want ErrInvalid", err)
	}
	if _, err := b.ledger.BalanceSheet(ctx, "bad"); !errors.Is(err, ifrs.ErrInvalid) {
		t.Fatalf("invalid asAt err = %v, want ErrInvalid", err)
	}
}

func TestReportsForeignCurrencyInReportingCurrency(t *testing.T) {
	ctx := database(t, false)
	b := setup(t, ctx)

	eur, err := b.ledger.CreateCurrency(ctx, "EUR", "Euro")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.ledger.CreateExchangeRate(ctx, eur.ID, "2026-01-01", "", parseRate(t, "1.25000000")); err != nil {
		t.Fatal(err)
	}
	if err := b.ledger.SetAccountCurrency(ctx, b.bank.ID, eur.ID); err != nil {
		t.Fatal(err)
	}

	if _, err := b.ledger.Post(ctx, ifrs.Journal{
		CurrencyID: eur.ID,
		Reference:  "FX-REP-1",
		Date:       "2026-04-10",
		Narration:  "EUR sale",
		Lines: []ifrs.Line{
			{AccountID: b.bank.ID, Debit: amount(t, "100")},
			{AccountID: b.revenue.ID, Credit: amount(t, "100")},
		},
	}); err != nil {
		t.Fatal(err)
	}

	is, err := b.ledger.IncomeStatement(ctx, "2026-04-01", "2026-04-30")
	if err != nil {
		t.Fatal(err)
	}
	if is.Currency != "USD" || is.Results.NetProfit != amount(t, "125") {
		t.Fatalf("FX IS = currency %s netProfit %s, want USD 125.0000", is.Currency, is.Results.NetProfit)
	}

	bs, err := b.ledger.BalanceSheet(ctx, "2026-04-30")
	if err != nil {
		t.Fatal(err)
	}
	if bs.Totals[ifrs.Assets] != amount(t, "125") || bs.Results.TotalEquity != amount(t, "125") || !bs.Results.Balanced {
		t.Fatalf("FX BS = %+v", bs)
	}
}

func TestReportsIncludeSoftDeletedHistory(t *testing.T) {
	ctx := database(t, false)
	b := setup(t, ctx)

	cat, err := b.ledger.CreateCategory(ctx, "Legacy Sales", ifrs.OperatingRevenue)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.ledger.AssignCategory(ctx, b.revenue.ID, cat.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ledger.Post(ctx, b.sale(t, "DEL-1")); err != nil {
		t.Fatal(err)
	}

	// Soft-delete the category and the entity; financial history must remain in reports.
	if err := ifrs.Delete(ctx, b.entity.ID, ifrs.Recyclable{Type: ifrs.RecyclableCategory, ID: cat.ID}, nil); err != nil {
		t.Fatal(err)
	}
	if err := ifrs.Delete(ctx, b.entity.ID, ifrs.Recyclable{Type: ifrs.RecyclableEntity, ID: b.entity.ID}, nil); err != nil {
		t.Fatal(err)
	}

	is, err := b.ledger.IncomeStatement(ctx, "2026-01-01", "2026-12-31")
	if err != nil {
		t.Fatalf("IncomeStatement after soft delete: %v", err)
	}
	if is.Results.NetProfit != amount(t, "100") {
		t.Fatalf("IS NetProfit = %s, want 100.0000", is.Results.NetProfit)
	}
	sec, ok := is.Section(ifrs.OperatingRevenues)
	if !ok || len(sec.Categories) != 1 || sec.Categories[0].Name != "Legacy Sales" {
		t.Fatalf("soft-deleted category missing from IS: %+v", sec)
	}

	bs, err := b.ledger.BalanceSheet(ctx, "2026-12-31")
	if err != nil {
		t.Fatalf("BalanceSheet after soft delete: %v", err)
	}
	if bs.Totals[ifrs.Assets] != amount(t, "100") || bs.Results.TotalEquity != amount(t, "100") || !bs.Results.Balanced {
		t.Fatalf("BS after soft delete = %+v", bs)
	}
}

func TestReportsEntityIsolation(t *testing.T) {
	ctx := database(t, false)
	a := setup(t, ctx)
	other, err := ifrs.CreateEntity(ctx, "Other Entity", "EUR")
	if err != nil {
		t.Fatal(err)
	}
	bLedger := ifrs.ForEntity(other.ID)
	bBank, err := bLedger.CreateAccount(ctx, "1000", "Other Bank", ifrs.Bank)
	if err != nil {
		t.Fatal(err)
	}
	bRev, err := bLedger.CreateAccount(ctx, "4000", "Other Sales", ifrs.OperatingRevenue)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bLedger.OpenPeriod(ctx, "2026-01-01", "2027-01-01"); err != nil {
		t.Fatal(err)
	}

	if _, err := a.ledger.Post(ctx, a.sale(t, "ISO-A")); err != nil {
		t.Fatal(err)
	}
	if _, err := bLedger.Post(ctx, ifrs.Journal{
		Reference: "ISO-B", Date: "2026-12-03", Narration: "Other sale",
		Lines: []ifrs.Line{{AccountID: bBank.ID, Debit: amount(t, "250")}, {AccountID: bRev.ID, Credit: amount(t, "250")}},
	}); err != nil {
		t.Fatal(err)
	}

	isA, err := a.ledger.IncomeStatement(ctx, "2026-01-01", "2026-12-31")
	if err != nil {
		t.Fatal(err)
	}
	if isA.Currency != "USD" || isA.Results.NetProfit != amount(t, "100") {
		t.Fatalf("Entity A IS = %+v", isA)
	}

	bsB, err := bLedger.BalanceSheet(ctx, "2026-12-31")
	if err != nil {
		t.Fatal(err)
	}
	if bsB.Currency != "EUR" || bsB.Totals[ifrs.Assets] != amount(t, "250") || bsB.Results.TotalEquity != amount(t, "250") {
		t.Fatalf("Entity B BS = %+v", bsB)
	}

	if _, err := ifrs.ForEntity(999999).IncomeStatement(ctx, "2026-01-01", "2026-12-31"); !errors.Is(err, ifrs.ErrNotFound) {
		t.Fatalf("unknown entity IS err = %v, want ErrNotFound", err)
	}
	if _, err := ifrs.ForEntity(999999).BalanceSheet(ctx, "2026-12-31"); !errors.Is(err, ifrs.ErrNotFound) {
		t.Fatalf("unknown entity BS err = %v, want ErrNotFound", err)
	}
}

func TestBalanceSheetNetLossBalances(t *testing.T) {
	ctx := database(t, false)
	b := setup(t, ctx)

	exp, err := b.ledger.CreateAccount(ctx, "5000", "Rent", ifrs.OperatingExpense)
	if err != nil {
		t.Fatal(err)
	}
	payable, err := b.ledger.CreateAccount(ctx, "2400", "Landlord", ifrs.Payable)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.ledger.Post(ctx, ifrs.Journal{
		Reference: "LOSS-1", Date: "2026-05-01", Narration: "Unpaid rent",
		Lines: []ifrs.Line{{AccountID: exp.ID, Debit: amount(t, "80")}, {AccountID: payable.ID, Credit: amount(t, "80")}},
	}); err != nil {
		t.Fatal(err)
	}

	bs, err := b.ledger.BalanceSheet(ctx, "2026-05-31")
	if err != nil {
		t.Fatal(err)
	}
	if !bs.Results.Balanced || bs.Results.NetAssets != amount(t, "-80") || bs.Results.TotalEquity != amount(t, "-80") || bs.Results.NetProfit != amount(t, "80") {
		t.Fatalf("loss BS = %+v", bs.Results)
	}
}

func TestBalanceSheetAndIncomeStatementWithOpeningBalances(t *testing.T) {
	ctx := database(t, false)
	b := setup(t, ctx)

	equity, err := b.ledger.CreateAccount(ctx, "3000", "Share Capital", ifrs.Equity)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.ledger.CreateBalance(ctx, ifrs.Balance{
		AccountID:   b.bank.ID,
		PeriodID:    b.period.ID,
		Date:        "2026-01-01",
		Reference:   "OB-BANK",
		BalanceType: ifrs.BalanceDebit,
		Amount:      amount(t, "500"),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ledger.CreateBalance(ctx, ifrs.Balance{
		AccountID:   equity.ID,
		PeriodID:    b.period.ID,
		Date:        "2026-01-01",
		Reference:   "OB-EQ",
		BalanceType: ifrs.BalanceCredit,
		Amount:      amount(t, "500"),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ledger.Post(ctx, ifrs.Journal{
		Reference: "SALE-OB-1", Date: "2026-03-10", Narration: "Cash sale",
		Lines: []ifrs.Line{
			{AccountID: b.bank.ID, Debit: amount(t, "120")},
			{AccountID: b.revenue.ID, Credit: amount(t, "120")},
		},
	}); err != nil {
		t.Fatal(err)
	}

	is, err := b.ledger.IncomeStatement(ctx, "2026-01-01", "2026-03-31")
	if err != nil {
		t.Fatal(err)
	}
	if is.Results.NetProfit != amount(t, "120") {
		t.Fatalf("IS NetProfit = %s, want 120.0000", is.Results.NetProfit)
	}

	bs, err := b.ledger.BalanceSheet(ctx, "2026-03-31")
	if err != nil {
		t.Fatal(err)
	}
	if !bs.Results.Balanced {
		t.Fatalf("BS not balanced: %+v", bs.Results)
	}
	if bs.Totals[ifrs.Assets] != amount(t, "620") {
		t.Fatalf("BS Assets = %s, want 620.0000", bs.Totals[ifrs.Assets])
	}
	if bs.Totals[ifrs.StatementEquity] != amount(t, "-500") {
		t.Fatalf("BS Equity = %s, want -500.0000", bs.Totals[ifrs.StatementEquity])
	}
	if bs.Results.NetProfit != amount(t, "-120") || bs.Results.TotalEquity != amount(t, "620") || bs.Results.NetAssets != amount(t, "620") {
		t.Fatalf("BS Results = %+v", bs.Results)
	}
}

func TestReportsManyEntriesPerAccount(t *testing.T) {
	ctx := database(t, false)
	b := setup(t, ctx)

	expense, err := b.ledger.CreateAccount(ctx, "5000", "Operating Expense", ifrs.OperatingExpense)
	if err != nil {
		t.Fatal(err)
	}

	const entriesPerAccount = 250
	var expectedBank, expectedRevenue, expectedExpense ifrs.Amount
	for i := 1; i <= entriesPerAccount; i++ {
		sale := ifrs.Amount(10000 + i) // 1.0001 .. 1.0250
		if _, err := b.ledger.Post(ctx, ifrs.Journal{
			Reference: fmt.Sprintf("MANY-S-%03d", i),
			Date:      "2026-04-10",
			Narration: "Batch sale",
			Lines: []ifrs.Line{
				{AccountID: b.bank.ID, Debit: sale},
				{AccountID: b.revenue.ID, Credit: sale},
			},
		}); err != nil {
			t.Fatal(err)
		}
		expectedBank += sale
		expectedRevenue -= sale

		cost := ifrs.Amount(3000 + i) // 0.3001 .. 0.3250
		if _, err := b.ledger.Post(ctx, ifrs.Journal{
			Reference: fmt.Sprintf("MANY-E-%03d", i),
			Date:      "2026-04-15",
			Narration: "Batch expense",
			Lines: []ifrs.Line{
				{AccountID: expense.ID, Debit: cost},
				{AccountID: b.bank.ID, Credit: cost},
			},
		}); err != nil {
			t.Fatal(err)
		}
		expectedExpense += cost
		expectedBank -= cost
	}

	is, err := b.ledger.IncomeStatement(ctx, "2026-04-01", "2026-04-30")
	if err != nil {
		t.Fatal(err)
	}
	wantNetProfit := -(expectedRevenue + expectedExpense)
	if is.Results.NetProfit != wantNetProfit {
		t.Fatalf("IS NetProfit = %s, want %s", is.Results.NetProfit, wantNetProfit)
	}

	bs, err := b.ledger.BalanceSheet(ctx, "2026-04-30")
	if err != nil {
		t.Fatal(err)
	}
	if !bs.Results.Balanced || bs.Totals[ifrs.Assets] != expectedBank || bs.Results.NetAssets != expectedBank {
		t.Fatalf("BS = %+v, want Assets/NetAssets = %s", bs.Results, expectedBank)
	}

	tb, err := b.ledger.TrialBalance(ctx, "2026-04-30")
	if err != nil {
		t.Fatal(err)
	}
	if tb.TotalDebit != expectedBank+expectedExpense || tb.TotalCredit != -expectedRevenue {
		t.Fatalf("TB = (%s, %s), want (%s, %s)", tb.TotalDebit, tb.TotalCredit, expectedBank+expectedExpense, -expectedRevenue)
	}

	curBank, err := b.ledger.CurrentBalance(ctx, b.bank.ID, "2026-04-01", "2026-04-30")
	if err != nil {
		t.Fatal(err)
	}
	if curBank != expectedBank {
		t.Fatalf("CurrentBalance(bank) = %s, want %s", curBank, expectedBank)
	}

	closeBank, err := b.ledger.ClosingBalance(ctx, b.bank.ID, "2026-04-30")
	if err != nil {
		t.Fatal(err)
	}
	if closeBank != expectedBank {
		t.Fatalf("ClosingBalance(bank) = %s, want %s", closeBank, expectedBank)
	}

	// Verify SQL SUM overflow is caught as ErrOverflow.
	huge := amount(t, "500000000000000.0000")
	for i := 1; i <= 2; i++ {
		if _, err := b.ledger.Post(ctx, ifrs.Journal{
			Reference: fmt.Sprintf("OVERFLOW-%d", i),
			Date:      "2026-05-01",
			Narration: "Overflow boundary",
			Lines: []ifrs.Line{
				{AccountID: b.bank.ID, Debit: huge},
				{AccountID: b.revenue.ID, Credit: huge},
			},
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := b.ledger.IncomeStatement(ctx, "2026-05-01", "2026-05-31"); !errors.Is(err, ifrs.ErrOverflow) {
		t.Fatalf("IncomeStatement overflow got %v, want ErrOverflow", err)
	}
	if _, err := b.ledger.BalanceSheet(ctx, "2026-05-31"); !errors.Is(err, ifrs.ErrOverflow) {
		t.Fatalf("BalanceSheet overflow got %v, want ErrOverflow", err)
	}
	if _, err := b.ledger.TrialBalance(ctx, "2026-05-31"); !errors.Is(err, ifrs.ErrOverflow) {
		t.Fatalf("TrialBalance overflow got %v, want ErrOverflow", err)
	}
	if _, err := b.ledger.CurrentBalance(ctx, b.bank.ID, "2026-05-01", "2026-05-31"); !errors.Is(err, ifrs.ErrOverflow) {
		t.Fatalf("CurrentBalance overflow got %v, want ErrOverflow", err)
	}
}

func TestReportsQueryShapeAggregated(t *testing.T) {
	url := os.Getenv("IFRS_TEST_DATABASE_URL")
	if url == "" {
		url = "sqlite:" + filepath.ToSlash(filepath.Join(t.TempDir(), "query_shape.sqlite"))
	}

	var mu sync.Mutex
	var queries []string
	conn, err := db.Open(db.Config{
		URL: url,
		Listener: func(_ context.Context, q db.ExecutedQuery) {
			mu.Lock()
			queries = append(queries, q.SQL)
			mu.Unlock()
		},
	}, sqlite.Driver, postgres.Driver, mysql.Driver)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	ctx := conn.Context(context.Background())
	if _, err := (db.Migrator{DB: conn, Migrations: ifrs.Migrations()}).Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	b := setup(t, ctx)

	postBatch := func(prefix string, n int) {
		for i := 1; i <= n; i++ {
			if _, err := b.ledger.Post(ctx, ifrs.Journal{
				Reference: fmt.Sprintf("%s-%03d", prefix, i),
				Date:      "2026-06-10",
				Narration: "Query shape entry",
				Lines: []ifrs.Line{
					{AccountID: b.bank.ID, Debit: amount(t, "10.00")},
					{AccountID: b.revenue.ID, Credit: amount(t, "10.00")},
				},
			}); err != nil {
				t.Fatal(err)
			}
		}
	}

	capture := func(fn func() error) []string {
		t.Helper()
		mu.Lock()
		queries = nil
		mu.Unlock()
		if err := fn(); err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		defer mu.Unlock()
		out := make([]string, len(queries))
		copy(out, queries)
		return out
	}

	assertSingleAggregatedEntryQuery := func(name string, qs []string) int {
		t.Helper()
		entryQueries := 0
		for _, raw := range qs {
			upper := strings.ToUpper(raw)
			if strings.Contains(upper, "IFRS_ENTRIES") {
				entryQueries++
				if !strings.Contains(upper, "SUM(") || !strings.Contains(upper, "GROUP BY") {
					t.Fatalf("%s executed non-aggregated ifrs_entries query: %s", name, raw)
				}
			}
		}
		if entryQueries != 1 {
			t.Fatalf("%s executed %d ifrs_entries queries, want 1", name, entryQueries)
		}
		return len(qs)
	}

	postBatch("QS-A", 20)
	isCountA := assertSingleAggregatedEntryQuery("IncomeStatement(20)", capture(func() error {
		_, err := b.ledger.IncomeStatement(ctx, "2026-06-01", "2026-06-30")
		return err
	}))
	bsCountA := assertSingleAggregatedEntryQuery("BalanceSheet(20)", capture(func() error {
		_, err := b.ledger.BalanceSheet(ctx, "2026-06-30")
		return err
	}))
	tbCountA := assertSingleAggregatedEntryQuery("TrialBalance(20)", capture(func() error {
		_, err := b.ledger.TrialBalance(ctx, "2026-06-30")
		return err
	}))
	cbCountA := assertSingleAggregatedEntryQuery("CurrentBalance(20)", capture(func() error {
		_, err := b.ledger.CurrentBalance(ctx, b.bank.ID, "2026-06-01", "2026-06-30")
		return err
	}))
	clCountA := assertSingleAggregatedEntryQuery("ClosingBalance(20)", capture(func() error {
		_, err := b.ledger.ClosingBalance(ctx, b.bank.ID, "2026-06-30")
		return err
	}))

	postBatch("QS-B", 40)
	if c := assertSingleAggregatedEntryQuery("IncomeStatement(60)", capture(func() error {
		_, err := b.ledger.IncomeStatement(ctx, "2026-06-01", "2026-06-30")
		return err
	})); c != isCountA {
		t.Fatalf("IncomeStatement query count changed with entry count: %d vs %d", c, isCountA)
	}
	if c := assertSingleAggregatedEntryQuery("BalanceSheet(60)", capture(func() error {
		_, err := b.ledger.BalanceSheet(ctx, "2026-06-30")
		return err
	})); c != bsCountA {
		t.Fatalf("BalanceSheet query count changed with entry count: %d vs %d", c, bsCountA)
	}
	if c := assertSingleAggregatedEntryQuery("TrialBalance(60)", capture(func() error {
		_, err := b.ledger.TrialBalance(ctx, "2026-06-30")
		return err
	})); c != tbCountA {
		t.Fatalf("TrialBalance query count changed with entry count: %d vs %d", c, tbCountA)
	}
	if c := assertSingleAggregatedEntryQuery("CurrentBalance(60)", capture(func() error {
		_, err := b.ledger.CurrentBalance(ctx, b.bank.ID, "2026-06-01", "2026-06-30")
		return err
	})); c != cbCountA {
		t.Fatalf("CurrentBalance query count changed with entry count: %d vs %d", c, cbCountA)
	}
	if c := assertSingleAggregatedEntryQuery("ClosingBalance(60)", capture(func() error {
		_, err := b.ledger.ClosingBalance(ctx, b.bank.ID, "2026-06-30")
		return err
	})); c != clCountA {
		t.Fatalf("ClosingBalance query count changed with entry count: %d vs %d", c, clCountA)
	}
}
