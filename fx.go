package ifrs

import (
	"context"
	"database/sql"
	"errors"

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
		var row ExchangeRate
		err = l.scope("ifrs_exchange_rates").
			WhereEq("currency_id", currencyID).
			Where("valid_from", "<=", date).
			WhereGroup(func(q *db.Query) *db.Query {
				return q.WhereNull("valid_to").OrWhereGe("valid_to", date)
			}).
			OrderByDesc("valid_from").
			OrderByDesc("id").
			FirstInto(tx, &row)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrExchangeRateMissing
		}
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
