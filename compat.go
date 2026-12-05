package ifrs

import (
	"fmt"
	"strings"
)

// CompatOptions configures the host-owned user table used by eloquent-ifrs.
// Empty fields default to users and bigint, matching upstream defaults.
type CompatOptions struct {
	UserTable  string
	UserIDType string
}

const (
	CompatTableEntities            = "ifrs_entities"
	CompatTableCurrencies          = "ifrs_currencies"
	CompatTableExchangeRates       = "ifrs_exchange_rates"
	CompatTableReportingPeriods    = "ifrs_reporting_periods"
	CompatTableRecycledObjects     = "ifrs_recycled_objects"
	CompatTableCategories          = "ifrs_categories"
	CompatTableAccounts            = "ifrs_accounts"
	CompatTableVats                = "ifrs_vats"
	CompatTableBalances            = "ifrs_balances"
	CompatTableTransactions        = "ifrs_transactions"
	CompatTableAssignments         = "ifrs_assignments"
	CompatTableLineItems           = "ifrs_line_items"
	CompatTableLedgers             = "ifrs_ledgers"
	CompatTableClosingRates        = "ifrs_closing_rates"
	CompatTableClosingTransactions = "ifrs_closing_transactions"
	CompatTableAppliedVats         = "ifrs_applied_vats"
)

// CompatColumn constants name the columns in the compatibility schema.
const (
	CompatColumnAccountID         = "account_id"
	CompatColumnAccountType       = "account_type"
	CompatColumnAmount            = "amount"
	CompatColumnAssignmentDate    = "assignment_date"
	CompatColumnAttachmentID      = "attachment_id"
	CompatColumnAttachmentType    = "attachment_type"
	CompatColumnBalance           = "balance"
	CompatColumnBalanceType       = "balance_type"
	CompatColumnCalendarYear      = "calendar_year"
	CompatColumnCategoryID        = "category_id"
	CompatColumnCategoryType      = "category_type"
	CompatColumnClearedID         = "cleared_id"
	CompatColumnClearedType       = "cleared_type"
	CompatColumnClosingDate       = "closing_date"
	CompatColumnCode              = "code"
	CompatColumnCompound          = "compound"
	CompatColumnCompoundVat       = "compound_vat"
	CompatColumnCreatedAt         = "created_at"
	CompatColumnCredited          = "credited"
	CompatColumnCurrencyCode      = "currency_code"
	CompatColumnCurrencyID        = "currency_id"
	CompatColumnDeletedAt         = "deleted_at"
	CompatColumnDescription       = "description"
	CompatColumnDestroyedAt       = "destroyed_at"
	CompatColumnEntityID          = "entity_id"
	CompatColumnEntryType         = "entry_type"
	CompatColumnExchangeRateID    = "exchange_rate_id"
	CompatColumnFolioAccount      = "folio_account"
	CompatColumnForexAccountID    = "forex_account_id"
	CompatColumnHash              = "hash"
	CompatColumnID                = "id"
	CompatColumnLineItemID        = "line_item_id"
	CompatColumnLocale            = "locale"
	CompatColumnMainAccountAmount = "main_account_amount"
	CompatColumnMidYearBalances   = "mid_year_balances"
	CompatColumnMultiCurrency     = "multi_currency"
	CompatColumnName              = "name"
	CompatColumnNarration         = "narration"
	CompatColumnParentID          = "parent_id"
	CompatColumnPeriodCount       = "period_count"
	CompatColumnPostAccount       = "post_account"
	CompatColumnPostingDate       = "posting_date"
	CompatColumnQuantity          = "quantity"
	CompatColumnRate              = "rate"
	CompatColumnRecyclableID      = "recyclable_id"
	CompatColumnRecyclableType    = "recyclable_type"
	CompatColumnReference         = "reference"
	CompatColumnReportingPeriodID = "reporting_period_id"
	CompatColumnStatus            = "status"
	CompatColumnTransactionDate   = "transaction_date"
	CompatColumnTransactionID     = "transaction_id"
	CompatColumnTransactionNo     = "transaction_no"
	CompatColumnTransactionType   = "transaction_type"
	CompatColumnUpdatedAt         = "updated_at"
	CompatColumnUserID            = "user_id"
	CompatColumnValidFrom         = "valid_from"
	CompatColumnValidTo           = "valid_to"
	CompatColumnVatID             = "vat_id"
	CompatColumnVatInclusive      = "vat_inclusive"
	CompatColumnYearStart         = "year_start"
)

type compatColumn struct {
	name, kind string
	nullable   bool
	def        string
}
type compatForeign struct{ column, table string }
type compatTable struct {
	name    string
	columns []compatColumn
	foreign []compatForeign
}

// Schema derived from eloquent-ifrs (MIT), see docs/compat-schema.md.
var compatSchema = []compatTable{
	{"ifrs_entities", []compatColumn{
		{"currency_id", "unsigned bigint", true, ""},
		{"parent_id", "unsigned bigint", true, ""},
		{"name", "varchar(300)", false, ""},
		{"multi_currency", "boolean", false, "false"},
		{"mid_year_balances", "boolean", false, "false"},
		{"year_start", "integer", false, "1"},
		{"destroyed_at", "datetime(0)", true, ""},
		{"locale", "varchar(20)", false, "en_GB"},
		{"deleted_at", "timestamp(0)", true, ""},
		{"created_at", "timestamp(0)", true, ""},
		{"updated_at", "timestamp(0)", true, ""},
	}, []compatForeign{{"parent_id", "ifrs_entities"}}},
	{"ifrs_currencies", []compatColumn{
		{"entity_id", "unsigned bigint", false, ""},
		{"name", "varchar(300)", false, ""},
		{"currency_code", "varchar(3)", false, ""},
		{"destroyed_at", "datetime(0)", true, ""},
		{"deleted_at", "timestamp(0)", true, ""},
		{"created_at", "timestamp(0)", true, ""},
		{"updated_at", "timestamp(0)", true, ""},
	}, []compatForeign{{"entity_id", "ifrs_entities"}}},
	{"ifrs_exchange_rates", []compatColumn{
		{"entity_id", "unsigned bigint", false, ""},
		{"currency_id", "unsigned bigint", false, ""},
		{"valid_from", "datetime(0)", false, ""},
		{"valid_to", "datetime(0)", true, ""},
		{"rate", "decimal(13,4)", false, "1"},
		{"destroyed_at", "datetime(0)", true, ""},
		{"deleted_at", "timestamp(0)", true, ""},
		{"created_at", "timestamp(0)", true, ""},
		{"updated_at", "timestamp(0)", true, ""},
	}, []compatForeign{{"entity_id", "ifrs_entities"}, {"currency_id", "ifrs_currencies"}}},
	{"ifrs_reporting_periods", []compatColumn{
		{"entity_id", "unsigned bigint", false, ""},
		{"period_count", "integer", false, ""},
		{"calendar_year", "year", false, ""},
		{"destroyed_at", "datetime(0)", true, ""},
		{"status", "enum(OPEN, CLOSED, ADJUSTING)", false, "OPEN"},
		{"closing_date", "datetime(0)", true, ""},
		{"deleted_at", "timestamp(0)", true, ""},
		{"created_at", "timestamp(0)", true, ""},
		{"updated_at", "timestamp(0)", true, ""},
	}, []compatForeign{{"entity_id", "ifrs_entities"}}},
	{"ifrs_recycled_objects", []compatColumn{
		{"entity_id", "unsigned bigint", false, ""},
		{"user_id", "unsigned integer / unsigned bigint / uuid", false, ""},
		{"recyclable_id", "unsigned integer / signed bigint / uuid", false, ""},
		{"recyclable_type", "varchar(300)", false, ""},
		{"destroyed_at", "datetime(0)", true, ""},
		{"deleted_at", "timestamp(0)", true, ""},
		{"created_at", "timestamp(0)", true, ""},
		{"updated_at", "timestamp(0)", true, ""},
	}, []compatForeign{{"entity_id", "ifrs_entities"}, {"user_id", ""}}},
	{"ifrs_categories", []compatColumn{
		{"entity_id", "unsigned bigint", false, ""},
		{"name", "varchar(300)", false, ""},
		{"destroyed_at", "datetime(0)", true, ""},
		{"category_type", "enum (configured account keys)", false, ""},
		{"deleted_at", "timestamp(0)", true, ""},
		{"created_at", "timestamp(0)", true, ""},
		{"updated_at", "timestamp(0)", true, ""},
	}, []compatForeign{{"entity_id", "ifrs_entities"}}},
	{"ifrs_accounts", []compatColumn{
		{"entity_id", "unsigned bigint", false, ""},
		{"category_id", "unsigned bigint", true, ""},
		{"currency_id", "unsigned bigint", false, ""},
		{"code", "integer", false, ""},
		{"name", "varchar(255)", false, ""},
		{"description", "varchar(1000)", true, ""},
		{"destroyed_at", "datetime(0)", true, ""},
		{"account_type", "enum (configured account keys)", false, ""},
		{"deleted_at", "timestamp(0)", true, ""},
		{"created_at", "timestamp(0)", true, ""},
		{"updated_at", "timestamp(0)", true, ""},
	}, []compatForeign{{"entity_id", "ifrs_entities"}, {"category_id", "ifrs_categories"}, {"currency_id", "ifrs_currencies"}}},
	{"ifrs_vats", []compatColumn{
		{"entity_id", "unsigned bigint", false, ""},
		{"account_id", "unsigned bigint", true, ""},
		{"code", "varchar(1)", false, ""},
		{"name", "varchar(300)", false, ""},
		{"rate", "decimal(13,4)", false, ""},
		{"destroyed_at", "datetime(0)", true, ""},
		{"deleted_at", "timestamp(0)", true, ""},
		{"created_at", "timestamp(0)", true, ""},
		{"updated_at", "timestamp(0)", true, ""},
	}, []compatForeign{{"entity_id", "ifrs_entities"}, {"account_id", "ifrs_accounts"}}},
	{"ifrs_balances", []compatColumn{
		{"entity_id", "unsigned bigint", false, ""},
		{"account_id", "unsigned bigint", false, ""},
		{"currency_id", "unsigned bigint", false, ""},
		{"exchange_rate_id", "unsigned bigint", false, ""},
		{"reporting_period_id", "unsigned bigint", false, ""},
		{"reference", "varchar(255)", true, ""},
		{"transaction_date", "datetime(0)", false, ""},
		{"transaction_no", "varchar(255)", false, ""},
		{"balance", "decimal(13,4)", false, ""},
		{"destroyed_at", "datetime(0)", true, ""},
		{"transaction_type", "enum(IN, BL, JN)", false, "JN"},
		{"balance_type", "enum(D, C)", false, "D"},
		{"deleted_at", "timestamp(0)", true, ""},
		{"created_at", "timestamp(0)", true, ""},
		{"updated_at", "timestamp(0)", true, ""},
	}, []compatForeign{{"entity_id", "ifrs_entities"}, {"currency_id", "ifrs_currencies"}, {"exchange_rate_id", "ifrs_exchange_rates"}, {"account_id", "ifrs_accounts"}, {"reporting_period_id", "ifrs_reporting_periods"}}},
	{"ifrs_transactions", []compatColumn{
		{"entity_id", "unsigned bigint", false, ""},
		{"account_id", "unsigned bigint", false, ""},
		{"currency_id", "unsigned bigint", false, ""},
		{"exchange_rate_id", "unsigned bigint", false, ""},
		{"transaction_date", "datetime(0)", false, ""},
		{"reference", "varchar(255)", true, ""},
		{"transaction_no", "varchar(255)", false, ""},
		{"narration", "varchar(1000)", false, ""},
		{"credited", "boolean", false, "true"},
		{"destroyed_at", "datetime(0)", true, ""},
		{"transaction_type", "enum(CS, IN, CN, RC, CP, BL, DN, PY, CE, JN)", false, ""},
		{"main_account_amount", "decimal(13,4)", false, "0"},
		{"compound", "boolean", false, "false"},
		{"attachment_id", "unsigned bigint", true, ""},
		{"attachment_type", "varchar(255)", true, ""},
		{"deleted_at", "timestamp(0)", true, ""},
		{"created_at", "timestamp(0)", true, ""},
		{"updated_at", "timestamp(0)", true, ""},
	}, []compatForeign{{"entity_id", "ifrs_entities"}, {"currency_id", "ifrs_currencies"}, {"exchange_rate_id", "ifrs_exchange_rates"}, {"account_id", "ifrs_accounts"}}},
	{"ifrs_assignments", []compatColumn{
		{"entity_id", "unsigned bigint", false, ""},
		{"transaction_id", "unsigned bigint", false, ""},
		{"forex_account_id", "unsigned bigint", true, ""},
		{"assignment_date", "datetime(0)", false, ""},
		{"cleared_id", "unsigned bigint", false, ""},
		{"cleared_type", "varchar(300)", false, ""},
		{"amount", "decimal(13,4)", false, ""},
		{"deleted_at", "timestamp(0)", true, ""},
		{"created_at", "timestamp(0)", true, ""},
		{"updated_at", "timestamp(0)", true, ""},
	}, []compatForeign{{"entity_id", "ifrs_entities"}, {"transaction_id", "ifrs_transactions"}, {"forex_account_id", "ifrs_accounts"}}},
	{"ifrs_line_items", []compatColumn{
		{"entity_id", "unsigned bigint", false, ""},
		{"account_id", "unsigned bigint", false, ""},
		{"transaction_id", "unsigned bigint", true, ""},
		{"narration", "varchar(500)", true, ""},
		{"amount", "decimal(13,4)", false, ""},
		{"quantity", "decimal(13,4)", false, "1"},
		{"vat_inclusive", "boolean", false, "false"},
		{"destroyed_at", "datetime(0)", true, ""},
		{"credited", "boolean", false, "false"},
		{"compound_vat", "boolean", false, "false"},
		{"deleted_at", "timestamp(0)", true, ""},
		{"created_at", "timestamp(0)", true, ""},
		{"updated_at", "timestamp(0)", true, ""},
	}, []compatForeign{{"entity_id", "ifrs_entities"}, {"account_id", "ifrs_accounts"}, {"transaction_id", "ifrs_transactions"}}},
	{"ifrs_ledgers", []compatColumn{
		{"entity_id", "unsigned bigint", false, ""},
		{"transaction_id", "unsigned bigint", false, ""},
		{"vat_id", "unsigned bigint", true, ""},
		{"post_account", "unsigned bigint", false, ""},
		{"folio_account", "unsigned bigint", false, ""},
		{"line_item_id", "unsigned bigint", true, ""},
		{"currency_id", "unsigned bigint", false, ""},
		{"posting_date", "datetime(0)", false, ""},
		{"amount", "decimal(13,4)", false, ""},
		{"hash", "varchar(500)", true, ""},
		{"destroyed_at", "datetime(0)", true, ""},
		{"entry_type", "enum(D, C)", false, ""},
		{"rate", "decimal(13,4)", false, "1"},
		{"deleted_at", "timestamp(0)", true, ""},
		{"created_at", "timestamp(0)", true, ""},
		{"updated_at", "timestamp(0)", true, ""},
	}, []compatForeign{{"entity_id", "ifrs_entities"}, {"currency_id", "ifrs_currencies"}, {"vat_id", "ifrs_vats"}, {"transaction_id", "ifrs_transactions"}, {"post_account", "ifrs_accounts"}, {"folio_account", "ifrs_accounts"}, {"line_item_id", "ifrs_line_items"}}},
	{"ifrs_closing_rates", []compatColumn{
		{"entity_id", "unsigned bigint", false, ""},
		{"reporting_period_id", "unsigned bigint", false, ""},
		{"exchange_rate_id", "unsigned bigint", false, ""},
		{"destroyed_at", "datetime(0)", true, ""},
		{"deleted_at", "timestamp(0)", true, ""},
		{"created_at", "timestamp(0)", true, ""},
		{"updated_at", "timestamp(0)", true, ""},
	}, []compatForeign{{"entity_id", "ifrs_entities"}, {"reporting_period_id", "ifrs_reporting_periods"}, {"exchange_rate_id", "ifrs_exchange_rates"}}},
	{"ifrs_closing_transactions", []compatColumn{
		{"entity_id", "unsigned bigint", false, ""},
		{"reporting_period_id", "unsigned bigint", false, ""},
		{"transaction_id", "unsigned bigint", false, ""},
		{"currency_id", "unsigned bigint", false, ""},
		{"destroyed_at", "datetime(0)", true, ""},
		{"deleted_at", "timestamp(0)", true, ""},
		{"created_at", "timestamp(0)", true, ""},
		{"updated_at", "timestamp(0)", true, ""},
	}, []compatForeign{{"entity_id", "ifrs_entities"}, {"reporting_period_id", "ifrs_reporting_periods"}, {"transaction_id", "ifrs_transactions"}, {"currency_id", "ifrs_currencies"}}},
	{"ifrs_applied_vats", []compatColumn{
		{"vat_id", "unsigned bigint", false, ""},
		{"line_item_id", "unsigned bigint", false, ""},
		{"amount", "decimal(13,4)", false, ""},
		{"deleted_at", "timestamp(0)", true, ""},
		{"created_at", "timestamp(0)", true, ""},
		{"updated_at", "timestamp(0)", true, ""},
	}, []compatForeign{{"vat_id", "ifrs_vats"}, {"line_item_id", "ifrs_line_items"}}},
}

// CompatMigrations returns fresh CREATE TABLE statements for the documented
// eloquent-ifrs schema. It does not create or alter the host user table.
func CompatMigrations(dialect string, opts CompatOptions) ([]string, error) {
	if opts.UserTable == "" {
		opts.UserTable = "users"
	}
	if opts.UserIDType == "" {
		opts.UserIDType = "bigint"
	}
	if dialect != "sqlite" && dialect != "mysql" && dialect != "postgres" {
		return nil, fmt.Errorf("ifrs: unsupported dialect %q", dialect)
	}
	if opts.UserIDType != "integer" && opts.UserIDType != "bigint" && opts.UserIDType != "uuid" {
		return nil, fmt.Errorf("ifrs: unsupported user ID type %q", opts.UserIDType)
	}
	quote := func(s string) string {
		if dialect == "mysql" {
			return "`" + strings.ReplaceAll(s, "`", "``") + "`"
		}
		return "\"" + strings.ReplaceAll(s, "\"", "\"\"") + "\""
	}
	var out []string
	for _, table := range compatSchema {
		id := "INTEGER PRIMARY KEY AUTOINCREMENT"
		if dialect == "mysql" {
			id = "BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY"
		}
		if dialect == "postgres" {
			id = "BIGINT GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY"
		}
		lines := []string{quote("id") + " " + id}
		for _, c := range table.columns {
			kind := c.kind
			if strings.Contains(kind, " / ") {
				switch opts.UserIDType {
				case "integer":
					kind = "unsigned integer"
				case "bigint":
					if c.name == "user_id" {
						kind = "unsigned bigint"
					} else {
						kind = "signed bigint"
					}
				case "uuid":
					kind = "uuid"
				}
			}
			typ := compatType(dialect, kind)
			line := quote(c.name) + " " + typ
			if !c.nullable {
				line += " NOT NULL"
			}
			if c.def != "" {
				v := c.def
				switch v {
				case "true":
					if dialect == "postgres" {
						v = "true"
					} else {
						v = "1"
					}
				case "false":
					if dialect == "postgres" {
						v = "false"
					} else {
						v = "0"
					}
				case "OPEN", "JN", "D", "en_GB":
					v = "'" + v + "'"
				}
				line += " DEFAULT " + v
			}
			if strings.HasPrefix(kind, "enum") && dialect != "mysql" {
				values := compatEnum(kind)
				line += " CHECK (" + quote(c.name) + " IN (" + values + "))"
			}
			lines = append(lines, line)
		}
		for _, fk := range table.foreign {
			target := fk.table
			if target == "" {
				target = opts.UserTable
			}
			lines = append(lines, "FOREIGN KEY ("+quote(fk.column)+") REFERENCES "+quote(target)+" ("+quote("id")+")")
		}
		out = append(out, "CREATE TABLE "+quote(table.name)+" (\n  "+strings.Join(lines, ",\n  ")+"\n)")
	}
	return out, nil
}

func compatEnum(kind string) string {
	values := strings.TrimSuffix(strings.TrimPrefix(kind, "enum("), ")")
	if strings.Contains(kind, "configured account keys") {
		values = "NON_CURRENT_ASSET, CONTRA_ASSET, INVENTORY, BANK, CURRENT_ASSET, RECEIVABLE, NON_CURRENT_LIABILITY, CONTROL, CURRENT_LIABILITY, PAYABLE, RECONCILIATION, EQUITY, OPERATING_REVENUE, OPERATING_EXPENSE, NON_OPERATING_REVENUE, DIRECT_EXPENSE, OVERHEAD_EXPENSE, OTHER_EXPENSE"
	}
	parts := strings.Split(values, ", ")
	for i := range parts {
		parts[i] = "'" + parts[i] + "'"
	}
	return strings.Join(parts, ", ")
}

func compatType(dialect, kind string) string {
	if strings.HasPrefix(kind, "enum") {
		if dialect == "mysql" {
			return "ENUM(" + compatEnum(kind) + ")"
		}
		return "VARCHAR(255)"
	}
	switch kind {
	case "unsigned bigint":
		if dialect == "mysql" {
			return "BIGINT UNSIGNED"
		}
		return "BIGINT"
	case "signed bigint":
		return "BIGINT"
	case "unsigned integer":
		if dialect == "mysql" {
			return "INT UNSIGNED"
		}
		return "INTEGER"
	case "integer":
		return "INTEGER"
	case "uuid":
		if dialect == "postgres" {
			return "UUID"
		}
		return "CHAR(36)"
	case "year":
		if dialect == "mysql" {
			return "YEAR"
		}
		return "INTEGER"
	case "boolean":
		if dialect == "mysql" {
			return "TINYINT(1)"
		}
		return "BOOLEAN"
	case "datetime(0)":
		if dialect == "postgres" {
			return "TIMESTAMP(0) WITHOUT TIME ZONE"
		}
		return "DATETIME"
	case "timestamp(0)":
		if dialect == "postgres" {
			return "TIMESTAMP(0) WITHOUT TIME ZONE"
		}
		return "TIMESTAMP"
	default:
		return strings.ToUpper(kind)
	}
}
