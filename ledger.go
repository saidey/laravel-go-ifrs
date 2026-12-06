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
	"go.laravel.com/schema"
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
	return Entity{ID: id, Name: name, Currency: currency, YearStart: 1}, nil
}

// Ledger scopes every operation to an explicitly selected entity. It is safe to
// share across goroutines. Requests must carry Laravel's application context
// (or a connection-bound context). Entity selection is not authorization.
type Ledger struct{ entityID int64 }

func ForEntity(entityID int64) *Ledger { return &Ledger{entityID: entityID} }

func (l *Ledger) scope(table string) *db.Query {
	query := db.Table(table).WhereEq("entity_id", l.entityID)
	switch table {
	case "ifrs_accounts", "ifrs_categories", "ifrs_periods", "ifrs_journals", "ifrs_entries", "ifrs_recycled_objects":
		return query.WhereNull("deleted_at")
	default:
		return query
	}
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
	query := db.Table("ifrs_entities").Select("id", "name", "currency").WhereEq("id", l.entityID)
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

// CreateVAT creates an entity-scoped VAT rate. Positive rates require a Control account.
func (l *Ledger) CreateVAT(ctx context.Context, code, name string, rate Amount, accountID int64) (VAT, error) {
	if !textValid(code, 50) || !textValid(name, 200) || rate < 0 || accountID < 0 {
		return VAT{}, ErrInvalid
	}
	if rate > 0 && accountID == 0 {
		return VAT{}, ErrMissingVATAccount
	}
	var vat VAT
	err := db.Transaction(ctx, func(tx context.Context) error {
		if _, err := l.lock(tx); err != nil {
			return err
		}
		var acctValue any
		var acctPtr *int64
		if rate > 0 {
			var account Account
			err := l.scope("ifrs_accounts").WhereEq("id", accountID).FirstInto(tx, &account)
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			if err != nil {
				return err
			}
			if account.Type != Control {
				return ErrVATAccountType
			}
			idCopy := accountID
			acctValue = accountID
			acctPtr = &idCopy
		}
		id, err := db.Table("ifrs_vats").InsertGetID(tx, db.Values{
			"entity_id":  l.entityID,
			"account_id": acctValue,
			"code":       code,
			"name":       name,
			"rate":       int64(rate),
		})
		if err != nil {
			return err
		}
		vat = VAT{ID: id, EntityID: l.entityID, Code: code, Name: name, Rate: rate, AccountID: acctPtr}
		return nil
	})
	if err != nil {
		return VAT{}, err
	}
	return vat, nil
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
		values := db.Values{
			"entity_id": l.entityID, "start": start, "end": end, "closed": false,
		}
		var periodCount int
		hasLifecycle, err := schema.HasColumn(tx, "ifrs_periods", "status")
		if err != nil {
			return err
		}
		if hasLifecycle {
			periodCount, err = l.nextPeriodCount(tx)
			if err != nil {
				return err
			}
			values["period_count"] = periodCount
			values["status"] = string(PeriodOpen)
		}
		id, err := db.Table("ifrs_periods").InsertGetID(tx, values)
		if err != nil {
			return err
		}
		period = Period{ID: id, EntityID: l.entityID, PeriodCount: periodCount, Start: start, End: end, Status: PeriodOpen}
		return nil
	})
	if err != nil {
		return Period{}, err
	}
	return period, nil
}

// ClosePeriod prevents further postings. Calling ClosePeriod on an already
// closed period is a no-op for backward compatibility; use TransitionPeriod
// for strict state-transition errors. This slice does not generate closing
// journals or carry forward balances.
func (l *Ledger) ClosePeriod(ctx context.Context, periodID int64) error {
	if periodID <= 0 {
		return ErrInvalid
	}
	return db.Transaction(ctx, func(tx context.Context) error {
		if _, err := l.lock(tx); err != nil {
			return err
		}
		var period Period
		err := l.scope("ifrs_periods").WhereEq("id", periodID).FirstInto(tx, &period)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if effectivePeriodStatus(period) == PeriodClosed {
			return nil
		}
		today := time.Now().UTC().Format(time.DateOnly)
		_, err = l.scope("ifrs_periods").WhereEq("id", periodID).Update(tx, db.Values{
			"status":       string(PeriodClosed),
			"closed":       true,
			"closing_date": today,
		})
		return err
	})
}

func validateJournal(j Journal) error {
	if !textValid(j.Reference, 100) || !dateValid(j.Date) || !utf8.ValidString(j.Narration) || len(j.Lines) < 2 || j.CurrencyID < 0 || j.ExchangeRateID < 0 {
		return ErrInvalid
	}
	var debit, credit Amount
	hasVAT := false
	for i, line := range j.Lines {
		if line.AccountID <= 0 || line.Debit < 0 || line.Credit < 0 || (line.Debit == 0) == (line.Credit == 0) {
			return fmt.Errorf("%w: line %d requires one positive debit or credit", ErrInvalid, i+1)
		}
		if len(line.VATIDs) == 0 {
			if line.VATInclusive || line.CompoundVAT {
				return fmt.Errorf("%w: line %d VAT flags require VAT IDs", ErrInvalid, i+1)
			}
		} else {
			hasVAT = true
			if line.VATInclusive && line.CompoundVAT {
				return fmt.Errorf("%w: line %d cannot combine VATInclusive and CompoundVAT", ErrInvalid, i+1)
			}
			if line.VATInclusive && len(line.VATIDs) > 1 {
				return fmt.Errorf("%w: line %d VATInclusive allows at most one VAT", ErrInvalid, i+1)
			}
			seenVAT := make(map[int64]bool, len(line.VATIDs))
			for _, vatID := range line.VATIDs {
				if vatID <= 0 || seenVAT[vatID] {
					return fmt.Errorf("%w: line %d invalid or duplicate VAT ID %d", ErrInvalid, i+1, vatID)
				}
				seenVAT[vatID] = true
			}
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
	if !hasVAT && debit != credit {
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
		status := effectivePeriodStatus(period)
		if status == PeriodClosed {
			return ErrPeriodClosed
		}
		if status == PeriodAdjusting && journal.Type != "" && journal.Type != JournalEntry {
			return ErrPeriodAdjusting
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
		seenVATs := make(map[int64]VAT)
		type lineVATPlan struct {
			vats       []VAT
			taxes      []Amount
			lineDebit  Amount
			lineCredit Amount
		}
		vatPlans := make([]lineVATPlan, len(journal.Lines))
		var totalDebit, totalCredit Amount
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
					if len(line.VATIDs) > 0 {
						return fmt.Errorf("%w: main account line %d cannot carry VAT", ErrInvalid, i+1)
					}
				} else if !journal.Type.allowsLine(account.Type) {
					return fmt.Errorf("%w: line %d, allowed types: %s", ErrLineAccount, i+1, journal.Type.allowedTypes(false))
				}
			}
			lineDebit, lineCredit := line.Debit, line.Credit
			if len(line.VATIDs) > 0 {
				if journal.Type != "" && !journal.Type.allowsVAT() {
					return ErrVATNotAllowed
				}
				vats := make([]VAT, len(line.VATIDs))
				for j, vatID := range line.VATIDs {
					vat, ok := seenVATs[vatID]
					if !ok {
						err := l.scope("ifrs_vats").WhereEq("id", vatID).FirstInto(tx, &vat)
						if errors.Is(err, sql.ErrNoRows) {
							return fmt.Errorf("%w: vat %d", ErrNotFound, vatID)
						}
						if err != nil {
							return err
						}
						seenVATs[vatID] = vat
					}
					vats[j] = vat
				}
				base := line.Debit + line.Credit
				taxes, err := CalculateLineVAT(base, vats, line.VATInclusive, line.CompoundVAT)
				if err != nil {
					return err
				}
				if line.VATInclusive {
					if line.Debit > 0 {
						lineDebit -= taxes[0]
					} else {
						lineCredit -= taxes[0]
					}
					if lineDebit == 0 && lineCredit == 0 {
						return fmt.Errorf("%w: inclusive VAT leaves no net amount on line %d", ErrInvalid, i+1)
					}
				}
				vatPlans[i] = lineVATPlan{vats: vats, taxes: taxes, lineDebit: lineDebit, lineCredit: lineCredit}
				for _, tax := range taxes {
					if line.Debit > 0 {
						totalDebit, err = totalDebit.Add(tax)
					} else {
						totalCredit, err = totalCredit.Add(tax)
					}
					if err != nil {
						return err
					}
				}
			}
			var err error
			totalDebit, err = totalDebit.Add(lineDebit)
			if err != nil {
				return err
			}
			totalCredit, err = totalCredit.Add(lineCredit)
			if err != nil {
				return err
			}
		}
		if totalDebit != totalCredit {
			return ErrUnbalanced
		}
		var allFXLines []Line
		lineEntryIdx := make([]int, len(journal.Lines))
		vatEntryIdx := make([][]int, len(journal.Lines))
		for i, line := range journal.Lines {
			plan := vatPlans[i]
			ld, lc := line.Debit, line.Credit
			if len(plan.vats) > 0 {
				ld, lc = plan.lineDebit, plan.lineCredit
			}
			lineEntryIdx[i] = len(allFXLines)
			allFXLines = append(allFXLines, Line{Debit: ld, Credit: lc})
			if len(plan.vats) > 0 {
				vatEntryIdx[i] = make([]int, len(plan.vats))
				for j, vat := range plan.vats {
					tax := plan.taxes[j]
					if tax == 0 || vat.AccountID == nil {
						vatEntryIdx[i][j] = -1
						continue
					}
					var vd, vc Amount
					if line.Debit > 0 {
						vd = tax
					} else {
						vc = tax
					}
					vatEntryIdx[i][j] = len(allFXLines)
					allFXLines = append(allFXLines, Line{Debit: vd, Credit: vc})
				}
			}
		}
		repDebits, repCredits, err := convertLines(allFXLines, fx.rate)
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
		values := db.Values{
			"entity_id": l.entityID, "period_id": period.ID, "currency_id": currencyValue,
			"exchange_rate_id": rateValue, "reference": journal.Reference,
			"date": journal.Date, "narration": journal.Narration,
		}
		if journal.Type != "" {
			values["type"] = string(journal.Type)
			values["main_account_id"] = journal.MainAccountID
		}
		journalID, err = db.Table("ifrs_journals").InsertGetID(tx, values)
		if err != nil {
			return err
		}
		var plainEntries, vatEntries, appliedVATs []db.Values
		for i, line := range journal.Lines {
			plan := vatPlans[i]
			lIdx := lineEntryIdx[i]
			if len(plan.vats) == 0 {
				plainEntries = append(plainEntries, db.Values{
					"entity_id": l.entityID, "journal_id": journalID, "account_id": line.AccountID,
					"debit": int64(repDebits[lIdx]), "credit": int64(repCredits[lIdx]),
					"foreign_debit": int64(allFXLines[lIdx].Debit), "foreign_credit": int64(allFXLines[lIdx].Credit),
				})
				continue
			}
			entryID, err := db.Table("ifrs_entries").InsertGetID(tx, db.Values{
				"entity_id": l.entityID, "journal_id": journalID, "account_id": line.AccountID,
				"debit": int64(repDebits[lIdx]), "credit": int64(repCredits[lIdx]),
				"foreign_debit": int64(allFXLines[lIdx].Debit), "foreign_credit": int64(allFXLines[lIdx].Credit),
			})
			if err != nil {
				return err
			}
			var folioAccount any
			if line.VATInclusive {
				folioAccount = line.AccountID
			} else if journal.MainAccountID > 0 {
				folioAccount = journal.MainAccountID
			}
			for j, vat := range plan.vats {
				tax := plan.taxes[j]
				appliedVATs = append(appliedVATs, db.Values{
					"entity_id": l.entityID, "entry_id": entryID,
					"vat_id": vat.ID, "amount": int64(tax),
				})
				vIdx := vatEntryIdx[i][j]
				if vIdx < 0 {
					continue
				}
				vatEntries = append(vatEntries, db.Values{
					"entity_id": l.entityID, "journal_id": journalID, "account_id": *vat.AccountID,
					"debit": int64(repDebits[vIdx]), "credit": int64(repCredits[vIdx]),
					"foreign_debit": int64(allFXLines[vIdx].Debit), "foreign_credit": int64(allFXLines[vIdx].Credit),
					"vat_id": vat.ID, "folio_account_id": folioAccount, "line_entry_id": entryID,
				})
			}
		}
		if len(plainEntries) > 0 {
			if err := db.Table("ifrs_entries").Insert(tx, plainEntries...); err != nil {
				return err
			}
		}
		if len(vatEntries) > 0 {
			if err := db.Table("ifrs_entries").Insert(tx, vatEntries...); err != nil {
				return err
			}
		}
		if len(appliedVATs) > 0 {
			if err := db.Table("ifrs_applied_vats").Insert(tx, appliedVATs...); err != nil {
				return err
			}
		}
		return nil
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
