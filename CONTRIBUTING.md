# Contributing

Start with the scope and milestones in [docs/porting.md](docs/porting.md). Keep accounting rules explicit, preserve the attribution to Eloquent IFRS, and link any adapted test to its upstream source revision.

Use Go 1.27 or later and run:

```sh
gofmt -w .
go test ./...
go vet ./...
```

Tests should demonstrate accounting behavior and failure recovery: balanced entries, exact money, entity isolation, period boundaries, duplicate requests, and all-or-nothing writes. Add expected journal entries and report totals when implementing a new transaction or report.

Use a dedicated test database for `IFRS_TEST_DATABASE_URL`. The default SQLite tests create their own temporary databases. PostgreSQL and MySQL checks run in CI. Do not change an already-released migration; add a new migration for schema changes after the first release.

The package is in early development. Discuss substantial API or accounting behavior changes in a repository issue before implementing them.
