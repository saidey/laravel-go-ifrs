package ifrs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"go.laravel.com/db"
)

const reportingCurrencyRate Rate = 100000000

// CreateCurrency creates an entity-scoped currency with a unique three-letter code.
func (l *Ledger) CreateCurrency(ctx context.Context, code, name string) (Currency, error) {
	if !currencyPattern.MatchString(code) || !textValid(name, 200) {
		return Currency{}, ErrInvalid
	}
	var currency Currency
	err := db.Transaction(ctx, func(tx context.Context) error {
		if _, err := l.lock(tx); err != nil {
			return err
		}
		duplicate, err := l.scope("ifrs_currencies").WhereEq("code", code).Exists(tx)
		if err != nil {
			return err
		}
		if duplicate {
			return ErrDuplicateCurrency
		}
		id, err := db.Table("ifrs_currencies").InsertGetID(tx, db.Values{
			"entity_id": l.entityID,
			"code":      code,
			"name":      name,
		})
		if err != nil {
			return err
		}
		currency = Currency{ID: id, EntityID: l.entityID, Code: code, Name: name}
		return nil
	})
	if err != nil {
		return Currency{}, err
	}
	return currency, nil
}

// CreateExchangeRate records an effective-dated exchange rate for an entity currency.
// ValidFrom and ValidTo are inclusive YYYY-MM-DD calendar dates; pass an empty ValidTo
// for an open-ended rate. Overlapping effective date ranges are rejected.
func (l *Ledger) CreateExchangeRate(ctx context.Context, currencyID int64, validFrom, validTo string, rate Rate) (ExchangeRate, error) {
	if currencyID <= 0 || !dateValid(validFrom) {
		return ExchangeRate{}, ErrInvalid
	}
	if validTo != "" && (!dateValid(validTo) || validTo < validFrom) {
		return ExchangeRate{}, ErrInvalid
	}
	if rate <= 0 {
		return ExchangeRate{}, ErrInvalidRate
	}
	var created ExchangeRate
	err := db.Transaction(ctx, func(tx context.Context) error {
		if _, err := l.lock(tx); err != nil {
			return err
		}
		exists, err := l.scope("ifrs_currencies").WhereEq("id", currencyID).Exists(tx)
		if err != nil {
			return err
		}
		if !exists {
			return ErrNotFound
		}
		overlapQuery := l.scope("ifrs_exchange_rates").
			WhereEq("currency_id", currencyID).
			WhereGroup(func(q *db.Query) *db.Query {
				return q.WhereNull("valid_to").OrWhereGe("valid_to", validFrom)
			})
		if validTo != "" {
			overlapQuery = overlapQuery.Where("valid_from", "<=", validTo)
		}
		overlaps, err := overlapQuery.Exists(tx)
		if err != nil {
			return err
		}
		if overlaps {
			return ErrExchangeRateOverlap
		}
		var validToValue any
		var validToPtr *string
		if validTo != "" {
			v := validTo
			validToValue = v
			validToPtr = &v
		}
		id, err := db.Table("ifrs_exchange_rates").InsertGetID(tx, db.Values{
			"entity_id":   l.entityID,
			"currency_id": currencyID,
			"valid_from":  validFrom,
			"valid_to":    validToValue,
			"rate":        int64(rate),
		})
		if err != nil {
			return err
		}
		created = ExchangeRate{
			ID:         id,
			EntityID:   l.entityID,
			CurrencyID: currencyID,
			ValidFrom:  validFrom,
			ValidTo:    validToPtr,
			Rate:       rate,
		}
		return nil
	})
	if err != nil {
		return ExchangeRate{}, err
	}
	return created, nil
}

// ExchangeRateForDate returns the effective exchange rate on date for currencyID.
// The entity's reporting currency always has rate 1. Otherwise it selects the rate
// with the latest valid_from <= date whose valid_to is NULL or >= date.
func (l *Ledger) ExchangeRateForDate(ctx context.Context, currencyID int64, date string) (Rate, error) {
	if currencyID <= 0 || !dateValid(date) {
		return 0, ErrInvalid
	}
	var rate Rate
	err := db.Transaction(ctx, func(tx context.Context) error {
		entity, err := l.lock(tx)
		if err != nil {
			return err
		}
		var currency Currency
		err = l.scope("ifrs_currencies").WhereEq("id", currencyID).FirstInto(tx, &currency)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if currency.Code == entity.Currency {
			rate = reportingCurrencyRate
			return nil
		}
		row, err := l.lookupRateForDate(tx, currencyID, date)
		if err != nil {
			return err
		}
		rate = row.Rate
		return nil
	})
	if err != nil {
		return 0, err
	}
	return rate, nil
}

// SetAccountCurrency sets an account's currency; currencyID zero resets it to the
// entity's reporting currency.
func (l *Ledger) SetAccountCurrency(ctx context.Context, accountID, currencyID int64) error {
	if accountID <= 0 || currencyID < 0 {
		return ErrInvalid
	}
	return db.Transaction(ctx, func(tx context.Context) error {
		if _, err := l.lock(tx); err != nil {
			return err
		}
		exists, err := l.scope("ifrs_accounts").WhereEq("id", accountID).Exists(tx)
		if err != nil {
			return err
		}
		if !exists {
			return ErrNotFound
		}
		var value any
		if currencyID != 0 {
			currencyExists, err := l.scope("ifrs_currencies").WhereEq("id", currencyID).Exists(tx)
			if err != nil {
				return err
			}
			if !currencyExists {
				return ErrNotFound
			}
			value = currencyID
		}
		_, err = l.scope("ifrs_accounts").WhereEq("id", accountID).Update(tx, db.Values{"currency_id": value})
		return err
	})
}

func (l *Ledger) lookupRateForDate(tx context.Context, currencyID int64, date string) (ExchangeRate, error) {
	var row ExchangeRate
	err := l.scope("ifrs_exchange_rates").
		WhereEq("currency_id", currencyID).
		Where("valid_from", "<=", date).
		WhereGroup(func(q *db.Query) *db.Query {
			return q.WhereNull("valid_to").OrWhereGe("valid_to", date)
		}).
		OrderByDesc("valid_from").
		OrderByDesc("id").
		FirstInto(tx, &row)
	if errors.Is(err, sql.ErrNoRows) {
		return ExchangeRate{}, ErrExchangeRateMissing
	}
	if err != nil {
		return ExchangeRate{}, err
	}
	return row, nil
}

type resolvedFX struct {
	currencyID          *int64
	exchangeRateID      *int64
	rate                Rate
	isReportingCurrency bool
}

func (l *Ledger) resolveJournalFX(tx context.Context, entity Entity, journal Journal) (resolvedFX, error) {
	if journal.CurrencyID == 0 && journal.ExchangeRateID == 0 {
		return resolvedFX{rate: reportingCurrencyRate, isReportingCurrency: true}, nil
	}
	if journal.ExchangeRateID != 0 {
		var er ExchangeRate
		err := l.scope("ifrs_exchange_rates").WhereEq("id", journal.ExchangeRateID).FirstInto(tx, &er)
		if errors.Is(err, sql.ErrNoRows) {
			return resolvedFX{}, ErrNotFound
		}
		if err != nil {
			return resolvedFX{}, err
		}
		if journal.CurrencyID != 0 && er.CurrencyID != journal.CurrencyID {
			return resolvedFX{}, ErrInvalid
		}
		if er.ValidFrom > journal.Date || (er.ValidTo != nil && *er.ValidTo < journal.Date) {
			return resolvedFX{}, ErrExchangeRateMissing
		}
		var currency Currency
		err = l.scope("ifrs_currencies").WhereEq("id", er.CurrencyID).FirstInto(tx, &currency)
		if errors.Is(err, sql.ErrNoRows) {
			return resolvedFX{}, ErrNotFound
		}
		if err != nil {
			return resolvedFX{}, err
		}
		cid := er.CurrencyID
		erid := er.ID
		return resolvedFX{
			currencyID:          &cid,
			exchangeRateID:      &erid,
			rate:                er.Rate,
			isReportingCurrency: currency.Code == entity.Currency,
		}, nil
	}
	var currency Currency
	err := l.scope("ifrs_currencies").WhereEq("id", journal.CurrencyID).FirstInto(tx, &currency)
	if errors.Is(err, sql.ErrNoRows) {
		return resolvedFX{}, ErrNotFound
	}
	if err != nil {
		return resolvedFX{}, err
	}
	cid := currency.ID
	if currency.Code == entity.Currency {
		return resolvedFX{
			currencyID:          &cid,
			rate:                reportingCurrencyRate,
			isReportingCurrency: true,
		}, nil
	}
	er, err := l.lookupRateForDate(tx, currency.ID, journal.Date)
	if err != nil {
		return resolvedFX{}, err
	}
	erid := er.ID
	return resolvedFX{
		currencyID:          &cid,
		exchangeRateID:      &erid,
		rate:                er.Rate,
		isReportingCurrency: false,
	}, nil
}

func convertLines(lines []Line, rate Rate) ([]Amount, []Amount, error) {
	repDebits := make([]Amount, len(lines))
	repCredits := make([]Amount, len(lines))
	if rate == reportingCurrencyRate {
		for i, line := range lines {
			repDebits[i] = line.Debit
			repCredits[i] = line.Credit
		}
		return repDebits, repCredits, nil
	}
	var totalDebit, totalCredit Amount
	maxDebitIdx, maxCreditIdx := -1, -1
	for i, line := range lines {
		if line.Debit > 0 {
			converted, err := line.Debit.MulRate(rate)
			if err != nil {
				return nil, nil, err
			}
			if converted == 0 {
				return nil, nil, fmt.Errorf("%w: converted debit rounds to zero", ErrInvalidAmount)
			}
			repDebits[i] = converted
			totalDebit, err = totalDebit.Add(converted)
			if err != nil {
				return nil, nil, err
			}
			if maxDebitIdx == -1 || converted > repDebits[maxDebitIdx] {
				maxDebitIdx = i
			}
		}
		if line.Credit > 0 {
			converted, err := line.Credit.MulRate(rate)
			if err != nil {
				return nil, nil, err
			}
			if converted == 0 {
				return nil, nil, fmt.Errorf("%w: converted credit rounds to zero", ErrInvalidAmount)
			}
			repCredits[i] = converted
			totalCredit, err = totalCredit.Add(converted)
			if err != nil {
				return nil, nil, err
			}
			if maxCreditIdx == -1 || converted > repCredits[maxCreditIdx] {
				maxCreditIdx = i
			}
		}
	}
	if totalDebit > totalCredit {
		diff := totalDebit - totalCredit
		var err error
		repCredits[maxCreditIdx], err = repCredits[maxCreditIdx].Add(diff)
		if err != nil {
			return nil, nil, err
		}
	} else if totalCredit > totalDebit {
		diff := totalCredit - totalDebit
		var err error
		repDebits[maxDebitIdx], err = repDebits[maxDebitIdx].Add(diff)
		if err != nil {
			return nil, nil, err
		}
	}
	return repDebits, repCredits, nil
}
