package ifrs

import (
	"database/sql"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

type expectedColumn struct {
	name, typ string
	notnull   int
	def       string
}
type expectedFK struct{ col, table string }
type expectedTable struct {
	name    string
	columns []expectedColumn
	fks     []expectedFK
}

// The fixture follows docs/compat-schema.md independently of the DDL builder.
var expectedCompat = []expectedTable{
	{"ifrs_entities", []expectedColumn{
		{"id", "INTEGER", 0, ""},
		{"currency_id", "BIGINT", 0, ""},
		{"parent_id", "BIGINT", 0, ""},
		{"name", "VARCHAR(300)", 1, ""},
		{"multi_currency", "BOOLEAN", 1, "0"},
		{"mid_year_balances", "BOOLEAN", 1, "0"},
		{"year_start", "INTEGER", 1, "1"},
		{"destroyed_at", "DATETIME", 0, ""},
		{"locale", "VARCHAR(20)", 1, "'en_GB'"},
		{"deleted_at", "TIMESTAMP", 0, ""},
		{"created_at", "TIMESTAMP", 0, ""},
		{"updated_at", "TIMESTAMP", 0, ""},
	}, []expectedFK{{"parent_id", "ifrs_entities"}}},
	{"ifrs_currencies", []expectedColumn{
		{"id", "INTEGER", 0, ""},
		{"entity_id", "BIGINT", 1, ""},
		{"name", "VARCHAR(300)", 1, ""},
		{"currency_code", "VARCHAR(3)", 1, ""},
		{"destroyed_at", "DATETIME", 0, ""},
		{"deleted_at", "TIMESTAMP", 0, ""},
		{"created_at", "TIMESTAMP", 0, ""},
		{"updated_at", "TIMESTAMP", 0, ""},
	}, []expectedFK{{"entity_id", "ifrs_entities"}}},
	{"ifrs_exchange_rates", []expectedColumn{
		{"id", "INTEGER", 0, ""},
		{"entity_id", "BIGINT", 1, ""},
		{"currency_id", "BIGINT", 1, ""},
		{"valid_from", "DATETIME", 1, ""},
		{"valid_to", "DATETIME", 0, ""},
		{"rate", "DECIMAL(13,4)", 1, "1"},
		{"destroyed_at", "DATETIME", 0, ""},
		{"deleted_at", "TIMESTAMP", 0, ""},
		{"created_at", "TIMESTAMP", 0, ""},
		{"updated_at", "TIMESTAMP", 0, ""},
	}, []expectedFK{{"entity_id", "ifrs_entities"}, {"currency_id", "ifrs_currencies"}}},
	{"ifrs_reporting_periods", []expectedColumn{
		{"id", "INTEGER", 0, ""},
		{"entity_id", "BIGINT", 1, ""},
		{"period_count", "INTEGER", 1, ""},
		{"calendar_year", "INTEGER", 1, ""},
		{"destroyed_at", "DATETIME", 0, ""},
		{"status", "VARCHAR(255)", 1, "'OPEN'"},
		{"closing_date", "DATETIME", 0, ""},
		{"deleted_at", "TIMESTAMP", 0, ""},
		{"created_at", "TIMESTAMP", 0, ""},
		{"updated_at", "TIMESTAMP", 0, ""},
	}, []expectedFK{{"entity_id", "ifrs_entities"}}},
	{"ifrs_recycled_objects", []expectedColumn{
		{"id", "INTEGER", 0, ""},
		{"entity_id", "BIGINT", 1, ""},
		{"user_id", "USER", 1, ""},
		{"recyclable_id", "USER", 1, ""},
		{"recyclable_type", "VARCHAR(300)", 1, ""},
		{"destroyed_at", "DATETIME", 0, ""},
		{"deleted_at", "TIMESTAMP", 0, ""},
		{"created_at", "TIMESTAMP", 0, ""},
		{"updated_at", "TIMESTAMP", 0, ""},
	}, []expectedFK{{"entity_id", "ifrs_entities"}, {"user_id", "host_users"}}},
	{"ifrs_categories", []expectedColumn{
		{"id", "INTEGER", 0, ""},
		{"entity_id", "BIGINT", 1, ""},
		{"name", "VARCHAR(300)", 1, ""},
		{"destroyed_at", "DATETIME", 0, ""},
		{"category_type", "VARCHAR(255)", 1, ""},
		{"deleted_at", "TIMESTAMP", 0, ""},
		{"created_at", "TIMESTAMP", 0, ""},
		{"updated_at", "TIMESTAMP", 0, ""},
	}, []expectedFK{{"entity_id", "ifrs_entities"}}},
	{"ifrs_accounts", []expectedColumn{
		{"id", "INTEGER", 0, ""},
		{"entity_id", "BIGINT", 1, ""},
		{"category_id", "BIGINT", 0, ""},
		{"currency_id", "BIGINT", 1, ""},
		{"code", "INTEGER", 1, ""},
		{"name", "VARCHAR(255)", 1, ""},
		{"description", "VARCHAR(1000)", 0, ""},
		{"destroyed_at", "DATETIME", 0, ""},
		{"account_type", "VARCHAR(255)", 1, ""},
		{"deleted_at", "TIMESTAMP", 0, ""},
		{"created_at", "TIMESTAMP", 0, ""},
		{"updated_at", "TIMESTAMP", 0, ""},
	}, []expectedFK{{"entity_id", "ifrs_entities"}, {"category_id", "ifrs_categories"}, {"currency_id", "ifrs_currencies"}}},
	{"ifrs_vats", []expectedColumn{
		{"id", "INTEGER", 0, ""},
		{"entity_id", "BIGINT", 1, ""},
		{"account_id", "BIGINT", 0, ""},
		{"code", "VARCHAR(1)", 1, ""},
		{"name", "VARCHAR(300)", 1, ""},
		{"rate", "DECIMAL(13,4)", 1, ""},
		{"destroyed_at", "DATETIME", 0, ""},
		{"deleted_at", "TIMESTAMP", 0, ""},
		{"created_at", "TIMESTAMP", 0, ""},
		{"updated_at", "TIMESTAMP", 0, ""},
	}, []expectedFK{{"entity_id", "ifrs_entities"}, {"account_id", "ifrs_accounts"}}},
	{"ifrs_balances", []expectedColumn{
		{"id", "INTEGER", 0, ""},
		{"entity_id", "BIGINT", 1, ""},
		{"account_id", "BIGINT", 1, ""},
		{"currency_id", "BIGINT", 1, ""},
		{"exchange_rate_id", "BIGINT", 1, ""},
		{"reporting_period_id", "BIGINT", 1, ""},
		{"reference", "VARCHAR(255)", 0, ""},
		{"transaction_date", "DATETIME", 1, ""},
		{"transaction_no", "VARCHAR(255)", 1, ""},
		{"balance", "DECIMAL(13,4)", 1, ""},
		{"destroyed_at", "DATETIME", 0, ""},
		{"transaction_type", "VARCHAR(255)", 1, "'JN'"},
		{"balance_type", "VARCHAR(255)", 1, "'D'"},
		{"deleted_at", "TIMESTAMP", 0, ""},
		{"created_at", "TIMESTAMP", 0, ""},
		{"updated_at", "TIMESTAMP", 0, ""},
	}, []expectedFK{{"entity_id", "ifrs_entities"}, {"currency_id", "ifrs_currencies"}, {"exchange_rate_id", "ifrs_exchange_rates"}, {"account_id", "ifrs_accounts"}, {"reporting_period_id", "ifrs_reporting_periods"}}},
	{"ifrs_transactions", []expectedColumn{
		{"id", "INTEGER", 0, ""},
		{"entity_id", "BIGINT", 1, ""},
		{"account_id", "BIGINT", 1, ""},
		{"currency_id", "BIGINT", 1, ""},
		{"exchange_rate_id", "BIGINT", 1, ""},
		{"transaction_date", "DATETIME", 1, ""},
		{"reference", "VARCHAR(255)", 0, ""},
		{"transaction_no", "VARCHAR(255)", 1, ""},
		{"narration", "VARCHAR(1000)", 1, ""},
		{"credited", "BOOLEAN", 1, "1"},
		{"destroyed_at", "DATETIME", 0, ""},
		{"transaction_type", "VARCHAR(255)", 1, ""},
		{"main_account_amount", "DECIMAL(13,4)", 1, "0"},
		{"compound", "BOOLEAN", 1, "0"},
		{"attachment_id", "BIGINT", 0, ""},
		{"attachment_type", "VARCHAR(255)", 0, ""},
		{"deleted_at", "TIMESTAMP", 0, ""},
		{"created_at", "TIMESTAMP", 0, ""},
		{"updated_at", "TIMESTAMP", 0, ""},
	}, []expectedFK{{"entity_id", "ifrs_entities"}, {"currency_id", "ifrs_currencies"}, {"exchange_rate_id", "ifrs_exchange_rates"}, {"account_id", "ifrs_accounts"}}},
	{"ifrs_assignments", []expectedColumn{
		{"id", "INTEGER", 0, ""},
		{"entity_id", "BIGINT", 1, ""},
		{"transaction_id", "BIGINT", 1, ""},
		{"forex_account_id", "BIGINT", 0, ""},
		{"assignment_date", "DATETIME", 1, ""},
		{"cleared_id", "BIGINT", 1, ""},
		{"cleared_type", "VARCHAR(300)", 1, ""},
		{"amount", "DECIMAL(13,4)", 1, ""},
		{"deleted_at", "TIMESTAMP", 0, ""},
		{"created_at", "TIMESTAMP", 0, ""},
		{"updated_at", "TIMESTAMP", 0, ""},
	}, []expectedFK{{"entity_id", "ifrs_entities"}, {"transaction_id", "ifrs_transactions"}, {"forex_account_id", "ifrs_accounts"}}},
	{"ifrs_line_items", []expectedColumn{
		{"id", "INTEGER", 0, ""},
		{"entity_id", "BIGINT", 1, ""},
		{"account_id", "BIGINT", 1, ""},
		{"transaction_id", "BIGINT", 0, ""},
		{"narration", "VARCHAR(500)", 0, ""},
		{"amount", "DECIMAL(13,4)", 1, ""},
		{"quantity", "DECIMAL(13,4)", 1, "1"},
		{"vat_inclusive", "BOOLEAN", 1, "0"},
		{"destroyed_at", "DATETIME", 0, ""},
		{"credited", "BOOLEAN", 1, "0"},
		{"compound_vat", "BOOLEAN", 1, "0"},
		{"deleted_at", "TIMESTAMP", 0, ""},
		{"created_at", "TIMESTAMP", 0, ""},
		{"updated_at", "TIMESTAMP", 0, ""},
	}, []expectedFK{{"entity_id", "ifrs_entities"}, {"account_id", "ifrs_accounts"}, {"transaction_id", "ifrs_transactions"}}},
	{"ifrs_ledgers", []expectedColumn{
		{"id", "INTEGER", 0, ""},
		{"entity_id", "BIGINT", 1, ""},
		{"transaction_id", "BIGINT", 1, ""},
		{"vat_id", "BIGINT", 0, ""},
		{"post_account", "BIGINT", 1, ""},
		{"folio_account", "BIGINT", 1, ""},
		{"line_item_id", "BIGINT", 0, ""},
		{"currency_id", "BIGINT", 1, ""},
		{"posting_date", "DATETIME", 1, ""},
		{"amount", "DECIMAL(13,4)", 1, ""},
		{"hash", "VARCHAR(500)", 0, ""},
		{"destroyed_at", "DATETIME", 0, ""},
		{"entry_type", "VARCHAR(255)", 1, ""},
		{"rate", "DECIMAL(13,4)", 1, "1"},
		{"deleted_at", "TIMESTAMP", 0, ""},
		{"created_at", "TIMESTAMP", 0, ""},
		{"updated_at", "TIMESTAMP", 0, ""},
	}, []expectedFK{{"entity_id", "ifrs_entities"}, {"currency_id", "ifrs_currencies"}, {"vat_id", "ifrs_vats"}, {"transaction_id", "ifrs_transactions"}, {"post_account", "ifrs_accounts"}, {"folio_account", "ifrs_accounts"}, {"line_item_id", "ifrs_line_items"}}},
	{"ifrs_closing_rates", []expectedColumn{
		{"id", "INTEGER", 0, ""},
		{"entity_id", "BIGINT", 1, ""},
		{"reporting_period_id", "BIGINT", 1, ""},
		{"exchange_rate_id", "BIGINT", 1, ""},
		{"destroyed_at", "DATETIME", 0, ""},
		{"deleted_at", "TIMESTAMP", 0, ""},
		{"created_at", "TIMESTAMP", 0, ""},
		{"updated_at", "TIMESTAMP", 0, ""},
	}, []expectedFK{{"entity_id", "ifrs_entities"}, {"reporting_period_id", "ifrs_reporting_periods"}, {"exchange_rate_id", "ifrs_exchange_rates"}}},
	{"ifrs_closing_transactions", []expectedColumn{
		{"id", "INTEGER", 0, ""},
		{"entity_id", "BIGINT", 1, ""},
		{"reporting_period_id", "BIGINT", 1, ""},
		{"transaction_id", "BIGINT", 1, ""},
		{"currency_id", "BIGINT", 1, ""},
		{"destroyed_at", "DATETIME", 0, ""},
		{"deleted_at", "TIMESTAMP", 0, ""},
		{"created_at", "TIMESTAMP", 0, ""},
		{"updated_at", "TIMESTAMP", 0, ""},
	}, []expectedFK{{"entity_id", "ifrs_entities"}, {"reporting_period_id", "ifrs_reporting_periods"}, {"transaction_id", "ifrs_transactions"}, {"currency_id", "ifrs_currencies"}}},
	{"ifrs_applied_vats", []expectedColumn{
		{"id", "INTEGER", 0, ""},
		{"vat_id", "BIGINT", 1, ""},
		{"line_item_id", "BIGINT", 1, ""},
		{"amount", "DECIMAL(13,4)", 1, ""},
		{"deleted_at", "TIMESTAMP", 0, ""},
		{"created_at", "TIMESTAMP", 0, ""},
		{"updated_at", "TIMESTAMP", 0, ""},
	}, []expectedFK{{"vat_id", "ifrs_vats"}, {"line_item_id", "ifrs_line_items"}}},
}

func TestCompatSQLiteSchema(t *testing.T) {
	for _, idType := range []string{"integer", "uuid"} {
		t.Run(idType, func(t *testing.T) {
			db, err := sql.Open("sqlite", ":memory:")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			stmts, err := CompatMigrations("sqlite", CompatOptions{UserTable: "host_users", UserIDType: idType})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = db.Exec("CREATE TABLE host_users (id PRIMARY KEY)"); err != nil {
				t.Fatal(err)
			}
			for _, s := range stmts {
				if _, err = db.Exec(s); err != nil {
					t.Fatalf("%s: %v", s, err)
				}
			}
			var count int
			if err = db.QueryRow("SELECT count(*) FROM sqlite_master WHERE type='table' AND name LIKE 'ifrs_%'").Scan(&count); err != nil || count != len(expectedCompat) {
				t.Fatalf("tables: %d, %v", count, err)
			}
			for _, table := range expectedCompat {
				t.Run(table.name, func(t *testing.T) {
					rows, err := db.Query("PRAGMA table_info('" + table.name + "')")
					if err != nil {
						t.Fatal(err)
					}
					var got []expectedColumn
					for rows.Next() {
						var cid, nn, pk int
						var name, typ string
						var def sql.NullString
						if err = rows.Scan(&cid, &name, &typ, &nn, &def, &pk); err != nil {
							t.Fatal(err)
						}
						if (name == "id") != (pk == 1) {
							t.Errorf("primary key for %s: %d", name, pk)
						}
						got = append(got, expectedColumn{name, typ, nn, def.String})
					}
					rows.Close()
					want := append([]expectedColumn(nil), table.columns...)
					for i := range want {
						if want[i].typ == "USER" {
							if idType == "uuid" {
								want[i].typ = "CHAR(36)"
							} else {
								want[i].typ = "INTEGER"
							}
						}
					}
					if !reflect.DeepEqual(got, want) {
						t.Errorf("columns\ngot  %#v\nwant %#v", got, want)
					}
					rows, err = db.Query("PRAGMA index_list('" + table.name + "')")
					if err != nil {
						t.Fatal(err)
					}
					if rows.Next() {
						t.Error("unexpected index or unique key")
					}
					rows.Close()
					rows, err = db.Query("PRAGMA foreign_key_list('" + table.name + "')")
					if err != nil {
						t.Fatal(err)
					}
					found := map[string]string{}
					for rows.Next() {
						var id, seq int
						var target, from, to, onUpdate, onDelete, match string
						if err = rows.Scan(&id, &seq, &target, &from, &to, &onUpdate, &onDelete, &match); err != nil {
							t.Fatal(err)
						}
						found[from] = target + "." + to + "/" + onUpdate + "/" + onDelete
					}
					rows.Close()
					expected := map[string]string{}
					for _, fk := range table.fks {
						expected[fk.col] = fk.table + ".id/NO ACTION/NO ACTION"
					}
					if !reflect.DeepEqual(found, expected) {
						t.Errorf("foreign keys: got %v want %v", found, expected)
					}
				})
			}
		})
	}
}

func TestCompatGoldenDDL(t *testing.T) {
	for _, dialect := range []string{"mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			got, err := CompatMigrations(dialect, CompatOptions{})
			if err != nil {
				t.Fatal(err)
			}
			text := strings.Join(got, ";\n\n") + ";\n"
			path := fmt.Sprintf("testdata/compat_%s.sql", dialect)
			if os.Getenv("UPDATE_COMPAT_GOLDEN") == "1" {
				if err = os.WriteFile(path, []byte(text), 0644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if text != string(want) {
				t.Errorf("DDL differs from %s", path)
			}
		})
	}
}
