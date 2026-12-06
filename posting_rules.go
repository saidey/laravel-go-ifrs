package ifrs

import "strings"

// TransactionType identifies an Eloquent IFRS transaction family.
type TransactionType string

const (
	CashSale        TransactionType = "CS"
	ClientInvoice   TransactionType = "IN"
	CreditNote      TransactionType = "CN"
	ClientReceipt   TransactionType = "RC"
	CashPurchase    TransactionType = "CP"
	SupplierBill    TransactionType = "BL"
	DebitNote       TransactionType = "DN"
	SupplierPayment TransactionType = "PY"
	ContraEntry     TransactionType = "CE"
	JournalEntry    TransactionType = "JN"
)

func (t TransactionType) valid() bool {
	switch t {
	case CashSale, ClientInvoice, CreditNote, ClientReceipt, CashPurchase, SupplierBill, DebitNote, SupplierPayment, ContraEntry, JournalEntry:
		return true
	}
	return false
}

func (t TransactionType) assignable() bool {
	switch t {
	case ClientReceipt, SupplierPayment, CreditNote, DebitNote, JournalEntry:
		return true
	}
	return false
}

func (t TransactionType) clearable() bool {
	switch t {
	case ClientInvoice, SupplierBill, JournalEntry:
		return true
	}
	return false
}
func (t TransactionType) allowsMain(a AccountType) bool {
	switch t {
	case CashSale, CashPurchase, ContraEntry:
		return a == Bank
	case ClientInvoice, CreditNote, ClientReceipt:
		return a == Receivable
	case SupplierBill, DebitNote, SupplierPayment:
		return a == Payable
	case JournalEntry:
		return true
	}
	return false
}
func (t TransactionType) allowsLine(a AccountType) bool {
	switch t {
	case CashSale, ClientInvoice, CreditNote:
		return a == OperatingRevenue
	case CashPurchase, SupplierBill, DebitNote:
		switch a {
		case OperatingExpense, DirectExpense, OverheadExpense, OtherExpense, NonCurrentAsset, CurrentAsset, Inventory:
			return true
		}
	case ClientReceipt, SupplierPayment, ContraEntry:
		return a == Bank
	case JournalEntry:
		return true
	}
	return false
}

func (t TransactionType) allowsVAT() bool {
	switch t {
	case ClientReceipt, SupplierPayment, ContraEntry:
		return false
	}
	return true
}

func (t TransactionType) allowedTypes(main bool) string {
	types := []AccountType{NonCurrentAsset, ContraAsset, Inventory, Bank, CurrentAsset, Receivable, NonCurrentLiability, Control, CurrentLiability, Payable, Equity, OperatingRevenue, OperatingExpense, NonOperatingRevenue, DirectExpense, OverheadExpense, OtherExpense, Reconciliation}
	var allowed []string
	for _, kind := range types {
		if (main && t.allowsMain(kind)) || (!main && t.allowsLine(kind)) {
			allowed = append(allowed, string(kind))
		}
	}
	return strings.Join(allowed, ", ")
}
