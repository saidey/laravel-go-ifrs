package ifrs

import (
	"errors"
	"time"
)

var (
	ErrInvalid                    = errors.New("ifrs: invalid input")
	ErrNotFound                   = errors.New("ifrs: record not found for entity")
	ErrUnbalanced                 = errors.New("ifrs: journal debits must equal credits")
	ErrPeriodClosed               = errors.New("ifrs: reporting period is closed")
	ErrPeriodAdjusting            = errors.New("ifrs: adjusting reporting period only accepts journal entries")
	ErrPeriodMissing              = errors.New("ifrs: no reporting period covers this date")
	ErrPeriodOverlap              = errors.New("ifrs: reporting periods overlap")
	ErrPeriodDuplicate            = errors.New("ifrs: reporting period already exists for calendar year")
	ErrInvalidPeriodStatus        = errors.New("ifrs: invalid reporting period status transition")
	ErrDuplicateReference         = errors.New("ifrs: journal reference already posted")
	ErrDuplicateCurrency          = errors.New("ifrs: currency code already exists for entity")
	ErrExchangeRateOverlap        = errors.New("ifrs: exchange rates overlap")
	ErrExchangeRateMissing        = errors.New("ifrs: no exchange rate covers this date")
	ErrInvalidCurrency            = errors.New("ifrs: currency does not match single-currency account")
	ErrCategoryType               = errors.New("ifrs: category type does not match account type")
	ErrMissingMainAccount         = errors.New("ifrs: main account missing from lines")
	ErrDuplicateMainAccount       = errors.New("ifrs: main account appears more than once")
	ErrMainAccount                = errors.New("ifrs: invalid main account type")
	ErrLineAccount                = errors.New("ifrs: invalid line account type")
	ErrNegativeAmount             = errors.New("ifrs: balance amount cannot be negative")
	ErrInvalidBalanceType         = errors.New("ifrs: invalid balance type")
	ErrInvalidBalanceTransaction  = errors.New("ifrs: invalid balance transaction type")
	ErrInvalidBalanceDate         = errors.New("ifrs: balance date must be on or before period start")
	ErrInvalidAccountClassBalance = errors.New("ifrs: income statement accounts cannot have opening balances")
	ErrIntegrity                  = errors.New("ifrs: ledger integrity violation")
	ErrHangingTransactions        = errors.New("ifrs: account has existing transactions or balances")
	ErrPostedTransaction          = errors.New("ifrs: cannot delete a posted transaction")
	ErrDestroyed                  = errors.New("ifrs: destroyed record cannot be restored")
	ErrMissingVATAccount          = errors.New("ifrs: positive VAT rate requires a control account")
	ErrVATAccountType             = errors.New("ifrs: VAT account must be of type CONTROL")
	ErrVATNotAllowed              = errors.New("ifrs: transaction type does not allow VAT")
	ErrUnassignableTransaction    = errors.New("ifrs: transaction type cannot be assigned")
	ErrUnclearableTransaction     = errors.New("ifrs: transaction type cannot be cleared")
	ErrSelfClearance              = errors.New("ifrs: transaction cannot clear itself")
	ErrUnpostedAssignment         = errors.New("ifrs: transaction must be posted before assignment")
	ErrInvalidClearanceAccount    = errors.New("ifrs: clearance transactions must share main account")
	ErrInvalidClearanceCurrency   = errors.New("ifrs: clearance transactions must share currency")
	ErrInvalidClearanceEntry      = errors.New("ifrs: clearance transactions must have opposite main account entries")
	ErrInsufficientBalance        = errors.New("ifrs: insufficient transaction balance for assignment")
	ErrOverClearance              = errors.New("ifrs: assignment exceeds uncleared amount")
	ErrMissingForexAccount        = errors.New("ifrs: forex account is required when exchange rates differ")
	ErrMixedAssignment            = errors.New("ifrs: transaction cannot be both assigned and cleared")
	ErrInvalidTransaction         = errors.New("ifrs: compound transactions cannot be assigned or cleared")
	ErrDuplicateClosingRate       = errors.New("ifrs: closing rate already exists for currency and period")
	ErrMissingClosingRate         = errors.New("ifrs: missing closing rate for currency")
	ErrInvalidForexAccount        = errors.New("ifrs: translation forex account must be of type EQUITY")
)

// AccountType uses the account type names of Eloquent IFRS.
type AccountType string

const (
	NonCurrentAsset     AccountType = "NON_CURRENT_ASSET"
	ContraAsset         AccountType = "CONTRA_ASSET"
	Inventory           AccountType = "INVENTORY"
	Bank                AccountType = "BANK"
	CurrentAsset        AccountType = "CURRENT_ASSET"
	Receivable          AccountType = "RECEIVABLE"
	NonCurrentLiability AccountType = "NON_CURRENT_LIABILITY"
	Control             AccountType = "CONTROL"
	CurrentLiability    AccountType = "CURRENT_LIABILITY"
	Payable             AccountType = "PAYABLE"
	Equity              AccountType = "EQUITY"
	OperatingRevenue    AccountType = "OPERATING_REVENUE"
	OperatingExpense    AccountType = "OPERATING_EXPENSE"
	NonOperatingRevenue AccountType = "NON_OPERATING_REVENUE"
	DirectExpense       AccountType = "DIRECT_EXPENSE"
	OverheadExpense     AccountType = "OVERHEAD_EXPENSE"
	OtherExpense        AccountType = "OTHER_EXPENSE"
	Reconciliation      AccountType = "RECONCILIATION"
)

func (t AccountType) valid() bool {
	switch t {
	case NonCurrentAsset, ContraAsset, Inventory, Bank, CurrentAsset, Receivable,
		NonCurrentLiability, Control, CurrentLiability, Payable, Equity,
		OperatingRevenue, OperatingExpense, NonOperatingRevenue, DirectExpense,
		OverheadExpense, OtherExpense, Reconciliation:
		return true
	}
	return false
}

// Entity is an independent set of books. Currency is its reporting currency.
// YearStart is the 1-based fiscal year start month (1 = January).
type Entity struct {
	DeletedAt *time.Time `json:"deleted_at"`
	ID        int64      `json:"id"`
	Name      string     `json:"name"`
	Currency  string     `json:"currency"`
	YearStart int        `json:"year_start"`
}

// Currency is an entity-scoped currency definition.
type Currency struct {
	ID       int64  `json:"id"`
	EntityID int64  `json:"entity_id"`
	Code     string `json:"code"`
	Name     string `json:"name"`
}

// ExchangeRate is an effective-dated conversion rate from a currency to the entity's reporting currency.
// ValidFrom and ValidTo (inclusive when set) use YYYY-MM-DD calendar dates.
type ExchangeRate struct {
	ID         int64   `json:"id"`
	EntityID   int64   `json:"entity_id"`
	CurrencyID int64   `json:"currency_id"`
	ValidFrom  string  `json:"valid_from"`
	ValidTo    *string `json:"valid_to"`
	Rate       Rate    `json:"rate"`
}

func (t AccountType) singleCurrency() bool {
	return t == Bank
}

type Category struct {
	DeletedAt *time.Time  `json:"deleted_at"`
	ID        int64       `json:"id"`
	EntityID  int64       `json:"entity_id"`
	Name      string      `json:"name"`
	Type      AccountType `json:"type"`
}

type Account struct {
	DeletedAt  *time.Time  `json:"deleted_at"`
	ID         int64       `json:"id"`
	EntityID   int64       `json:"entity_id"`
	Code       string      `json:"code"`
	Name       string      `json:"name"`
	Type       AccountType `json:"type"`
	CategoryID *int64      `json:"category_id"`
	CurrencyID *int64      `json:"currency_id"`
}

// PeriodStatus represents the lifecycle state of a reporting period.
type PeriodStatus string

const (
	PeriodOpen      PeriodStatus = "OPEN"
	PeriodAdjusting PeriodStatus = "ADJUSTING"
	PeriodClosed    PeriodStatus = "CLOSED"
)

func (s PeriodStatus) valid() bool {
	switch s {
	case PeriodOpen, PeriodAdjusting, PeriodClosed:
		return true
	}
	return false
}

// Period covers Start through the day before End. Dates use YYYY-MM-DD.
type Period struct {
	DeletedAt    *time.Time   `json:"deleted_at"`
	ID           int64        `json:"id"`
	EntityID     int64        `json:"entity_id"`
	CalendarYear *int         `json:"calendar_year,omitempty"`
	PeriodCount  int          `json:"period_count"`
	Start        string       `json:"start"`
	End          string       `json:"end"`
	Status       PeriodStatus `json:"status"`
	ClosingDate  *string      `json:"closing_date,omitempty"`
	Closed       bool         `json:"closed"`
}

// BalanceType identifies whether an opening balance is a debit or credit.
type BalanceType string

const (
	BalanceDebit  BalanceType = "D"
	BalanceCredit BalanceType = "C"
)

func (b BalanceType) valid() bool {
	return b == BalanceDebit || b == BalanceCredit
}

// Balance is an opening balance for a balance-sheet account in a reporting
// period, stored in the entity's reporting currency.
type Balance struct {
	ID              int64           `json:"id"`
	EntityID        int64           `json:"entity_id"`
	AccountID       int64           `json:"account_id"`
	PeriodID        int64           `json:"period_id"`
	TransactionType TransactionType `json:"transaction_type,omitempty"`
	Date            string          `json:"date,omitempty"`
	Reference       string          `json:"reference,omitempty"`
	BalanceType     BalanceType     `json:"balance_type"`
	Amount          Amount          `json:"amount"`
}

// Line contains exactly one positive Debit or Credit.
type Line struct {
	AccountID    int64   `json:"account_id" db:"account_id"`
	Debit        Amount  `json:"debit" db:"debit"`
	Credit       Amount  `json:"credit" db:"credit"`
	VATIDs       []int64 `json:"vat_ids,omitempty" db:"-"`
	VATInclusive bool    `json:"vat_inclusive,omitempty" db:"-"`
	CompoundVAT  bool    `json:"compound_vat,omitempty" db:"-"`
}

// VAT is an entity-scoped tax rate linked to a Control account when Rate > 0.
// Rate is stored as a percentage with four decimal places (e.g. "16" for 16%).
type VAT struct {
	ID        int64  `json:"id" db:"id"`
	EntityID  int64  `json:"entity_id" db:"entity_id"`
	Code      string `json:"code" db:"code"`
	Name      string `json:"name" db:"name"`
	Rate      Amount `json:"rate" db:"rate"`
	AccountID *int64 `json:"account_id" db:"account_id"`
}

// AppliedVAT records the calculated VAT amount applied to a posted entry.
type AppliedVAT struct {
	ID       int64  `json:"id" db:"id"`
	EntityID int64  `json:"entity_id" db:"entity_id"`
	EntryID  int64  `json:"entry_id" db:"entry_id"`
	VATID    int64  `json:"vat_id" db:"vat_id"`
	Amount   Amount `json:"amount" db:"amount"`
}

// Journal is a posting request. CurrencyID defaults to the entity's reporting
// currency; ExchangeRateID optionally pins an effective exchange rate for that
// currency and date. Reference must be unique within the entity.
type Journal struct {
	Type           TransactionType `json:"type,omitempty"`
	MainAccountID  int64           `json:"main_account_id,omitempty"`
	CurrencyID     int64           `json:"currency_id,omitempty"`
	ExchangeRateID int64           `json:"exchange_rate_id,omitempty"`
	Reference      string          `json:"reference"`
	Date           string          `json:"date"`
	Narration      string          `json:"narration"`
	Lines          []Line          `json:"lines"`
}

type TrialBalanceRow struct {
	Account Account `json:"account"`
	Debit   Amount  `json:"debit"`
	Credit  Amount  `json:"credit"`
}

// TrialBalance is cumulative through AsOf, including that date. Rows contain
// net account balances; TotalDebit and TotalCredit are the sums of those rows.
type TrialBalance struct {
	EntityID    int64             `json:"entity_id"`
	Currency    string            `json:"currency"`
	AsOf        string            `json:"as_of"`
	Rows        []TrialBalanceRow `json:"rows"`
	TotalDebit  Amount            `json:"total_debit"`
	TotalCredit Amount            `json:"total_credit"`
}

// StatementAccount holds an account and its reporting-currency balance (debit - credit)
// within a financial statement category.
type StatementAccount struct {
	Account Account `json:"account"`
	Balance Amount  `json:"balance"`
}

// StatementCategory groups non-zero accounts within a financial statement section.
// Uncategorized accounts use ID 0 and the account type's default display label.
type StatementCategory struct {
	ID       int64              `json:"id"`
	Name     string             `json:"name"`
	Total    Amount             `json:"total"`
	Accounts []StatementAccount `json:"accounts"`
}

// StatementSectionGroup represents a financial statement section with its categories and total.
type StatementSectionGroup struct {
	Section    StatementSection    `json:"section"`
	Name       string              `json:"name"`
	Total      Amount              `json:"total"`
	Categories []StatementCategory `json:"categories"`
}

// IncomeStatementResults holds the computed profit subtotals for an income statement.
// Profits are positive and losses are negative, matching Eloquent IFRS.
type IncomeStatementResults struct {
	GrossProfit  Amount `json:"gross_profit"`
	TotalRevenue Amount `json:"total_revenue"`
	NetProfit    Amount `json:"net_profit"`
}

// IncomeStatement summarizes revenues and expenses over [From, To] inclusive
// in the entity's reporting currency. Section totals follow debit-minus-credit
// sign conventions (revenues negative, expenses positive).
type IncomeStatement struct {
	EntityID int64                       `json:"entity_id"`
	Currency string                      `json:"currency"`
	From     string                      `json:"from"`
	To       string                      `json:"to"`
	Sections []StatementSectionGroup     `json:"sections"`
	Totals   map[StatementSection]Amount `json:"totals"`
	Results  IncomeStatementResults      `json:"results"`
}

// Section returns the named section group from the income statement.
func (r IncomeStatement) Section(s StatementSection) (StatementSectionGroup, bool) {
	for _, group := range r.Sections {
		if group.Section == s {
			return group, true
		}
	}
	return StatementSectionGroup{}, false
}

// BalanceSheetResults holds the computed totals for a balance sheet.
// NetProfit is the cumulative income-statement result in debit-minus-credit sign
// (profit negative, loss positive), matching Eloquent IFRS.
type BalanceSheetResults struct {
	NetAssets   Amount `json:"net_assets"`
	NetProfit   Amount `json:"net_profit"`
	TotalEquity Amount `json:"total_equity"`
	Balanced    bool   `json:"balanced"`
}

// BalanceSheet summarizes assets, liabilities, equity (including NetProfit), and
// reconciliation accounts through AsAt inclusive in the entity's reporting currency.
type BalanceSheet struct {
	EntityID int64                       `json:"entity_id"`
	Currency string                      `json:"currency"`
	AsAt     string                      `json:"as_at"`
	Sections []StatementSectionGroup     `json:"sections"`
	Totals   map[StatementSection]Amount `json:"totals"`
	Results  BalanceSheetResults         `json:"results"`
}

// Section returns the named section group from the balance sheet.
func (r BalanceSheet) Section(s StatementSection) (StatementSectionGroup, bool) {
	for _, group := range r.Sections {
		if group.Section == s {
			return group, true
		}
	}
	return StatementSectionGroup{}, false
}

// RecycledObject identifies an object recorded for recycling.
type RecycledObject struct {
	ID             int64      `json:"id"`
	EntityID       int64      `json:"entity_id"`
	UserID         *int64     `json:"user_id"`
	RecyclableType string     `json:"recyclable_type"`
	RecyclableID   int64      `json:"recyclable_id"`
	DestroyedAt    *time.Time `json:"destroyed_at"`
	CreatedAt      *time.Time `json:"created_at"`
	UpdatedAt      *time.Time `json:"updated_at"`
	DeletedAt      *time.Time `json:"deleted_at"`
}

// ClearedTransaction identifies a posted journal in ifrs_assignments.cleared_type.
const ClearedTransaction = "transaction"

// Assignment records a settlement allocation from TransactionID to ClearedID.
type Assignment struct {
	ID             int64  `json:"id"`
	EntityID       int64  `json:"entity_id"`
	TransactionID  int64  `json:"transaction_id"`
	ClearedID      int64  `json:"cleared_id"`
	ClearedType    string `json:"cleared_type"`
	Date           string `json:"date"`
	Amount         Amount `json:"amount"`
	ForexAccountID *int64 `json:"forex_account_id,omitempty"`
}

// AssignmentRequest specifies a settlement allocation in the transaction's currency.
// ClearedType defaults to ClearedTransaction and Currency defaults to the cleared/clearing currency.
// ForexAccountID is required when the clearing and cleared transactions have different exchange rates.
type AssignmentRequest struct {
	TransactionID  int64  `json:"transaction_id"`
	ClearedID      int64  `json:"cleared_id"`
	ClearedType    string `json:"cleared_type,omitempty"`
	Date           string `json:"date"`
	Amount         Amount `json:"amount"`
	Currency       string `json:"currency,omitempty"`
	ForexAccountID int64  `json:"forex_account_id,omitempty"`
}

// ClosingRate binds an exchange rate to a reporting period for year-end FX translation.
type ClosingRate struct {
	ID             int64 `json:"id" db:"id"`
	EntityID       int64 `json:"entity_id" db:"entity_id"`
	PeriodID       int64 `json:"period_id" db:"period_id"`
	ExchangeRateID int64 `json:"exchange_rate_id" db:"exchange_rate_id"`
}

// ClosingTransaction records a year-end FX translation journal for a period and currency.
type ClosingTransaction struct {
	ID            int64 `json:"id" db:"id"`
	EntityID      int64 `json:"entity_id" db:"entity_id"`
	PeriodID      int64 `json:"period_id" db:"period_id"`
	TransactionID int64 `json:"transaction_id" db:"transaction_id"`
	CurrencyID    int64 `json:"currency_id" db:"currency_id"`
}
