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

## Required secrets check

The repository owner must configure branch protection for the default branch to require the GitHub Actions check `trusted-secrets-scan` before merging. Require pull request reviews, restrict bypasses, and protect changes to the trusted workflow and scanner with owner review. The pull request scan runs the workflow and scanner from the target base commit and reads the proposed commits only as Git objects. On its first rollout, merge the trusted workflow to the protected base before relying on the check. Verify the required check runs and blocks a fork pull request containing a synthetic test secret. If a merge queue is enabled, configure and verify an equivalent required scan for merge groups before using it.

## Release checklist

- Use synthetic data in fixtures, examples, and documentation. Check the outgoing commits for real names, business data, and credentials.
- Before every push, run `./scripts/scan-secrets.sh <remote-base-sha> <outgoing-head-sha>` against the exact outgoing range. Run `./scripts/scan-secrets.sh` against all reachable history before the first release. Resolve any findings before pushing. The scanner checks common secret patterns and suppresses matching content.
- Before every push to main, complete and record a security review of that same range and obtain merge approval.
- Confirm the secrets scan, Go tests, vet, formatting check, and database matrix are green in CI for the release commit.
- Update `CHANGELOG.md` with the release version and date, including any API or migration changes.
- Tag the reviewed release commit with the approved semantic version, for example `v0.1.0`, and publish release notes from the changelog.
