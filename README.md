# laravel-go-ifrs

Double-entry accounting for [Laravel Go](https://laravel.com/go), inspired by [Eloquent IFRS](https://github.com/ekmungai/eloquent-ifrs).

**Early development.** This repository contains the first working ledger foundation of an independent Go port. Full Eloquent IFRS feature parity and IFRS financial statements are planned. The package does not yet provide IFRS-compliant reporting.

## Acknowledgments

Thank you to **Edward Mungai** and all contributors to **[ekmungai/eloquent-ifrs](https://github.com/ekmungai/eloquent-ifrs)** for creating and maintaining the original package. Its accounting model, documentation, and worked examples provide the foundation for this Go effort.

The original package is MIT licensed. We preserve Edward Mungai's copyright and the original license text in [LICENSE](LICENSE). Account type names and adapted example assertions credit the upstream project. This project is independently maintained and is not an official release of Laravel or Eloquent IFRS.

## Requirements

- Go 1.27 or later.
- Laravel Go `v0.1.1`, pinned in `go.mod` while its APIs evolve.
- A Laravel database connection. SQLite is used for local verification; PostgreSQL and MySQL integration checks are configured in CI.

## Install in Laravel Go

```sh
go get github.com/saidey/laravel-go-ifrs
```

Add the package to your existing `bootstrap/app.go` options:

```go
import (
    ifrs "github.com/saidey/laravel-go-ifrs"
    laravel "go.laravel.com"
)

func Options() laravel.Options {
    return laravel.Options{
        Packages: []laravel.Package{ifrs.New()},
        // Keep your application's other options and database drivers here.
    }
}
```

Run the application's migrations:

```sh
laravel migrate
```

The package registers ten `ifrs_` tables and leaves your users table alone. The schema is new and is **not compatible with an existing PHP Eloquent IFRS database**. Install it into a separate database when evaluating a migration from PHP.

## Post a journal

Pass a Laravel request or application context to every operation. This example assumes an existing entity and accounts; a complete runnable setup is in [examples/sales](examples/sales/main.go).

```go
ledger := ifrs.ForEntity(entity.ID)
value, err := ifrs.ParseAmount("100.00")
if err != nil {
    return err
}

journalID, err := ledger.Post(ctx, ifrs.Journal{
    Reference: "CS-0001",
    Date:      "2026-12-03",
    Narration: "Cash sale",
    Lines: []ifrs.Line{
        {AccountID: bank.ID, Debit: value},
        {AccountID: sales.ID, Credit: value},
    },
})
if err != nil {
    return err
}
_ = journalID

report, err := ledger.TrialBalance(ctx, "2026-12-03")
```

Create books with `CreateEntity(ctx, name, currency)`, then call `ledger.CreateAccount` and `ledger.OpenPeriod`. Periods use **[start, end)** boundaries: `2026-01-01` through `2027-01-01` covers all of 2026. Report cutoff dates are inclusive. Dates are calendar dates formatted as `YYYY-MM-DD`.

Amounts have exactly four decimal places and use scaled signed integers in storage. `ParseAmount` rejects excess precision instead of rounding. `Amount(1)` means `0.0001`; construct currency amounts from decimal strings. JSON amounts are strings such as `"100.0000"`. Arithmetic that exceeds the signed 64-bit range returns `ErrOverflow`.

To assign a category, call `CreateCategory` and `AssignCategory` on the entity ledger; pass category ID 0 to remove an assignment. The category type must match the account type. For transaction-specific account checks, set `Journal.Type` and `Journal.MainAccountID`. The main account must appear exactly once among the lines; remaining lines are checked as line accounts. Untyped journals retain general-journal behavior.

To apply VAT, create rates with `CreateVAT(ctx, code, name, rate, accountID)` (positive rates require a `Control` account; zero-rated VATs clear `account_id` to `nil`) and attach `VATIDs` to a `Line`. Exclusive lines post each non-zero VAT to its Control account; `VATInclusive` lines allow a single VAT and split the net line amount from the tax; `CompoundVAT` applies exclusive VATs sequentially on the running amount. Calculated amounts are recorded in `ifrs_applied_vats` and VAT entries carry `vat_id`, `folio_account_id`, and `line_entry_id`.

To record an opening balance for a balance-sheet account in a reporting period, call `ledger.CreateBalance`. Income-statement accounts, negative amounts, invalid balance or transaction types, and dates after the period start are rejected. Query `ledger.OpeningBalance(ctx, accountID, year)`, `ledger.CurrentBalance(ctx, accountID, from, to)`, and `ledger.ClosingBalance(ctx, accountID, date)` for signed net balances (debits positive, credits negative) in the entity's reporting currency; foreign-currency balances will be added with FX.

## Reporting periods

Entities default to a January fiscal year (`year_start = 1`); call `ledger.SetYearStart(ctx, month)` (`1..12`) to configure a different fiscal-year start month. Use `ledger.OpenFiscalYear(ctx, calendarYear)` to open a unique `(entity_id, calendar_year)` period with sequential `period_count`, or `ledger.OpenPeriod(ctx, start, end)` for custom non-overlapping `[start, end)` spans. `FiscalYear`, `FiscalPeriodStart`, and `FiscalPeriodEnd` compute fiscal-year boundaries for any date and `year_start` month, while `ledger.PeriodByYear` and `ledger.PeriodForDate` look up persisted periods.

Periods follow the `OPEN` → `ADJUSTING` → `CLOSED` lifecycle via `AdjustPeriod`, `ClosePeriod`, `ReopenPeriod`, and `TransitionPeriod`:

- `OPEN` allows all transaction types and untyped general journals.
- `ADJUSTING` allows only `JournalEntry` (`JN`) and untyped general journals, returning `ErrPeriodAdjusting` for other transaction types.
- `CLOSED` refuses all postings with `ErrPeriodClosed`.
- Invalid status transitions (such as `CLOSED` → `ADJUSTING`) return `ErrInvalidPeriodStatus`.

### Year-end FX translation

For a reporting period in `ADJUSTING` status, record a closing rate per foreign currency with `ledger.CreateClosingRate(ctx, periodID, exchangeRateID)` (duplicate rates for the same currency and period return `ErrDuplicateClosingRate`). Call `ledger.TranslateBalances(ctx, periodID, forexAccountID, accountID)` (pass `0` for `accountID` to translate all foreign-currency accounts) to compute `foreignBalance - localBalance` at the closing rate and post `JournalEntry` adjustments against an `EQUITY` forex account (`ErrInvalidForexAccount` otherwise). Missing closing rates return `ErrMissingClosingRate`, periods outside `ADJUSTING` return `ErrInvalidPeriodStatus`, and already-translated `(account, currency)` pairs recorded in `ifrs_closing_transactions` are skipped on re-run. Query recorded closing rates and closing transactions with `ledger.ClosingRates` and `ledger.ClosingTransactions`.

## Assignments and clearing

Posted typed transactions can be cleared in the entity's reporting currency or a shared foreign currency using `ledger.Assign`, `ledger.ClearedAmount`, and `ledger.Outstanding` (amounts are in the transaction's currency). Partial and full settlement are supported for `ClientInvoice` (cleared by `ClientReceipt`/`CreditNote`/`JournalEntry`) and `SupplierBill` (cleared by `SupplierPayment`/`DebitNote`/`JournalEntry`). `cleared_type` is currently limited to `ClearedTransaction` (`"transaction"`). When clearing and cleared transactions have different exchange rates, `ForexAccountID` is required and `Assign` posts the realized forex gain or loss journal in the reporting currency on `AssignmentRequest.Date`.

`ledger.AccountSchedule(ctx, accountID, asAt)` returns outstanding opening balances and clearable transactions (original, cleared, uncleared, and age in days, plus aggregate totals and average age) for a `Receivable` or `Payable` account in the reporting currency. `ledger.AgingSchedule(ctx, accountType, asAt, brackets)` buckets outstanding balances across all `Receivable` or `Payable` accounts using `DefaultAgingBrackets()` (or custom `[]AgingBracket` with strict `<` upper bounds).

## Exchange rates

`ParseRate` accepts positive decimal strings with up to eight fractional places. Rates serialize as strings with eight places. `Amount.MulRate` converts using exact arithmetic and rounds half-up away from zero to four places, returning `ErrOverflow` if the result is out of range.

Use `CreateCurrency` to register entity-scoped currencies (unique three-letter code per entity) and `CreateExchangeRate` to record non-overlapping effective date ranges (`valid_from` through optional `valid_to`, inclusive `YYYY-MM-DD` dates). `ExchangeRateForDate` returns `1.00000000` for the entity's reporting currency and otherwise selects the rate with the latest `valid_from <= date` within `valid_to`, returning `ErrExchangeRateMissing` if no rate covers that date.

`Journal.CurrencyID` and `Journal.ExchangeRateID` are optional. When omitted, `Post` uses the entity's reporting currency at rate `1.00000000`. When `CurrencyID` is provided without `ExchangeRateID`, `Post` resolves the effective rate for `Journal.Date`. When `ExchangeRateID` is provided, `Post` validates that it belongs to the same entity, matches `CurrencyID` (or infers `CurrencyID` when zero), and covers `Journal.Date`.

Each posted entry stores both its foreign-currency amounts (`foreign_debit`, `foreign_credit`) and its reporting-currency amounts (`debit`, `credit`). Foreign amounts are converted to four decimal places using `Amount.MulRate` (exact multiplication rounded half-up away from zero, matching Eloquent IFRS's `DECIMAL(13,4)` rounding); any multi-line rounding residual is absorbed by the largest line on the deficit side so the reporting-currency ledger stays balanced. `TrialBalance` reports net balances in the entity's reporting currency.

Single-currency account types (`Bank`) require their account currency (set with `SetAccountCurrency`, defaulting to the reporting currency) to match the transaction currency unless the transaction is in the reporting currency; mismatches return `ErrInvalidCurrency`.

## PHP-compatible ledger chain verification

`VerifyCompatLedgerChain` reports hash mismatches and missing ID ranges, but gaps do not cause an error. A predecessor read before the requested start is used without verification. Its report alone cannot detect a truncated tail or an empty ledger.

`VerifyCompatLedgerChainStrict` checks chain continuity from ID 1. It rejects gaps, an unverified leading predecessor, and rows whose recomputed legacy hash differs from the stored hash. Supply an independently recorded expected head hash, row count, or both from trusted storage with `CompatChainAnchor`. The verifier checks each supplied value against the scanned chain to detect truncation relative to that checkpoint. A count alone only checks the length of the chain.

Even with both anchors, strict verification cannot attest exact row values. The PHP-compatible format concatenates fields without delimiters and rounds decimal amounts through PHP's numeric conversion and formatting. Distinct rows can therefore produce identical serialized bytes and the same digest. Use a consistent read-only transaction when writers may be active, as described in the function documentation.

### Exact attestation

Exact row attestation would require a separate, versioned canonical checkpoint. Compute its digest over rows ordered by ID, with the ledger identity, row count, row IDs, and every attested field encoded with explicit types, lengths, and null markers. Encode the exact stored amounts without PHP rounding. Record the checkpoint independently in trusted storage and verify it against a consistent snapshot. A future implementation can store this checkpoint alongside the PHP-compatible chain.

## Implemented

- Laravel package registration and migrations.
- [Eloquent IFRS-compatible schema description and DDL generator](docs/compat-schema.md); runtime compatibility is planned.
- Independent entities, one reporting currency per entity, and all 18 upstream account type names.
- Entity-scoped currencies and non-overlapping effective-dated exchange rates with exact eight-place decimal storage, date lookup, and foreign-currency journal posting with dual-amount ledger entries and single-currency account enforcement.
- Explicit account codes, unique within each entity, and entity-scoped typed categories.
- Optional transaction-specific account checks and default statement section classification.
- Soft delete, restore, and destroy recycling with delete guards and `ifrs_recycled_objects` audit rows.
- Entity-scoped VAT rates (`ifrs_vats`), applied VAT records (`ifrs_applied_vats`), exclusive/inclusive/compound line VAT calculation, and VAT ledger rows.
- Assignments, partial/full settlement, `ClearedAmount`, and `Outstanding` in the reporting currency.
- Non-overlapping reporting periods, fiscal-year identity (`calendar_year`, `period_count`, entity `year_start`), `OPEN`/`ADJUSTING`/`CLOSED` lifecycle with reopen, and posting guards (`ErrPeriodAdjusting`, `ErrPeriodClosed`).
- Balanced general journals with multiple debit and credit lines.
- Atomic journal and entry persistence through Laravel's database transaction context.
- Entity-scoped references that reject duplicate posts with `ErrDuplicateReference`.
- Account ownership checks and composite foreign keys preventing cross-entity entries.
- A trial balance with exact net debit/credit totals, period opening balances, and date filtering.
- `IncomeStatement(ctx, from, to)` and `BalanceSheet(ctx, asAt)` in the entity's reporting currency with Eloquent IFRS section → category → account grouping, sign conventions, period opening balances (`ifrs_balances`), current result in equity, and soft-deleted history preserved.
- `AccountSchedule(ctx, accountID, asAt)` and `AgingSchedule(ctx, accountType, asAt, brackets)` for `Receivable` and `Payable` accounts in the reporting currency with SQL-aggregated assignment clearances, excluded cleared items, and configurable age brackets.

Entity selection is explicit: `ForEntity(id)` scopes queries; your application must authorize access to that entity before calling it. A repeated journal reference is rejected, even when the payload matches; fetch/replay semantics are not yet provided. Calls inside an application transaction join it, so the outer commit determines durability.

Posted entries have no public update/delete API. Database administrators can still change rows directly; upstream-style tamper detection, audit hashes, and repair commands are not implemented. Closing a period currently only blocks posting. It does not generate closing journals, carry forward opening balances, or enter an adjusting phase.

## Port roadmap

| Area | Status |
| --- | --- |
| General journal and trial balance | Initial implementation |
| Categories and statement section classification | Initial implementation |
| Recycling (soft delete, restore, destroy) | Initial implementation |
| Configurable account codes, richer account queries | Planned |
| Cash sales/purchases, invoices/bills, receipts/payments, notes, contra entries | Account-type validation only; document workflows planned |
| VAT calculation, inclusive/exclusive and compound VAT | Initial implementation (VAT model, applied VATs, calculation, ledger rows) |
| Assignments, partial settlement and aging | Initial implementation (`Assign`, `ClearedAmount`, `Outstanding`, `AccountSchedule`, `AgingSchedule` in reporting currency; realized FX planned) |
| Exchange rate precision, effective-dated rates, and FX posting | Initial implementation; revaluation and closing translation planned |
| Realized FX and closing translations | Planned |
| Opening balances and account balance queries | Initial implementation (reporting currency; foreign balances come with FX) |
| Reporting period status lifecycle (`OPEN`, `ADJUSTING`, `CLOSED`, reopen) | Initial implementation |
| Closing entries and year-end retained earnings | Planned |
| Balance sheet and income statement | Initial implementation (with period opening balances) |
| Cash flow, account statements/schedules | Planned |
| Ledger tamper detection, audit and repair workflows | Planned |
| PHP database import and migration tooling | Planned |

The [porting notes](docs/porting.md) record the upstream revision, architecture decisions, and proposed milestones. This initial report implementation reads the selected ledger history into memory and serializes operations per entity. Large-ledger performance work is still ahead; no throughput or scale claims are made.

## Develop

```sh
go mod download
go test ./...
go vet ./...
go run ./examples/sales
```

For optional PostgreSQL or MySQL tests, set `IFRS_TEST_DATABASE_URL` to a **dedicated test database** before running the tests. Tests create tables and example entities in that database. Without it, every test uses a temporary SQLite database. CI also runs the race detector. The adapted upstream examples check expected balances; they do not execute the PHP test suite or establish full parity.

## License

[MIT](LICENSE), with the original Eloquent IFRS attribution preserved.

## Upgrading

The account category, FX posting, VAT, and reporting period lifecycle releases add fields to the exported `Entity`, `Period`, `Account`, `Journal`, and `Line` structs (`Entity.YearStart`, `Period.CalendarYear`, `Period.PeriodCount`, `Period.Status`, `Period.ClosingDate`, `Account.CategoryID`, `Account.CurrencyID`, `Journal.Type`, `Journal.MainAccountID`, `Journal.CurrencyID`, `Journal.ExchangeRateID`, `Line.VATIDs`, `Line.VATInclusive`, `Line.CompoundVAT`). Update callers to use keyed struct literals (for example, `Account{Code: "1000"}`, `Line{AccountID: bank.ID, Debit: value}`, and `Journal{Reference: "sale"}`) before upgrading. This avoids dependence on field order and makes future additions easier to accommodate.

### Reporting period lifecycle (`2026_12_06_000008_reporting_period_lifecycle`)

The retryable migration `2026_12_06_000008_reporting_period_lifecycle` adds `year_start` to `ifrs_entities` and `calendar_year`, `period_count`, `status`, and `closing_date` to `ifrs_periods`, backfills `status = 'CLOSED'` for existing closed periods, and enforces `UNIQUE(entity_id, calendar_year)` when `calendar_year` is set.

Backward compatibility with the earlier date-span closed lock is preserved: `OpenPeriod(ctx, start, end)` continues to create custom `[start, end)` spans with `calendar_year = NULL`, and `ClosePeriod(ctx, periodID)` remains idempotent when called on an already-closed period (use `TransitionPeriod` for strict state-transition errors).

### Rolling back account categories

The migrator has no rollback callback. Back up the database and stop writers before a deliberate rollback. Export both all category definitions (including `id`, `entity_id`, `name`, `type`, and any other columns) and account-to-category assignments before rollback; both are lost during the rollback. Remove the accounts composite foreign key on `(entity_id, category_id)`, then its index, then the `category_id` column. Drop `ifrs_categories` after removing the foreign key, and delete the `2026_12_06_000002_create_categories` record from the migration table so the upgrade can run again. Use your database's schema tools; SQLite requires rebuilding `ifrs_accounts` while preserving its remaining columns, indexes, foreign keys, and data. Check foreign key integrity after the rebuild. After re-upgrading, restore category definitions first with their original IDs, or maintain an explicit old-to-new ID map; then restore account-to-category assignments using those IDs and check foreign key integrity again.

### Upgrading

Entity, Category, Account, and Period now include DeletedAt. Use keyed struct literals when constructing these types. Recycled objects have an optional user ID without a foreign key because the library does not own a users table. Financial reports include deleted records.
