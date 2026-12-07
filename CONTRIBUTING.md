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

## Required repository settings

Maintainers must apply the [required repository settings](SECURITY.md#required-repository-settings) to `main` and validate the trusted secrets check before relying on it for merges.

## Release checklist

- Use synthetic data in fixtures, examples, and documentation. Check the outgoing commits for real names, business data, and credentials.
- Before every push, run `./scripts/scan-secrets.sh <remote-base-sha> <outgoing-head-sha>` against the exact outgoing range. Run `./scripts/scan-secrets.sh` against all reachable history before the first release. Resolve any findings before pushing. The scanner checks common secret patterns and suppresses matching content.
- Before every push to main, complete and record a security review of that same range and obtain merge approval.
- Confirm the secrets scan, Go tests, vet, formatting check, and database matrix are green in CI for the release commit.
- Update `CHANGELOG.md` with the release version and date, including any API or migration changes.
- Tag the reviewed release commit with the approved semantic version, for example `v0.1.0`, and publish release notes from the changelog.
