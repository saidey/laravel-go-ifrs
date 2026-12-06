package ifrs

// StatementSection identifies a section in the upstream default statements.
type StatementSection string

const (
	Assets                  StatementSection = "ASSETS"
	Liabilities             StatementSection = "LIABILITIES"
	StatementEquity         StatementSection = "EQUITY"
	StatementReconciliation StatementSection = "RECONCILIATION"
	OperatingRevenues       StatementSection = "OPERATING_REVENUES"
	NonOperatingRevenues    StatementSection = "NON_OPERATING_REVENUES"
	OperatingExpenses       StatementSection = "OPERATING_EXPENSES"
	NonOperatingExpenses    StatementSection = "NON_OPERATING_EXPENSES"
)

// StatementSection returns the default Eloquent IFRS statement section for an
// account type. An unknown type returns an empty section and false.
func (t AccountType) StatementSection() (StatementSection, bool) {
	switch t {
	case NonCurrentAsset, ContraAsset, Inventory, Bank, CurrentAsset, Receivable:
		return Assets, true
	case NonCurrentLiability, Control, CurrentLiability, Payable:
		return Liabilities, true
	case Equity:
		return StatementEquity, true
	case Reconciliation:
		return StatementReconciliation, true
	case OperatingRevenue:
		return OperatingRevenues, true
	case NonOperatingRevenue:
		return NonOperatingRevenues, true
	case OperatingExpense:
		return OperatingExpenses, true
	case DirectExpense, OverheadExpense, OtherExpense:
		return NonOperatingExpenses, true
	default:
		return "", false
	}
}

func (t AccountType) isIncomeStatement() bool {
	section, ok := t.StatementSection()
	if !ok {
		return false
	}
	switch section {
	case OperatingRevenues, NonOperatingRevenues, OperatingExpenses, NonOperatingExpenses:
		return true
	}
	return false
}

// Label returns the default Eloquent IFRS display name for a statement section.
func (s StatementSection) Label() string {
	switch s {
	case Assets:
		return "Assets"
	case Liabilities:
		return "Liabilities"
	case StatementEquity:
		return "Equity"
	case StatementReconciliation:
		return "Reconciliation"
	case OperatingRevenues:
		return "Operating Revenues"
	case NonOperatingRevenues:
		return "Non Operating Revenues"
	case OperatingExpenses:
		return "Operating Expenses"
	case NonOperatingExpenses:
		return "Non Operating Expenses"
	default:
		return string(s)
	}
}

// Label returns the default Eloquent IFRS display name for an account type.
func (t AccountType) Label() string {
	switch t {
	case NonCurrentAsset:
		return "Non Current Asset"
	case ContraAsset:
		return "Contra Asset"
	case Inventory:
		return "Inventory"
	case Bank:
		return "Bank"
	case CurrentAsset:
		return "Current Asset"
	case Receivable:
		return "Receivable"
	case NonCurrentLiability:
		return "Non Current Liability"
	case Control:
		return "Control"
	case CurrentLiability:
		return "Current Liability"
	case Payable:
		return "Payable"
	case Equity:
		return "Equity"
	case OperatingRevenue:
		return "Operating Revenue"
	case OperatingExpense:
		return "Operating Expense"
	case NonOperatingRevenue:
		return "Non Operating Revenue"
	case DirectExpense:
		return "Direct Expense"
	case OverheadExpense:
		return "Overhead Expense"
	case OtherExpense:
		return "Other Expense"
	case Reconciliation:
		return "Reconciliation"
	default:
		return string(t)
	}
}
