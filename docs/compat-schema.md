# Eloquent IFRS compatibility schema

This release provides a compatible schema description and DDL generator, `CompatMigrations`, derived from [eloquent-ifrs](https://github.com/ekmungai/eloquent-ifrs) (MIT). `CompatMigrations` returns raw `CREATE TABLE` SQL and is not wired into the native migrator. Read-only ledger hash-chain verification is available through `VerifyCompatLedgerChain`; posting, reports, and other runtime compatibility are planned future work. `CompatLedgerHash` implements the pure ledger hash; wiring it into posting is planned. The host owns the users table.

Ledger verification hashes the stored wall-clock strings for `posting_date` and `created_at`. Configure the database session and driver so they do not convert these values between timezones.

Set `CompatLedgerRow.Amount` to the exact plain decimal string from storage, for example `"-12.3400"`. The [upstream ledger](https://github.com/ekmungai/eloquent-ifrs/blob/f391c50d87e18dd713da2342aa683f748403b28a/src/Models/Ledger.php#L277-L300) casts that amount with `floatval` and lets PHP's `implode` format it using the host's `precision` setting. The compatibility hash reproduces PHP's binary64 rounding and decimal rendering with integer arithmetic for the hash bytes. It preserves the sign of decimal negative zero and uses PHP's scientific notation thresholds. Set `CompatHashOptions.Precision` to the host setting, with zero selecting the default of 14 and `-1` selecting the shortest round-trip format. PostgreSQL and MySQL verification read the stored decimal as text. SQLite verification starts from the value that SQLite stored under its numeric affinity, which can already have lost decimal precision or the sign of zero.

The user table name and user ID type are compatibility options: integer, bigint, or uuid. Upstream resolves the table from App\Models\User, falling back to users; its newly created users table uses unsigned bigint IDs. Recycled-object user_id and recyclable_id follow that ID type, with signedness shown below. The upstream table prefix defaults to ifrs_.

This is the effective schema after 26 upstream migrations in filename order. Types describe Laravel migration declarations; SQL representation and implicit foreign-key indexes vary by database. A dash means no explicit default. Nullable columns have an implicit NULL default where supported. Every table has primary key id; no additional unique keys or explicit indexes are declared. Foreign keys have no specified delete action (database default, normally NO ACTION or RESTRICT); MySQL may create supporting indexes automatically. No foreign key is implied by an ID name alone.

Account and category enum values are configured account keys; upstream defaults: NON_CURRENT_ASSET, CONTRA_ASSET, INVENTORY, BANK, CURRENT_ASSET, RECEIVABLE, NON_CURRENT_LIABILITY, CONTROL, CURRENT_LIABILITY, PAYABLE, RECONCILIATION, EQUITY, OPERATING_REVENUE, OPERATING_EXPENSE, NON_OPERATING_REVENUE, DIRECT_EXPENSE, OVERHEAD_EXPENSE, OTHER_EXPENSE.

## `ifrs_entities`

| Column | Type | Nullable | Default | Notes |
| --- | --- | --- | --- | --- |
| `id` | unsigned bigint | no | — | auto-increment primary key |
| `currency_id` | unsigned bigint | yes | — | — |
| `parent_id` | unsigned bigint | yes | — | — |
| `name` | varchar(300) | no | — | — |
| `multi_currency` | boolean | no | false | — |
| `mid_year_balances` | boolean | no | false | — |
| `year_start` | integer | no | 1 | — |
| `destroyed_at` | datetime(0) | yes | — | — |
| `locale` | varchar(20) | no | en_GB | first configured locale |
| `deleted_at` | timestamp(0) | yes | — | soft delete |
| `created_at` | timestamp(0) | yes | — | — |
| `updated_at` | timestamp(0) | yes | — | — |

Foreign keys: `parent_id` → `ifrs_entities.id`.
Indexes and unique keys: primary key id; no other explicit indexes or unique keys.

## `ifrs_currencies`

| Column | Type | Nullable | Default | Notes |
| --- | --- | --- | --- | --- |
| `id` | unsigned bigint | no | — | auto-increment primary key |
| `entity_id` | unsigned bigint | no | — | — |
| `name` | varchar(300) | no | — | — |
| `currency_code` | varchar(3) | no | — | — |
| `destroyed_at` | datetime(0) | yes | — | — |
| `deleted_at` | timestamp(0) | yes | — | soft delete |
| `created_at` | timestamp(0) | yes | — | — |
| `updated_at` | timestamp(0) | yes | — | — |

Foreign keys: `entity_id` → `ifrs_entities.id`.
Indexes and unique keys: primary key id; no other explicit indexes or unique keys.

## `ifrs_exchange_rates`

| Column | Type | Nullable | Default | Notes |
| --- | --- | --- | --- | --- |
| `id` | unsigned bigint | no | — | auto-increment primary key |
| `entity_id` | unsigned bigint | no | — | — |
| `currency_id` | unsigned bigint | no | — | — |
| `valid_from` | datetime(0) | no | — | — |
| `valid_to` | datetime(0) | yes | — | — |
| `rate` | decimal(13,4) | no | 1 | — |
| `destroyed_at` | datetime(0) | yes | — | — |
| `deleted_at` | timestamp(0) | yes | — | soft delete |
| `created_at` | timestamp(0) | yes | — | — |
| `updated_at` | timestamp(0) | yes | — | — |

Foreign keys: `entity_id` → `ifrs_entities.id`; `currency_id` → `ifrs_currencies.id`.
Indexes and unique keys: primary key id; no other explicit indexes or unique keys.

## `ifrs_reporting_periods`

| Column | Type | Nullable | Default | Notes |
| --- | --- | --- | --- | --- |
| `id` | unsigned bigint | no | — | auto-increment primary key |
| `entity_id` | unsigned bigint | no | — | — |
| `period_count` | integer | no | — | — |
| `calendar_year` | year | no | — | — |
| `destroyed_at` | datetime(0) | yes | — | — |
| `status` | enum(OPEN, CLOSED, ADJUSTING) | no | OPEN | — |
| `closing_date` | datetime(0) | yes | — | — |
| `deleted_at` | timestamp(0) | yes | — | soft delete |
| `created_at` | timestamp(0) | yes | — | — |
| `updated_at` | timestamp(0) | yes | — | — |

Foreign keys: `entity_id` → `ifrs_entities.id`.
Indexes and unique keys: primary key id; no other explicit indexes or unique keys.

## `ifrs_recycled_objects`

| Column | Type | Nullable | Default | Notes |
| --- | --- | --- | --- | --- |
| `id` | unsigned bigint | no | — | auto-increment primary key |
| `entity_id` | unsigned bigint | no | — | — |
| `user_id` | unsigned integer / unsigned bigint / uuid | no | — | — |
| `recyclable_id` | unsigned integer / signed bigint / uuid | no | — | — |
| `recyclable_type` | varchar(300) | no | — | — |
| `destroyed_at` | datetime(0) | yes | — | — |
| `deleted_at` | timestamp(0) | yes | — | soft delete |
| `created_at` | timestamp(0) | yes | — | — |
| `updated_at` | timestamp(0) | yes | — | — |

Foreign keys: `entity_id` → `ifrs_entities.id`; `user_id` → `<user table>.id`.
Indexes and unique keys: primary key id; no other explicit indexes or unique keys.

## `ifrs_categories`

| Column | Type | Nullable | Default | Notes |
| --- | --- | --- | --- | --- |
| `id` | unsigned bigint | no | — | auto-increment primary key |
| `entity_id` | unsigned bigint | no | — | — |
| `name` | varchar(300) | no | — | — |
| `destroyed_at` | datetime(0) | yes | — | — |
| `category_type` | enum (configured account keys) | no | — | — |
| `deleted_at` | timestamp(0) | yes | — | soft delete |
| `created_at` | timestamp(0) | yes | — | — |
| `updated_at` | timestamp(0) | yes | — | — |

Foreign keys: `entity_id` → `ifrs_entities.id`.
Indexes and unique keys: primary key id; no other explicit indexes or unique keys.

## `ifrs_accounts`

| Column | Type | Nullable | Default | Notes |
| --- | --- | --- | --- | --- |
| `id` | unsigned bigint | no | — | auto-increment primary key |
| `entity_id` | unsigned bigint | no | — | — |
| `category_id` | unsigned bigint | yes | — | — |
| `currency_id` | unsigned bigint | no | — | — |
| `code` | integer | no | — | — |
| `name` | varchar(255) | no | — | — |
| `description` | varchar(1000) | yes | — | — |
| `destroyed_at` | datetime(0) | yes | — | — |
| `account_type` | enum (configured account keys) | no | — | — |
| `deleted_at` | timestamp(0) | yes | — | soft delete |
| `created_at` | timestamp(0) | yes | — | — |
| `updated_at` | timestamp(0) | yes | — | — |

Foreign keys: `entity_id` → `ifrs_entities.id`; `category_id` → `ifrs_categories.id`; `currency_id` → `ifrs_currencies.id`.
Indexes and unique keys: primary key id; no other explicit indexes or unique keys.

## `ifrs_vats`

| Column | Type | Nullable | Default | Notes |
| --- | --- | --- | --- | --- |
| `id` | unsigned bigint | no | — | auto-increment primary key |
| `entity_id` | unsigned bigint | no | — | — |
| `account_id` | unsigned bigint | yes | — | — |
| `code` | varchar(1) | no | — | — |
| `name` | varchar(300) | no | — | — |
| `rate` | decimal(13,4) | no | — | — |
| `destroyed_at` | datetime(0) | yes | — | — |
| `deleted_at` | timestamp(0) | yes | — | soft delete |
| `created_at` | timestamp(0) | yes | — | — |
| `updated_at` | timestamp(0) | yes | — | — |

Foreign keys: `entity_id` → `ifrs_entities.id`; `account_id` → `ifrs_accounts.id`.
Indexes and unique keys: primary key id; no other explicit indexes or unique keys.

## `ifrs_balances`

| Column | Type | Nullable | Default | Notes |
| --- | --- | --- | --- | --- |
| `id` | unsigned bigint | no | — | auto-increment primary key |
| `entity_id` | unsigned bigint | no | — | — |
| `account_id` | unsigned bigint | no | — | — |
| `currency_id` | unsigned bigint | no | — | — |
| `exchange_rate_id` | unsigned bigint | no | — | — |
| `reporting_period_id` | unsigned bigint | no | — | — |
| `reference` | varchar(255) | yes | — | — |
| `transaction_date` | datetime(0) | no | — | — |
| `transaction_no` | varchar(255) | no | — | — |
| `balance` | decimal(13,4) | no | — | — |
| `destroyed_at` | datetime(0) | yes | — | — |
| `transaction_type` | enum(IN, BL, JN) | no | JN | — |
| `balance_type` | enum(D, C) | no | D | — |
| `deleted_at` | timestamp(0) | yes | — | soft delete |
| `created_at` | timestamp(0) | yes | — | — |
| `updated_at` | timestamp(0) | yes | — | — |

Foreign keys: `entity_id` → `ifrs_entities.id`; `currency_id` → `ifrs_currencies.id`; `exchange_rate_id` → `ifrs_exchange_rates.id`; `account_id` → `ifrs_accounts.id`; `reporting_period_id` → `ifrs_reporting_periods.id`.
Indexes and unique keys: primary key id; no other explicit indexes or unique keys.

## `ifrs_transactions`

| Column | Type | Nullable | Default | Notes |
| --- | --- | --- | --- | --- |
| `id` | unsigned bigint | no | — | auto-increment primary key |
| `entity_id` | unsigned bigint | no | — | — |
| `account_id` | unsigned bigint | no | — | — |
| `currency_id` | unsigned bigint | no | — | — |
| `exchange_rate_id` | unsigned bigint | no | — | — |
| `transaction_date` | datetime(0) | no | — | — |
| `reference` | varchar(255) | yes | — | — |
| `transaction_no` | varchar(255) | no | — | — |
| `narration` | varchar(1000) | no | — | — |
| `credited` | boolean | no | true | — |
| `destroyed_at` | datetime(0) | yes | — | — |
| `transaction_type` | enum(CS, IN, CN, RC, CP, BL, DN, PY, CE, JN) | no | — | — |
| `main_account_amount` | decimal(13,4) | no | 0 | — |
| `compound` | boolean | no | false | — |
| `attachment_id` | unsigned bigint | yes | — | polymorphic; no FK |
| `attachment_type` | varchar(255) | yes | — | polymorphic |
| `deleted_at` | timestamp(0) | yes | — | soft delete |
| `created_at` | timestamp(0) | yes | — | — |
| `updated_at` | timestamp(0) | yes | — | — |

Foreign keys: `entity_id` → `ifrs_entities.id`; `currency_id` → `ifrs_currencies.id`; `exchange_rate_id` → `ifrs_exchange_rates.id`; `account_id` → `ifrs_accounts.id`.
Indexes and unique keys: primary key id; no other explicit indexes or unique keys.

## `ifrs_assignments`

| Column | Type | Nullable | Default | Notes |
| --- | --- | --- | --- | --- |
| `id` | unsigned bigint | no | — | auto-increment primary key |
| `entity_id` | unsigned bigint | no | — | — |
| `transaction_id` | unsigned bigint | no | — | — |
| `forex_account_id` | unsigned bigint | yes | — | — |
| `assignment_date` | datetime(0) | no | — | — |
| `cleared_id` | unsigned bigint | no | — | — |
| `cleared_type` | varchar(300) | no | — | — |
| `amount` | decimal(13,4) | no | — | — |
| `deleted_at` | timestamp(0) | yes | — | soft delete |
| `created_at` | timestamp(0) | yes | — | — |
| `updated_at` | timestamp(0) | yes | — | — |

Foreign keys: `entity_id` → `ifrs_entities.id`; `transaction_id` → `ifrs_transactions.id`; `forex_account_id` → `ifrs_accounts.id`.
Indexes and unique keys: primary key id; no other explicit indexes or unique keys.

## `ifrs_line_items`

| Column | Type | Nullable | Default | Notes |
| --- | --- | --- | --- | --- |
| `id` | unsigned bigint | no | — | auto-increment primary key |
| `entity_id` | unsigned bigint | no | — | — |
| `account_id` | unsigned bigint | no | — | — |
| `transaction_id` | unsigned bigint | yes | — | — |
| `narration` | varchar(500) | yes | — | — |
| `amount` | decimal(13,4) | no | — | — |
| `quantity` | decimal(13,4) | no | 1 | — |
| `vat_inclusive` | boolean | no | false | — |
| `destroyed_at` | datetime(0) | yes | — | — |
| `credited` | boolean | no | false | — |
| `compound_vat` | boolean | no | false | — |
| `deleted_at` | timestamp(0) | yes | — | soft delete |
| `created_at` | timestamp(0) | yes | — | — |
| `updated_at` | timestamp(0) | yes | — | — |

Foreign keys: `entity_id` → `ifrs_entities.id`; `account_id` → `ifrs_accounts.id`; `transaction_id` → `ifrs_transactions.id`.
Indexes and unique keys: primary key id; no other explicit indexes or unique keys.

## `ifrs_ledgers`

| Column | Type | Nullable | Default | Notes |
| --- | --- | --- | --- | --- |
| `id` | unsigned bigint | no | — | auto-increment primary key |
| `entity_id` | unsigned bigint | no | — | — |
| `transaction_id` | unsigned bigint | no | — | — |
| `vat_id` | unsigned bigint | yes | — | — |
| `post_account` | unsigned bigint | no | — | — |
| `folio_account` | unsigned bigint | no | — | — |
| `line_item_id` | unsigned bigint | yes | — | — |
| `currency_id` | unsigned bigint | no | — | — |
| `posting_date` | datetime(0) | no | — | — |
| `amount` | decimal(13,4) | no | — | — |
| `hash` | varchar(500) | yes | — | ledger hash |
| `destroyed_at` | datetime(0) | yes | — | — |
| `entry_type` | enum(D, C) | no | — | — |
| `rate` | decimal(13,4) | no | 1 | — |
| `deleted_at` | timestamp(0) | yes | — | soft delete |
| `created_at` | timestamp(0) | yes | — | — |
| `updated_at` | timestamp(0) | yes | — | — |

Foreign keys: `entity_id` → `ifrs_entities.id`; `currency_id` → `ifrs_currencies.id`; `vat_id` → `ifrs_vats.id`; `transaction_id` → `ifrs_transactions.id`; `post_account` → `ifrs_accounts.id`; `folio_account` → `ifrs_accounts.id`; `line_item_id` → `ifrs_line_items.id`.
Indexes and unique keys: primary key id; no other explicit indexes or unique keys.

## `ifrs_closing_rates`

| Column | Type | Nullable | Default | Notes |
| --- | --- | --- | --- | --- |
| `id` | unsigned bigint | no | — | auto-increment primary key |
| `entity_id` | unsigned bigint | no | — | — |
| `reporting_period_id` | unsigned bigint | no | — | — |
| `exchange_rate_id` | unsigned bigint | no | — | — |
| `destroyed_at` | datetime(0) | yes | — | — |
| `deleted_at` | timestamp(0) | yes | — | soft delete |
| `created_at` | timestamp(0) | yes | — | — |
| `updated_at` | timestamp(0) | yes | — | — |

Foreign keys: `entity_id` → `ifrs_entities.id`; `reporting_period_id` → `ifrs_reporting_periods.id`; `exchange_rate_id` → `ifrs_exchange_rates.id`.
Indexes and unique keys: primary key id; no other explicit indexes or unique keys.

## `ifrs_closing_transactions`

| Column | Type | Nullable | Default | Notes |
| --- | --- | --- | --- | --- |
| `id` | unsigned bigint | no | — | auto-increment primary key |
| `entity_id` | unsigned bigint | no | — | — |
| `reporting_period_id` | unsigned bigint | no | — | — |
| `transaction_id` | unsigned bigint | no | — | — |
| `currency_id` | unsigned bigint | no | — | — |
| `destroyed_at` | datetime(0) | yes | — | — |
| `deleted_at` | timestamp(0) | yes | — | soft delete |
| `created_at` | timestamp(0) | yes | — | — |
| `updated_at` | timestamp(0) | yes | — | — |

Foreign keys: `entity_id` → `ifrs_entities.id`; `reporting_period_id` → `ifrs_reporting_periods.id`; `transaction_id` → `ifrs_transactions.id`; `currency_id` → `ifrs_currencies.id`.
Indexes and unique keys: primary key id; no other explicit indexes or unique keys.

## `ifrs_applied_vats`

| Column | Type | Nullable | Default | Notes |
| --- | --- | --- | --- | --- |
| `id` | unsigned bigint | no | — | auto-increment primary key |
| `vat_id` | unsigned bigint | no | — | — |
| `line_item_id` | unsigned bigint | no | — | — |
| `amount` | decimal(13,4) | no | — | — |
| `deleted_at` | timestamp(0) | yes | — | soft delete |
| `created_at` | timestamp(0) | yes | — | — |
| `updated_at` | timestamp(0) | yes | — | — |

Foreign keys: `vat_id` → `ifrs_vats.id`; `line_item_id` → `ifrs_line_items.id`.
Indexes and unique keys: primary key id; no other explicit indexes or unique keys.

## Migration trace

| Upstream migration | Change |
| --- | --- |
| `2014_10_12_000000_ifrs_create_or_update_users_table.php` | Create or update host users table (adds entity_id and destroyed_at when it exists). |
| `2020_01_09_200440_create_ifrs_entities_table.php` | Create entities. |
| `2020_01_09_212616_create_ifrs_currencies_table.php` | Create currencies. |
| `2020_01_10_182721_create_ifrs_exchange_rates_table.php` | Create exchange rates. |
| `2020_01_10_204541_create_ifrs_reporting_periods_table.php` | Create reporting periods. |
| `2020_01_10_213405_create_ifrs_recycled_objects_table.php` | Create recycled objects, adapting IDs to user ID type. |
| `2020_01_16_152746_create_ifrs_categories_table.php` | Create categories. |
| `2020_01_16_215416_create_ifrs_accounts_table.php` | Create accounts. |
| `2020_01_17_113024_create_ifrs_vats_table.php` | Create VAT rates. |
| `2020_01_21_202744_create_ifrs_balances_table.php` | Create balances with amount. |
| `2020_01_22_115407_create_ifrs_transactions_table.php` | Create transactions. |
| `2020_01_22_201904_create_ifrs_assignments_table.php` | Create assignments. |
| `2020_02_09_131007_create_ifrs_line_items_table.php` | Create line items with VAT foreign key. |
| `2020_02_09_131135_create_ifrs_ledgers_table.php` | Create ledgers with hash. |
| `2021_03_04_194118_add_entity_locale.php` | Add entity locale. |
| `2021_04_30_183324_rename_amount_column.php` | Rename balances.amount to balance. |
| `2021_04_30_200319_add_rate_column.php` | Add ledger rate. |
| `2021_06_04_155845_create_closing_rates_table.php` | Create closing rates. |
| `2021_06_11_202626_add_closing_rate_column.php` | Add reporting period closing_date. |
| `2021_06_12_211003_create_closing_transactions_table.php` | Create closing transactions. |
| `2021_08_25_191550_add_compound_transaction_columns.php` | Add transaction main_account_amount and compound. |
| `2021_08_25_192141_add_line_item_entry_column.php` | Add line item credited. |
| `2021_09_04_062254_create_applied_vats_table.php` | Create applied VATs. |
| `2021_09_04_064310_remove_vat_id_column.php` | Drop line item VAT foreign key and vat_id. |
| `2021_09_10_120836_add_compound_vat_column.php` | Add line item compound_vat. |
| `2024_13_02_180135_add_transaction_attachments_columns.php` | Add transaction attachment_id and attachment_type. |

## Planned: runtime compatibility

- Hash-chain integration with posting.
- Ordering.
- Soft deletes.
