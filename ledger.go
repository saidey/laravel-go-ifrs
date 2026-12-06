package ifrs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"go.laravel.com/db"
)

var currencyPattern = regexp.MustCompile(`^[A-Z]{3}$`)

// CreateEntity creates a set of books in a three-letter reporting currency.
// The application must authorize who may create and access each entity.
func CreateEntity(ctx context.Context, name, currency string) (Entity, error) {
	if !textValid(name, 200) || !currencyPattern.MatchString(currency) {
		return Entity{}, ErrInvalid
	}
	id, err := db.Table("ifrs_entities").InsertGetID(ctx, db.Values{"name": name, "currency": currency})
	if err != nil {
		return Entity{}, err
	}
	return Entity{ID: id, Name: name, Currency: currency}, nil
}

// Ledger scopes every operation to an explicitly selected entity. It is safe to
// share across goroutines. Requests must carry Laravel's application context
// (or a connection-bound context). Entity selection is not authorization.
type Ledger struct{ entityID int64 }

func ForEntity(entityID int64) *Ledger { return &Ledger{entityID: entityID} }

func (l *Ledger) scope(table string) *db.Query {
	return db.Table(table).WhereEq("entity_id", l.entityID).WhereNull("deleted_at")
}

// lock serializes all library mutations for this entity, including closing a
// period concurrently with a posting. SQLite uses its transaction write lock.
func (l *Ledger) lock(ctx context.Context) (Entity, error) {
	return l.lockEntity(ctx, false)
}

func (l *Ledger) lockEntity(ctx context.Context, includeDeleted bool) (Entity, error) {
	var entity Entity
	if l.entityID <= 0 {
		return entity, ErrNotFound
	}
	query := db.Table("ifrs_entities").WhereEq("id", l.entityID)
	if !includeDeleted {
		query = query.WhereNull("deleted_at")
	}
	err := query.LockForUpdate().FirstInto(ctx, &entity)
	if errors.Is(err, sql.ErrNoRows) {
		return entity, ErrNotFound
	}
	return entity, err
}

func (l *Ledger) CreateAccount(ctx context.Context, code, name string, kind AccountType) (Account, error) {
	if !textValid(code, 50) || !textValid(name, 200) || !kind.valid() {
		return Account{}, ErrInvalid
	}
	var account Account
	err := db.Transaction(ctx, func(tx context.Context) error {
		if _, err := l.lock(tx); err != nil {
			return err
		}
		id, err := db.Table("ifrs_accounts").InsertGetID(tx, db.Values{
			"entity_id": l.entityID, "code": code, "name": name, "type": string(kind),
		})
		if err != nil {
			return err
		}
		account = Account{ID: id, EntityID: l.entityID, Code: code, Name: name, Type: kind}
		return nil
	})
	if err != nil {
		return Account{}, err
	}
	return account, nil
}

// CreateCategory creates an entity-scoped account category.
func (l *Ledger) CreateCategory(ctx context.Context, name string, kind AccountType) (Category, error) {
	if !textValid(name, 200) || !kind.valid() {
		return Category{}, ErrInvalid
	}
	var category Category
	err := db.Transaction(ctx, func(tx context.Context) error {
		if _, err := l.lock(tx); err != nil {
			return err
		}
		id, err := db.Table("ifrs_categories").InsertGetID(tx, db.Values{"entity_id": l.entityID, "name": name, "type": string(kind)})
		if err != nil {
			return err
		}
		category = Category{ID: id, EntityID: l.entityID, Name: name, Type: kind}
		return nil
	})
	return category, err
}

// AssignCategory assigns a matching category; categoryID zero removes it.
func (l *Ledger) AssignCategory(ctx context.Context, accountID, categoryID int64) error {
	if accountID <= 0 || categoryID < 0 {
		return ErrInvalid
	}
	return db.Transaction(ctx, func(tx context.Context) error {
		if _, err := l.lock(tx); err != nil {
			return err
		}
		var account Account
		err := l.scope("ifrs_accounts").WhereEq("id", accountID).FirstInto(tx, &account)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		var value any
		if categoryID != 0 {
			var category Category
			err = l.scope("ifrs_categories").WhereEq("id", categoryID).FirstInto(tx, &category)
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			if err != nil {
				return err
			}
			if account.Type != category.Type {
				return ErrCategoryType
			}
			value = categoryID
		}
		_, err = l.scope("ifrs_accounts").WhereEq("id", accountID).Update(tx, db.Values{"category_id": value})
		return err
	})
}

// OpenPeriod creates a non-overlapping period [start,end), allowing any fiscal
// year start. Dates are calendar dates in YYYY-MM-DD, independent of timezone.
func (l *Ledger) OpenPeriod(ctx context.Context, start, end string) (Period, error) {
	if !dateValid(start) || !dateValid(end) || start >= end {
		return Period{}, ErrInvalid
	}
	var period Period
	err := db.Transaction(ctx, func(tx context.Context) error {
		if _, err := l.lock(tx); err != nil {
			return err
		}
		overlaps, err := l.scope("ifrs_periods").Where("start", "<", end).Where("end", ">", start).Exists(tx)
		if err != nil {
			return err
		}
		if overlaps {
			return ErrPeriodOverlap
		}
		id, err := db.Table("ifrs_periods").InsertGetID(tx, db.Values{
			"entity_id": l.entityID, "start": start, "end": end, "closed": false,
		})
		if err != nil {
			return err
		}
		period = Period{ID: id, EntityID: l.entityID, Start: start, End: end}
		return nil
	})
	if err != nil {
		return Period{}, err
	}
	return period, nil
}

// ClosePeriod prevents further postings. This initial implementation does not
// generate closing journals, carry forward balances, or support adjusting mode.
func (l *Ledger) ClosePeriod(ctx context.Context, periodID int64) error {
	return db.Transaction(ctx, func(tx context.Context) error {
		if _, err := l.lock(tx); err != nil {
			return err
		}
		count, err := l.scope("ifrs_periods").WhereEq("id", periodID).Update(tx, db.Values{"closed": true})
		if err != nil {
			return err
		}
		// MySQL may report zero changed rows when already closed.
		if count == 0 {
			exists, err := l.scope("ifrs_periods").WhereEq("id", periodID).Exists(tx)
			if err != nil {
				return err
			}
			if !exists {
				return ErrNotFound
			}
		}
		return nil
	})
}

func validateJournal(j Journal) error {
	if !textValid(j.Reference, 100) || !dateValid(j.Date) || !utf8.ValidString(j.Narration) || len(j.Lines) < 2 || j.CurrencyID < 0 || j.ExchangeRateID < 0 {
		return ErrInvalid
	}
	var debit, credit Amount
	for i, line := range j.Lines {
		if line.AccountID <= 0 || line.Debit < 0 || line.Credit < 0 || (line.Debit == 0) == (line.Credit == 0) {
			return fmt.Errorf("%w: line %d requires one positive debit or credit", ErrInvalid, i+1)
		}
		var err error
		debit, err = debit.Add(line.Debit)
		if err != nil {
			return err
		}
		credit, err = credit.Add(line.Credit)
		if err != nil {
			return err
		}
	}
	if debit != credit {
		return ErrUnbalanced
	}
	return nil
}

// Post validates and inserts a complete balanced journal and all its entries in
// one database transaction. No update/delete API is exposed for posted entries.
// A repeated reference returns ErrDuplicateReference without writing entries.
// When called inside an application transaction, the outer commit is authoritative.
func (l *Ledger) Post(ctx context.Context, journal Journal) (int64, error) {
	if err := validateJournal(journal); err != nil {
		return 0, err
	}
	var journalID int64
	err := db.Transaction(ctx, func(tx context.Context) error {
		entity, err := l.lock(tx)
		if err != nil {
			return err
		}
		duplicate, err := l.scope("ifrs_journals").WhereEq("reference", journal.Reference).Exists(tx)
		if err != nil {
			return err
		}
		if duplicate {
			return ErrDuplicateReference
		}
		var period Period
		err = l.scope("ifrs_periods").Where("start", "<=", journal.Date).Where("end", ">", journal.Date).FirstInto(tx, &period)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrPeriodMissing
		}
		if err != nil {
			return err
		}
		if period.Closed {
			return ErrPeriodClosed
		}
		if journal.Type == "" && journal.MainAccountID != 0 {
			return ErrInvalid
		}
		if journal.Type != "" && (!journal.Type.valid() || journal.MainAccountID <= 0) {
			return ErrInvalid
		}
		if journal.Type != "" {
			mainCount := 0
			for _, line := range journal.Lines {
				if line.AccountID == journal.MainAccountID {
					mainCount++
				}
			}
			if mainCount == 0 {
				return ErrMissingMainAccount
			}
			if mainCount > 1 {
				return ErrDuplicateMainAccount
			}
		}
		fx, err := l.resolveJournalFX(tx, entity, journal)
		if err != nil {
			return err
		}
		seen := make(map[int64]Account)
		for i, line := range journal.Lines {
			account, ok := seen[line.AccountID]
			if !ok {
				err := l.scope("ifrs_accounts").WhereEq("id", line.AccountID).FirstInto(tx, &account)
				if errors.Is(err, sql.ErrNoRows) {
					return fmt.Errorf("%w: account %d", ErrNotFound, line.AccountID)
				}
				if err != nil {
					return err
				}
				seen[line.AccountID] = account
			}
			if !fx.isReportingCurrency && account.Type.singleCurrency() {
				if account.CurrencyID == nil || *account.CurrencyID != *fx.currencyID {
					return fmt.Errorf("%w: account %d", ErrInvalidCurrency, line.AccountID)
				}
			}
			if journal.Type != "" {
				if line.AccountID == journal.MainAccountID {
					if !journal.Type.allowsMain(account.Type) {
						return fmt.Errorf("%w: line %d, allowed types: %s", ErrMainAccount, i+1, journal.Type.allowedTypes(true))
					}
				} else if !journal.Type.allowsLine(account.Type) {
					return fmt.Errorf("%w: line %d, allowed types: %s", ErrLineAccount, i+1, journal.Type.allowedTypes(false))
				}
			}
		}
		repDebits, repCredits, err := convertLines(journal.Lines, fx.rate)
		if err != nil {
			return err
		}
		var currencyValue, rateValue any
		if fx.currencyID != nil {
			currencyValue = *fx.currencyID
		}
		if fx.exchangeRateID != nil {
			rateValue = *fx.exchangeRateID
		}
		journalID, err = db.Table("ifrs_journals").InsertGetID(tx, db.Values{
			"entity_id": l.entityID, "period_id": period.ID, "currency_id": currencyValue,
			"exchange_rate_id": rateValue, "reference": journal.Reference,
			"date": journal.Date, "narration": journal.Narration,
		})
		if err != nil {
			return err
		}
		entries := make([]db.Values, len(journal.Lines))
		for i, line := range journal.Lines {
			entries[i] = db.Values{
				"entity_id":      l.entityID,
				"journal_id":     journalID,
				"account_id":     line.AccountID,
				"debit":          int64(repDebits[i]),
				"credit":         int64(repCredits[i]),
				"foreign_debit":  int64(line.Debit),
				"foreign_credit": int64(line.Credit),
			}
		}
		return db.Table("ifrs_entries").Insert(tx, entries...)
	})
	if err != nil {
		return 0, err
	}
	return journalID, nil
}

func textValid(s string, max int) bool {
	return utf8.ValidString(s) && strings.TrimSpace(s) != "" && utf8.RuneCountInString(s) <= max
}

func dateValid(s string) bool {
	if len(s) != 10 || s[:4] == "0000" {
		return false
	}
	t, err := time.Parse(time.DateOnly, s)
	return err == nil && t.Format(time.DateOnly) == s
}
