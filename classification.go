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
