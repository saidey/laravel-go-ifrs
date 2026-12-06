package ifrs

import "testing"

func TestPostingRulesParity(t *testing.T) {
	all := []AccountType{NonCurrentAsset, ContraAsset, Inventory, Bank, CurrentAsset, Receivable, NonCurrentLiability, Control, CurrentLiability, Payable, Equity, OperatingRevenue, OperatingExpense, NonOperatingRevenue, DirectExpense, OverheadExpense, OtherExpense, Reconciliation}
	purchases := []AccountType{OperatingExpense, DirectExpense, OverheadExpense, OtherExpense, NonCurrentAsset, CurrentAsset, Inventory}
	tests := []struct {
		kind        TransactionType
		main, lines []AccountType
	}{
		{CashSale, []AccountType{Bank}, []AccountType{OperatingRevenue}},
		{ClientInvoice, []AccountType{Receivable}, []AccountType{OperatingRevenue}},
		{CreditNote, []AccountType{Receivable}, []AccountType{OperatingRevenue}},
		{ClientReceipt, []AccountType{Receivable}, []AccountType{Bank}},
		{CashPurchase, []AccountType{Bank}, purchases},
		{SupplierBill, []AccountType{Payable}, purchases},
		{DebitNote, []AccountType{Payable}, purchases},
		{SupplierPayment, []AccountType{Payable}, []AccountType{Bank}},
		{ContraEntry, []AccountType{Bank}, []AccountType{Bank}},
		{JournalEntry, all, all},
	}
	contains := func(list []AccountType, a AccountType) bool {
		for _, v := range list {
			if v == a {
				return true
			}
		}
		return false
	}
	for _, tt := range tests {
		t.Run(string(tt.kind), func(t *testing.T) {
			for _, a := range all {
				if got, want := tt.kind.allowsMain(a), contains(tt.main, a); got != want {
					t.Errorf("main %s = %v, want %v", a, got, want)
				}
				if got, want := tt.kind.allowsLine(a), contains(tt.lines, a); got != want {
					t.Errorf("line %s = %v, want %v", a, got, want)
				}
			}
		})
	}
	if TransactionType("bad").valid() {
		t.Fatal("unknown transaction type accepted")
	}
}
