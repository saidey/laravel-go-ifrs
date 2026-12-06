package ifrs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strconv"
	"time"

	"go.laravel.com/db"
)

// CreateClosingRate binds an entity exchange rate to a reporting period for
// year-end foreign-currency translation, rejecting duplicate rates per currency
// and period.
func (l *Ledger) CreateClosingRate(ctx context.Context, periodID, exchangeRateID int64) (ClosingRate, error) {
	if periodID <= 0 || exchangeRateID <= 0 {
		return ClosingRate{}, ErrInvalid
	}
	var created ClosingRate
	err := db.Transaction(ctx, func(tx context.Context) error {
		if _, err := l.lock(tx); err != nil {
			return err
		}
		periodExists, err := l.scope("ifrs_periods").WhereEq("id", periodID).Exists(tx)
		if err != nil {
			return err
		}
		if !periodExists {
			return fmt.Errorf("%w: period %d", ErrNotFound, periodID)
		}
		var er ExchangeRate
		err = l.scope("ifrs_exchange_rates").WhereEq("id", exchangeRateID).FirstInto(tx, &er)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: exchange rate %d", ErrNotFound, exchangeRateID)
		}
		if err != nil {
			return err
		}
		dup, err := db.Table("ifrs_closing_rates as cr").
			Join("ifrs_exchange_rates as er", "cr.exchange_rate_id", "=", "er.id").
			WhereEq("cr.entity_id", l.entityID).
			WhereEq("cr.period_id", periodID).
			WhereEq("er.entity_id", l.entityID).
			WhereEq("er.currency_id", er.CurrencyID).
			Exists(tx)
		if err != nil {
			return err
		}
		if dup {
			return ErrDuplicateClosingRate
		}
		id, err := db.Table("ifrs_closing_rates").InsertGetID(tx, db.Values{
			"entity_id":        l.entityID,
			"period_id":        periodID,
			"exchange_rate_id": exchangeRateID,
		})
		if err != nil {
			return err
		}
		created = ClosingRate{
			ID:             id,
			EntityID:       l.entityID,
			PeriodID:       periodID,
			ExchangeRateID: exchangeRateID,
		}
		return nil
	})
	if err != nil {
		return ClosingRate{}, err
	}
	return created, nil
}

// ClosingRates returns all closing rates recorded for periodID within the entity.
func (l *Ledger) ClosingRates(ctx context.Context, periodID int64) ([]ClosingRate, error) {
	if periodID <= 0 {
		return nil, ErrInvalid
	}
	var rates []ClosingRate
	err := db.Transaction(ctx, func(tx context.Context) error {
		if _, err := l.lock(tx); err != nil {
			return err
		}
		exists, err := l.scope("ifrs_periods").WhereEq("id", periodID).Exists(tx)
		if err != nil {
			return err
		}
		if !exists {
			return fmt.Errorf("%w: period %d", ErrNotFound, periodID)
		}
		return l.scope("ifrs_closing_rates").WhereEq("period_id", periodID).OrderBy("id").GetInto(tx, &rates)
	})
	if err != nil {
		return nil, err
	}
	return rates, nil
}

// ClosingTransactions returns all year-end FX translation records for periodID within the entity.
func (l *Ledger) ClosingTransactions(ctx context.Context, periodID int64) ([]ClosingTransaction, error) {
	if periodID <= 0 {
		return nil, ErrInvalid
	}
	var rows []ClosingTransaction
	err := db.Transaction(ctx, func(tx context.Context) error {
		if _, err := l.lock(tx); err != nil {
			return err
		}
		exists, err := l.scope("ifrs_periods").WhereEq("id", periodID).Exists(tx)
		if err != nil {
			return err
		}
		if !exists {
			return fmt.Errorf("%w: period %d", ErrNotFound, periodID)
		}
		return l.scope("ifrs_closing_transactions").WhereEq("period_id", periodID).OrderBy("id").GetInto(tx, &rows)
	})
	if err != nil {
		return nil, err
	}
	return rows, nil
}

// TranslateBalances computes year-end FX translation differences for foreign-currency
// accounts in periodID (which must be in ADJUSTING status) and posts balanced JournalEntry
// adjustments against forexAccountID (which must be an EQUITY account). Pass accountID 0
// to translate all eligible foreign-currency accounts; already-translated (account, currency)
// pairs are skipped so re-runs are idempotent.
func (l *Ledger) TranslateBalances(ctx context.Context, periodID, forexAccountID, accountID int64) ([]ClosingTransaction, error) {
	if periodID <= 0 || forexAccountID <= 0 || accountID < 0 {
		return nil, ErrInvalid
	}
	var created []ClosingTransaction
	err := db.Transaction(ctx, func(tx context.Context) error {
		entity, err := l.lock(tx)
		if err != nil {
			return err
		}
		var forexAccount Account
		err = l.scope("ifrs_accounts").WhereEq("id", forexAccountID).FirstInto(tx, &forexAccount)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: account %d", ErrNotFound, forexAccountID)
		}
		if err != nil {
			return err
		}
		if forexAccount.Type != Equity {
			return ErrInvalidForexAccount
		}

		var period Period
		err = l.scope("ifrs_periods").WhereEq("id", periodID).FirstInto(tx, &period)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: period %d", ErrNotFound, periodID)
		}
		if err != nil {
			return err
		}
		if effectivePeriodStatus(period) != PeriodAdjusting {
			return fmt.Errorf("%w: reporting period must be in ADJUSTING status", ErrInvalidPeriodStatus)
		}

		if accountID > 0 {
			if err := l.requireAccount(tx, accountID); err != nil {
				return err
			}
		}

		endTime, err := time.Parse(time.DateOnly, period.End)
		if err != nil {
			return err
		}
		closingDate := endTime.AddDate(0, 0, -1).Format(time.DateOnly)
		if closingDate < period.Start || closingDate >= period.End {
			return ErrInvalid
		}
		var periodYear int
		if period.CalendarYear != nil {
			periodYear = *period.CalendarYear
		} else {
			periodYear, err = strconv.Atoi(period.Start[:4])
			if err != nil {
				return err
			}
		}

		var periodCurrencies []Currency
		if err := db.Table("ifrs_journals as j").
			Join("ifrs_currencies as c", "j.currency_id", "=", "c.id").
			WhereEq("j.entity_id", l.entityID).
			WhereEq("c.entity_id", l.entityID).
			WhereEq("j.period_id", period.ID).
			WhereNull("j.deleted_at").
			WhereNotNull("j.currency_id").
			Where("c.code", "!=", entity.Currency).
			Select("c.id", "c.entity_id", "c.code", "c.name").
			Distinct().
			OrderBy("c.id").
			GetInto(tx, &periodCurrencies); err != nil {
			return err
		}
		if len(periodCurrencies) == 0 {
			return nil
		}

		currencyByID := make(map[int64]Currency, len(periodCurrencies))
		closingRates := make(map[int64]Rate, len(periodCurrencies))
		for _, c := range periodCurrencies {
			currencyByID[c.ID] = c
			var rateRow struct {
				Rate Rate `json:"rate"`
			}
			err := db.Table("ifrs_closing_rates as cr").
				Join("ifrs_exchange_rates as er", "cr.exchange_rate_id", "=", "er.id").
				WhereEq("cr.entity_id", l.entityID).
				WhereEq("cr.period_id", period.ID).
				WhereEq("er.entity_id", l.entityID).
				WhereEq("er.currency_id", c.ID).
				Select("er.rate").
				OrderByDesc("cr.id").
				FirstInto(tx, &rateRow)
			if errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("%w: %s", ErrMissingClosingRate, c.Code)
			}
			if err != nil {
				return err
			}
			if rateRow.Rate <= 0 {
				return ErrIntegrity
			}
			closingRates[c.ID] = rateRow.Rate
		}

		acctQuery := l.scope("ifrs_accounts").WhereNotNull("currency_id")
		if accountID > 0 {
			acctQuery = acctQuery.WhereEq("id", accountID)
		}
		var accounts []Account
		if err := acctQuery.OrderBy("id").GetInto(tx, &accounts); err != nil {
			return err
		}

		for _, account := range accounts {
			if account.ID == forexAccountID || account.CurrencyID == nil {
				continue
			}
			if _, isForeignAcct := currencyByID[*account.CurrencyID]; !isForeignAcct {
				// Account currency might be a foreign currency with no transactions in this period,
				// or it might be the reporting currency; check if it's the reporting currency.
				var acctCurrency Currency
				err := l.scope("ifrs_currencies").WhereEq("id", *account.CurrencyID).FirstInto(tx, &acctCurrency)
				if err != nil {
					return err
				}
				if acctCurrency.Code == entity.Currency {
					continue
				}
			}

			var acctCurrencyIDs []struct {
				CurrencyID int64 `json:"currency_id"`
			}
			if err := db.Table("ifrs_entries as e").
				Join("ifrs_journals as j", "e.journal_id", "=", "j.id").
				WhereEq("e.entity_id", l.entityID).
				WhereEq("j.entity_id", l.entityID).
				WhereEq("j.period_id", period.ID).
				WhereEq("e.account_id", account.ID).
				WhereNull("e.deleted_at").
				WhereNull("j.deleted_at").
				WhereNotNull("j.currency_id").
				Select("j.currency_id").
				Distinct().
				OrderBy("j.currency_id").
				GetInto(tx, &acctCurrencyIDs); err != nil {
				return err
			}

			for _, cidRow := range acctCurrencyIDs {
				currency, ok := currencyByID[cidRow.CurrencyID]
				if !ok {
					continue
				}

				alreadyClosed, err := db.Table("ifrs_closing_transactions as ct").
					Join("ifrs_entries as e", "ct.transaction_id", "=", "e.journal_id").
					Join("ifrs_journals as j", "ct.transaction_id", "=", "j.id").
					WhereEq("ct.entity_id", l.entityID).
					WhereEq("e.entity_id", l.entityID).
					WhereEq("j.entity_id", l.entityID).
					WhereEq("ct.period_id", period.ID).
					WhereEq("ct.currency_id", currency.ID).
					WhereEq("e.account_id", account.ID).
					WhereNull("e.deleted_at").
					WhereNull("j.deleted_at").
					Exists(tx)
				if err != nil {
					return err
				}
				if alreadyClosed {
					continue
				}

				var entries []struct {
					Debit         Amount `json:"debit"`
					Credit        Amount `json:"credit"`
					ForeignDebit  Amount `json:"foreign_debit"`
					ForeignCredit Amount `json:"foreign_credit"`
				}
				if err := db.Table("ifrs_entries as e").
					Join("ifrs_journals as j", "e.journal_id", "=", "j.id").
					WhereEq("e.entity_id", l.entityID).
					WhereEq("j.entity_id", l.entityID).
					WhereEq("j.period_id", period.ID).
					WhereEq("e.account_id", account.ID).
					WhereEq("j.currency_id", currency.ID).
					WhereNull("e.deleted_at").
					WhereNull("j.deleted_at").
					Select("e.debit", "e.credit", "e.foreign_debit", "e.foreign_credit").
					OrderBy("e.id").
					GetInto(tx, &entries); err != nil {
					return err
				}

				var localBalance, foreignNet Amount
				for _, entry := range entries {
					if entry.Debit < 0 || entry.Credit < 0 || entry.ForeignDebit < 0 || entry.ForeignCredit < 0 {
						return ErrIntegrity
					}
					localBalance, err = localBalance.Add(entry.Debit - entry.Credit)
					if err != nil {
						return err
					}
					foreignNet, err = foreignNet.Add(entry.ForeignDebit - entry.ForeignCredit)
					if err != nil {
						return err
					}
				}
				if localBalance == 0 && foreignNet == 0 {
					continue
				}

				foreignBalance, err := foreignNet.MulRate(closingRates[currency.ID])
				if err != nil {
					return err
				}
				if localBalance == Amount(math.MinInt64) {
					return ErrOverflow
				}
				diff, err := foreignBalance.Add(-localBalance)
				if err != nil {
					return err
				}
				if diff == 0 {
					continue
				}

				var lines []Line
				if diff > 0 {
					lines = []Line{
						{AccountID: account.ID, Debit: diff},
						{AccountID: forexAccountID, Credit: diff},
					}
				} else {
					absDiff := -diff
					lines = []Line{
						{AccountID: account.ID, Credit: absDiff},
						{AccountID: forexAccountID, Debit: absDiff},
					}
				}

				ref := fmt.Sprintf("FX-CLOSE-%d-%d-%s", period.ID, account.ID, currency.Code)
				narration := fmt.Sprintf("%s %d Forex Balance Translation", currency.Code, periodYear)
				journalID, err := l.Post(tx, Journal{
					Type:          JournalEntry,
					MainAccountID: account.ID,
					Reference:     ref,
					Date:          closingDate,
					Narration:     narration,
					Lines:         lines,
				})
				if err != nil {
					return err
				}

				ctID, err := db.Table("ifrs_closing_transactions").InsertGetID(tx, db.Values{
					"entity_id":      l.entityID,
					"period_id":      period.ID,
					"transaction_id": journalID,
					"currency_id":    currency.ID,
				})
				if err != nil {
					return err
				}
				created = append(created, ClosingTransaction{
					ID:            ctID,
					EntityID:      l.entityID,
					PeriodID:      period.ID,
					TransactionID: journalID,
					CurrencyID:    currency.ID,
				})
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return created, nil
}
