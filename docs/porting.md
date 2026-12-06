# Porting Eloquent IFRS to Laravel Go

## References

Source reviewed on December 3, 2026:

- [Eloquent IFRS](https://github.com/ekmungai/eloquent-ifrs), pinned to commit [`378dc6d0c6d1ae4531f6e17920572268d16c64aa`](https://github.com/ekmungai/eloquent-ifrs/tree/378dc6d0c6d1ae4531f6e17920572268d16c64aa), October 30, 2026.
- Its [account model](https://github.com/ekmungai/eloquent-ifrs/blob/378dc6d0c6d1ae4531f6e17920572268d16c64aa/src/Models/Account.php), [reporting periods](https://github.com/ekmungai/eloquent-ifrs/blob/378dc6d0c6d1ae4531f6e17920572268d16c64aa/src/Models/ReportingPeriod.php), [journal entry](https://github.com/ekmungai/eloquent-ifrs/blob/378dc6d0c6d1ae4531f6e17920572268d16c64aa/src/Transactions/JournalEntry.php), and [worked-example tests](https://github.com/ekmungai/eloquent-ifrs/blob/378dc6d0c6d1ae4531f6e17920572268d16c64aa/tests/Feature/DocumentationExamplesTest.php).
- [Laravel Go package development](https://laravel.com/go/docs/packages), [models and transaction contexts](https://laravel.com/go/docs/models#models-in-transactions), and [migrations](https://laravel.com/go/docs/migrations).
- Implementation was checked against the downloaded `go.laravel.com v0.1.1` source and its bundled version-matched documentation. Go 1.27.4 was used locally.

## Design decisions

This package targets Laravel Go directly and implements `laravel.Package`. Laravel registers and runs its migrations, and its `db.Transaction` callback context carries all posting writes. There is no separate ORM or database pool hidden inside the package.

The PHP package relies on Eloquent models, traits, authentication state, scopes, and service providers. Go uses explicit entity-bound methods and returned errors. The accounting behavior is the compatibility target; PHP class signatures, database tables, and implicit authentication behavior are not preserved.

`Journal` represents a complete posting request. Every line explicitly selects its debit or credit side. Higher-level documents will compile into this representation, so tax, settlement, and FX workflows share one posting boundary. Untyped journals remain general journals. An optional transaction type and explicit main account ID enable upstream main and line account type checks; the main account must occur exactly once. These checks do not implement the higher-level documents, and the type is not persisted. Lines may attach entity-scoped VAT rates (`ifrs_vats`), recording calculated amounts in `ifrs_applied_vats` and posting VAT ledger rows to each VAT's Control account with `vat_id`, `folio_account_id`, and `line_entry_id` metadata. Exclusive, inclusive, and compound VAT calculation matches upstream `LineItem::applyVats()` with four-decimal-place half-up rounding at the storage boundary.

Money uses integer ten-thousandths. This matches the precision shown in upstream worked examples without reproducing floating-point calculations. Four-place precision is an initial design choice; quantities, broader rounding policies, and currency-specific precision need separate treatment before adding tax and FX calculation. Exchange rates use an eight-place scaled integer (`Rate`) stored as `BIGINT` in `ifrs_exchange_rates`, with effective date ranges (`valid_from`, nullable `valid_to`) and non-overlapping range enforcement per entity currency.

Categories are entity-scoped and their types must match assigned accounts. Integer IDs mirror the upstream eloquent-ifrs schema. The default balance sheet and income statement sections are exposed as account-type classification; configurable sections and reports are not implemented.

Every scoped operation carries an entity ID explicitly. Composite foreign keys protect relationships at the database boundary. Entity authorization belongs to the host application. Per-entity locking serializes library writes and period closing; it is a correctness-first baseline that needs benchmarking before supporting large workloads.

Only posted journals and entries are stored. Draft document editing, reversals, an adjustment workflow, attachments, actor metadata, and external accounting exports require additional design. No automatic FX conversion is performed during journal posting or reporting. Entity-scoped currencies and effective-dated exchange rates are stored in `ifrs_currencies` and `ifrs_exchange_rates` with composite `(entity_id, currency_id)` foreign keys; rate lookups return `1` for the entity's reporting currency and select the latest `valid_from <= date` within `valid_to`. Opening balances (`ifrs_balances`) are stored per entity, account, and reporting period in the entity's reporting currency, with guards rejecting negative amounts, invalid balance or transaction types, income-statement accounts, and balance dates after the period start; foreign-currency balances will be added with FX. All posted amounts remain in the entity's reporting currency.

The report validates individual entry sides and the final trial balance. This is a limited consistency check, not cryptographic tamper detection: balanced direct database changes may remain undetected.

## Milestones and acceptance criteria

1. **Ledger foundation (initial implementation).** Package registration, migrations, account types, reporting periods, atomic journals, exact arithmetic, duplicate rejection, entity constraints, and trial balance. Tests cover the Laravel integration, explicit tax splits from upstream examples, period boundaries, rollback, and concurrent duplicate requests. Test PostgreSQL/MySQL before claiming support beyond SQLite.
2. **Sales and purchases.** Port all ten transaction types and their allowed main/line account rules (account-type validation done). VAT model, applied VATs, exclusive/inclusive/compound calculation, and VAT ledger rows implemented; line-item quantities and document numbering remain. Translate upstream tests into fixtures with pinned expected entries and balances.
3. **Settlement.** Assignments, partial settlement, notes, outstanding balances, and aging schedules. Require duplicate-safe settlement under concurrent requests and tests for over-clearance and cross-entity/currency failures.
4. **Currency and period completion.** Rate precision separated from amount precision (started); reporting-currency opening balances and account opening/current/closing balance queries implemented; add foreign-currency balances, realized and unrealized FX, closing rates, adjusting status, and year-end closing. Test non-January fiscal years and closing/reopening rules against upstream examples.
5. **Financial reporting and audit.** Balance sheet, income statement, cash flow, schedules, statements, integrity verification, and import/export. Review each report's accounting rules and reconciliation properties before describing it as IFRS-compatible.
6. **Release readiness.** Complete the database matrix, migration upgrade tests, performance benchmarks, user documentation, and semantic versioning policy. Test real Laravel Go applications and publish a compatibility matrix for each supported framework release.

Each milestone should have independently reviewed accounting fixtures. The upstream PHP suite remains the reference for behavior; the few adapted assertions currently included do not establish complete equivalence.
