package ifrs_test

import (
	ifrs "github.com/saidey/laravel-go-ifrs"
	"testing"
)

func TestStatementSections(t *testing.T) {
	tests := []struct {
		kind    ifrs.AccountType
		section ifrs.StatementSection
	}{
		{ifrs.NonCurrentAsset, ifrs.Assets}, {ifrs.ContraAsset, ifrs.Assets}, {ifrs.Inventory, ifrs.Assets}, {ifrs.Bank, ifrs.Assets}, {ifrs.CurrentAsset, ifrs.Assets}, {ifrs.Receivable, ifrs.Assets},
		{ifrs.NonCurrentLiability, ifrs.Liabilities}, {ifrs.Control, ifrs.Liabilities}, {ifrs.CurrentLiability, ifrs.Liabilities}, {ifrs.Payable, ifrs.Liabilities},
		{ifrs.Equity, ifrs.StatementEquity}, {ifrs.Reconciliation, ifrs.StatementReconciliation}, {ifrs.OperatingRevenue, ifrs.OperatingRevenues}, {ifrs.NonOperatingRevenue, ifrs.NonOperatingRevenues}, {ifrs.OperatingExpense, ifrs.OperatingExpenses}, {ifrs.DirectExpense, ifrs.NonOperatingExpenses}, {ifrs.OverheadExpense, ifrs.NonOperatingExpenses}, {ifrs.OtherExpense, ifrs.NonOperatingExpenses},
	}
	for _, tt := range tests {
		t.Run(string(tt.kind), func(t *testing.T) {
			got, ok := tt.kind.StatementSection()
			if !ok || got != tt.section {
				t.Fatalf("section = %q, %v; want %q", got, ok, tt.section)
			}
		})
	}
	if got, ok := ifrs.AccountType("INVALID").StatementSection(); ok || got != "" {
		t.Fatalf("unknown section = %q, %v", got, ok)
	}
}
