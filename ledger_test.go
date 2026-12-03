package ifrs_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	ifrs "github.com/saidey/laravel-go-ifrs"
	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/db/mysql"
	"go.laravel.com/db/postgres"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
)

func database(t testing.TB, sqliteOnly bool) context.Context {
	t.Helper()
	url := os.Getenv("IFRS_TEST_DATABASE_URL")
	if url == "" || sqliteOnly {
		url = "sqlite:" + filepath.ToSlash(filepath.Join(t.TempDir(), "ledger.sqlite"))
	}
	conn, err := db.Open(db.Config{URL: url}, sqlite.Driver, postgres.Driver, mysql.Driver)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	ctx := conn.Context(context.Background())
	if _, err := (db.Migrator{DB: conn, Migrations: ifrs.Migrations()}).Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	return ctx
}

type books struct {
	ctx           context.Context
	entity        ifrs.Entity
	ledger        *ifrs.Ledger
	bank, revenue ifrs.Account
	period        ifrs.Period
}

func setup(t testing.TB, ctx context.Context) books {
	t.Helper()
	entity, err := ifrs.CreateEntity(ctx, "Example Company", "USD")
	if err != nil {
		t.Fatal(err)
	}
	l := ifrs.ForEntity(entity.ID)
	bank, err := l.CreateAccount(ctx, "1000", "Bank", ifrs.Bank)
	if err != nil {
		t.Fatal(err)
	}
	revenue, err := l.CreateAccount(ctx, "4000", "Sales", ifrs.OperatingRevenue)
	if err != nil {
		t.Fatal(err)
	}
	period, err := l.OpenPeriod(ctx, "2026-01-01", "2027-01-01")
	if err != nil {
		t.Fatal(err)
	}
	return books{ctx, entity, l, bank, revenue, period}
}

func (b books) sale(t testing.TB, ref string) ifrs.Journal {
	return ifrs.Journal{Reference: ref, Date: "2026-12-03", Narration: "Cash sale",
		Lines: []ifrs.Line{{AccountID: b.bank.ID, Debit: amount(t, "100")}, {AccountID: b.revenue.ID, Credit: amount(t, "100")}}}
}

func count(t testing.TB, ctx context.Context, table string, entityID int64) int {
	t.Helper()
	n, err := db.Table(table).WhereEq("entity_id", entityID).Count(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestLaravelPackageRegistersMigrations(t *testing.T) {
	client := laraveltest.New(t, laravel.Options{
		Drivers: []db.Driver{sqlite.Driver}, Packages: []laravel.Package{ifrs.New()},
	}, laraveltest.Env(map[string]string{"DATABASE_URL": "sqlite::memory:"}), laraveltest.RefreshDatabase)
	b := setup(t, client.Context())
	if _, err := b.ledger.Post(b.ctx, b.sale(t, "registered")); err != nil {
		t.Fatal(err)
	}
	if count(t, b.ctx, "ifrs_entries", b.entity.ID) != 2 {
		t.Fatal("package migrations not usable")
	}
}

// Expected balances are adapted from upstream DocumentationExamplesTest:
// CashSaleWithDiscount and CreditSale (VAT split), at the pinned upstream commit.
func TestUpstreamSalesExamples(t *testing.T) {
	b := setup(t, database(t, false))
	vat, err := b.ledger.CreateAccount(b.ctx, "2100", "Sales VAT", ifrs.Control)
	if err != nil {
		t.Fatal(err)
	}
	discount, err := b.ledger.CreateAccount(b.ctx, "5000", "Discounts allowed", ifrs.OtherExpense)
	if err != nil {
		t.Fatal(err)
	}
	journal := b.sale(t, "cash-sale-vat")
	journal.Lines[0].Debit = amount(t, "120")
	journal.Lines = append(journal.Lines, ifrs.Line{AccountID: vat.ID, Credit: amount(t, "20")})
	if _, err := b.ledger.Post(b.ctx, journal); err != nil {
		t.Fatal(err)
	}
	_, err = b.ledger.Post(b.ctx, ifrs.Journal{Reference: "discount", Date: journal.Date, Lines: []ifrs.Line{
		{AccountID: discount.ID, Debit: amount(t, "10")}, {AccountID: b.bank.ID, Credit: amount(t, "10")},
	}})
	if err != nil {
		t.Fatal(err)
	}
	report, err := b.ledger.TrialBalance(b.ctx, journal.Date)
	if err != nil {
		t.Fatal(err)
	}
	expect := map[int64][2]ifrs.Amount{
		b.bank.ID: {amount(t, "110"), 0}, b.revenue.ID: {0, amount(t, "100")},
		vat.ID: {0, amount(t, "20")}, discount.ID: {amount(t, "10"), 0},
	}
	for _, row := range report.Rows {
		if [2]ifrs.Amount{row.Debit, row.Credit} != expect[row.Account.ID] {
			t.Fatalf("bad row: %+v", row)
		}
	}
	if report.TotalDebit != amount(t, "120") || report.TotalCredit != amount(t, "120") {
		t.Fatalf("bad totals: %+v", report)
	}

	credit := setup(t, b.ctx)
	control, err := credit.ledger.CreateAccount(b.ctx, "2100", "VAT", ifrs.Control)
	if err != nil {
		t.Fatal(err)
	}
	receivable, err := credit.ledger.CreateAccount(b.ctx, "1100", "Client", ifrs.Receivable)
	if err != nil {
		t.Fatal(err)
	}
	_, err = credit.ledger.Post(b.ctx, ifrs.Journal{Reference: "invoice", Date: journal.Date, Lines: []ifrs.Line{
		{AccountID: receivable.ID, Debit: amount(t, "100")}, {AccountID: credit.revenue.ID, Credit: amount(t, "83.3333")},
		{AccountID: control.ID, Credit: amount(t, "16.6667")},
	}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = credit.ledger.Post(b.ctx, ifrs.Journal{Reference: "receipt", Date: journal.Date, Lines: []ifrs.Line{
		{AccountID: credit.bank.ID, Debit: amount(t, "100")}, {AccountID: receivable.ID, Credit: amount(t, "100")},
	}})
	if err != nil {
		t.Fatal(err)
	}
	report, err = credit.ledger.TrialBalance(b.ctx, journal.Date)
	if err != nil {
		t.Fatal(err)
	}
	expect = map[int64][2]ifrs.Amount{credit.bank.ID: {amount(t, "100"), 0}, credit.revenue.ID: {0, amount(t, "83.3333")}, control.ID: {0, amount(t, "16.6667")}, receivable.ID: {0, 0}}
	for _, row := range report.Rows {
		if [2]ifrs.Amount{row.Debit, row.Credit} != expect[row.Account.ID] {
			t.Fatalf("bad credit sale row: %+v", row)
		}
	}
}

func TestRejectedPostsLeaveNoJournalOrEntries(t *testing.T) {
	b := setup(t, database(t, false))
	other := setup(t, b.ctx)
	cases := []struct {
		name   string
		change func(*ifrs.Journal)
		want   error
	}{
		{"unbalanced", func(j *ifrs.Journal) { j.Lines[1].Credit-- }, ifrs.ErrUnbalanced},
		{"both sides", func(j *ifrs.Journal) { j.Lines[0].Credit = 1 }, ifrs.ErrInvalid},
		{"zero line", func(j *ifrs.Journal) { j.Lines[0].Debit = 0 }, ifrs.ErrInvalid},
		{"negative", func(j *ifrs.Journal) { j.Lines[0].Debit = -1 }, ifrs.ErrInvalid},
		{"foreign account", func(j *ifrs.Journal) { j.Lines[1].AccountID = other.revenue.ID }, ifrs.ErrNotFound},
		{"missing account", func(j *ifrs.Journal) { j.Lines[1].AccountID = 9223372036854775807 }, ifrs.ErrNotFound},
		{"missing period", func(j *ifrs.Journal) { j.Date = "2027-01-01" }, ifrs.ErrPeriodMissing},
		{"invalid date", func(j *ifrs.Journal) { j.Date = "2026-02-30" }, ifrs.ErrInvalid},
		{"blank reference", func(j *ifrs.Journal) { j.Reference = " " }, ifrs.ErrInvalid},
		{"overflow", func(j *ifrs.Journal) {
			j.Lines[0].Debit = 9223372036854775807
			j.Lines = append(j.Lines, ifrs.Line{AccountID: b.bank.ID, Debit: 1})
		}, ifrs.ErrOverflow},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			j := b.sale(t, tc.name)
			tc.change(&j)
			if _, err := b.ledger.Post(b.ctx, j); !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
			if count(t, b.ctx, "ifrs_journals", b.entity.ID) != 0 || count(t, b.ctx, "ifrs_entries", b.entity.ID) != 0 {
				t.Fatal("partial write")
			}
		})
	}
}

func TestPeriodsAndDateCutoff(t *testing.T) {
	b := setup(t, database(t, false))
	if _, err := b.ledger.OpenPeriod(b.ctx, "2026-06-01", "2027-06-01"); !errors.Is(err, ifrs.ErrPeriodOverlap) {
		t.Fatal(err)
	}
	if _, err := b.ledger.OpenPeriod(b.ctx, "2027-01-01", "2028-01-01"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ledger.Post(b.ctx, b.sale(t, "sale")); err != nil {
		t.Fatal(err)
	}
	earlier, err := b.ledger.TrialBalance(b.ctx, "2026-12-02")
	if err != nil || earlier.TotalDebit != 0 {
		t.Fatalf("date cutoff: %+v, %v", earlier, err)
	}
	if err := b.ledger.ClosePeriod(b.ctx, b.period.ID); err != nil {
		t.Fatal(err)
	}
	if err := b.ledger.ClosePeriod(b.ctx, b.period.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ledger.Post(b.ctx, b.sale(t, "closed")); !errors.Is(err, ifrs.ErrPeriodClosed) {
		t.Fatal(err)
	}
	other := setup(t, b.ctx)
	if err := other.ledger.ClosePeriod(b.ctx, b.period.ID); !errors.Is(err, ifrs.ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := other.ledger.Post(b.ctx, other.sale(t, "sale")); err != nil {
		t.Fatal("references should be scoped", err)
	}
	if _, err := ifrs.ForEntity(-1).TrialBalance(b.ctx, "2026-12-03"); !errors.Is(err, ifrs.ErrNotFound) {
		t.Fatal(err)
	}
}

func TestConcurrentDuplicatePosting(t *testing.T) {
	b := setup(t, database(t, false))
	j := b.sale(t, "duplicate")
	errs := make(chan error, 8)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { _, err := b.ledger.Post(b.ctx, j); errs <- err })
	}
	wg.Wait()
	close(errs)
	success, duplicate := 0, 0
	for err := range errs {
		switch {
		case err == nil:
			success++
		case errors.Is(err, ifrs.ErrDuplicateReference):
			duplicate++
		default:
			t.Fatal(err)
		}
	}
	if success != 1 || duplicate != 7 || count(t, b.ctx, "ifrs_entries", b.entity.ID) != 2 {
		t.Fatalf("success=%d duplicate=%d", success, duplicate)
	}
}

func TestDatabaseFailureRollsBackWholePosting(t *testing.T) {
	b := setup(t, database(t, true))
	// Reject the second line at the database layer, after the journal insert.
	_, err := db.From(b.ctx).ExecContext(b.ctx, fmt.Sprintf(`CREATE TRIGGER reject_credit BEFORE INSERT ON ifrs_entries WHEN NEW.account_id = %d BEGIN SELECT RAISE(ABORT, 'test failure'); END`, b.revenue.ID))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.ledger.Post(b.ctx, b.sale(t, "rollback")); err == nil {
		t.Fatal("expected database failure")
	}
	if count(t, b.ctx, "ifrs_journals", b.entity.ID) != 0 || count(t, b.ctx, "ifrs_entries", b.entity.ID) != 0 {
		t.Fatal("posting was not rolled back")
	}
}

func TestPostingJoinsApplicationTransaction(t *testing.T) {
	b := setup(t, database(t, false))
	stop := errors.New("application rollback")
	err := db.Transaction(b.ctx, func(tx context.Context) error {
		if _, err := b.ledger.Post(tx, b.sale(t, "outer")); err != nil {
			return err
		}
		return stop
	})
	if !errors.Is(err, stop) {
		t.Fatal(err)
	}
	if count(t, b.ctx, "ifrs_journals", b.entity.ID) != 0 || count(t, b.ctx, "ifrs_entries", b.entity.ID) != 0 {
		t.Fatal("escaped outer transaction")
	}
}

func TestForeignKeysPreventCrossEntityEntries(t *testing.T) {
	b := setup(t, database(t, false))
	other := setup(t, b.ctx)
	id, err := b.ledger.Post(b.ctx, b.sale(t, "valid"))
	if err != nil {
		t.Fatal(err)
	}
	err = db.Table("ifrs_entries").Insert(b.ctx, db.Values{"entity_id": b.entity.ID, "journal_id": id, "account_id": other.bank.ID, "debit": 1, "credit": 0})
	if db.FailureOf(err) != db.ForeignKeyViolation {
		t.Fatalf("expected FK rejection: %v", err)
	}
}
