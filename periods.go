package ifrs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"go.laravel.com/db"
)

func yearStartValid(month int) bool {
	return month >= 1 && month <= 12
}

func calendarYearValid(year int) bool {
	return year >= 1000 && year <= 9998
}

// FiscalYear returns the reporting calendar year containing date for an entity
// whose fiscal year begins in yearStart (1 = January .. 12 = December).
func FiscalYear(date string, yearStart int) (int, error) {
	if !dateValid(date) || !yearStartValid(yearStart) {
		return 0, ErrInvalid
	}
	t, err := time.Parse(time.DateOnly, date)
	if err != nil {
		return 0, ErrInvalid
	}
	year := t.Year()
	if int(t.Month()) < yearStart {
		year--
	}
	return year, nil
}

// FiscalPeriodStart returns the inclusive YYYY-MM-DD start date of the fiscal
// year containing date for an entity starting in yearStart (1..12).
func FiscalPeriodStart(date string, yearStart int) (string, error) {
	year, err := FiscalYear(date, yearStart)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%04d-%02d-01", year, yearStart), nil
}

// FiscalPeriodEnd returns the inclusive YYYY-MM-DD end date of the fiscal year
// containing date for an entity starting in yearStart (1..12).
func FiscalPeriodEnd(date string, yearStart int) (string, error) {
	year, err := FiscalYear(date, yearStart)
	if err != nil {
		return "", err
	}
	return time.Date(year+1, time.Month(yearStart), 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, -1).Format(time.DateOnly), nil
}

// SetYearStart sets the entity's fiscal year start month (1 = January .. 12 = December).
func (l *Ledger) SetYearStart(ctx context.Context, month int) error {
	if !yearStartValid(month) {
		return ErrInvalid
	}
	return db.Transaction(ctx, func(tx context.Context) error {
		if _, err := l.lock(tx); err != nil {
			return err
		}
		_, err := db.Table("ifrs_entities").WhereEq("id", l.entityID).Update(tx, db.Values{"year_start": month})
		return err
	})
}

func (l *Ledger) nextPeriodCount(tx context.Context) (int, error) {
	var latest struct {
		PeriodCount int `json:"period_count"`
	}
	err := l.scope("ifrs_periods").Select("period_count").OrderByDesc("period_count").FirstInto(tx, &latest)
	if errors.Is(err, sql.ErrNoRows) {
		return 1, nil
	}
	if err != nil {
		return 0, err
	}
	return latest.PeriodCount + 1, nil
}

// OpenFiscalYear creates an OPEN reporting period for calendarYear using the
// entity's configured year_start month, enforcing uniqueness per entity and year.
func (l *Ledger) OpenFiscalYear(ctx context.Context, calendarYear int) (Period, error) {
	if !calendarYearValid(calendarYear) {
		return Period{}, ErrInvalid
	}
	var period Period
	err := db.Transaction(ctx, func(tx context.Context) error {
		if _, err := l.lock(tx); err != nil {
			return err
		}
		var entity Entity
		if err := db.Table("ifrs_entities").Select("id", "name", "currency", "year_start").WhereEq("id", l.entityID).FirstInto(tx, &entity); err != nil {
			return err
		}
		yearStart := entity.YearStart
		if yearStart == 0 {
			yearStart = 1
		}
		if !yearStartValid(yearStart) {
			return ErrInvalid
		}
		dup, err := l.scope("ifrs_periods").WhereEq("calendar_year", calendarYear).Exists(tx)
		if err != nil {
			return err
		}
		if dup {
			return ErrPeriodDuplicate
		}
		start := fmt.Sprintf("%04d-%02d-01", calendarYear, yearStart)
		end := fmt.Sprintf("%04d-%02d-01", calendarYear+1, yearStart)
		overlaps, err := l.scope("ifrs_periods").Where("start", "<", end).Where("end", ">", start).Exists(tx)
		if err != nil {
			return err
		}
		if overlaps {
			return ErrPeriodOverlap
		}
		periodCount, err := l.nextPeriodCount(tx)
		if err != nil {
			return err
		}
		id, err := db.Table("ifrs_periods").InsertGetID(tx, db.Values{
			"entity_id":     l.entityID,
			"calendar_year": calendarYear,
			"period_count":  periodCount,
			"start":         start,
			"end":           end,
			"status":        string(PeriodOpen),
			"closed":        false,
		})
		if err != nil {
			return err
		}
		year := calendarYear
		period = Period{
			ID:           id,
			EntityID:     l.entityID,
			CalendarYear: &year,
			PeriodCount:  periodCount,
			Start:        start,
			End:          end,
			Status:       PeriodOpen,
			Closed:       false,
		}
		return nil
	})
	if err != nil {
		return Period{}, err
	}
	return period, nil
}

// PeriodByYear returns the reporting period for calendarYear scoped to the entity.
func (l *Ledger) PeriodByYear(ctx context.Context, calendarYear int) (Period, error) {
	if !calendarYearValid(calendarYear) {
		return Period{}, ErrInvalid
	}
	var period Period
	err := db.Transaction(ctx, func(tx context.Context) error {
		if _, err := l.lock(tx); err != nil {
			return err
		}
		err := l.scope("ifrs_periods").WhereEq("calendar_year", calendarYear).FirstInto(tx, &period)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrPeriodMissing
		}
		return err
	})
	if err != nil {
		return Period{}, err
	}
	return period, nil
}

// PeriodForDate returns the reporting period covering date ([start, end)) for the entity.
func (l *Ledger) PeriodForDate(ctx context.Context, date string) (Period, error) {
	if !dateValid(date) {
		return Period{}, ErrInvalid
	}
	var period Period
	err := db.Transaction(ctx, func(tx context.Context) error {
		if _, err := l.lock(tx); err != nil {
			return err
		}
		err := l.scope("ifrs_periods").Where("start", "<=", date).Where("end", ">", date).FirstInto(tx, &period)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrPeriodMissing
		}
		return err
	})
	if err != nil {
		return Period{}, err
	}
	return period, nil
}

func validPeriodTransition(from, to PeriodStatus) bool {
	switch from {
	case PeriodOpen:
		return to == PeriodAdjusting || to == PeriodClosed
	case PeriodAdjusting:
		return to == PeriodClosed || to == PeriodOpen
	case PeriodClosed:
		return to == PeriodOpen
	}
	return false
}

func effectivePeriodStatus(p Period) PeriodStatus {
	if p.Status.valid() {
		return p.Status
	}
	if p.Closed {
		return PeriodClosed
	}
	return PeriodOpen
}

// TransitionPeriod moves a reporting period to target status following:
// OPEN -> ADJUSTING|CLOSED, ADJUSTING -> CLOSED|OPEN, CLOSED -> OPEN.
// Invalid transitions return ErrInvalidPeriodStatus.
func (l *Ledger) TransitionPeriod(ctx context.Context, periodID int64, target PeriodStatus) (Period, error) {
	if periodID <= 0 || !target.valid() {
		return Period{}, ErrInvalid
	}
	var updated Period
	err := db.Transaction(ctx, func(tx context.Context) error {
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
		current := effectivePeriodStatus(period)
		if !validPeriodTransition(current, target) {
			return fmt.Errorf("%w: cannot transition from %s to %s", ErrInvalidPeriodStatus, current, target)
		}
		var closingDate any
		var closingPtr *string
		if target == PeriodClosed {
			today := time.Now().UTC().Format(time.DateOnly)
			closingDate = today
			closingPtr = &today
		}
		closed := target == PeriodClosed
		if _, err := l.scope("ifrs_periods").WhereEq("id", periodID).Update(tx, db.Values{
			"status":       string(target),
			"closed":       closed,
			"closing_date": closingDate,
		}); err != nil {
			return err
		}
		period.Status = target
		period.Closed = closed
		period.ClosingDate = closingPtr
		updated = period
		return nil
	})
	if err != nil {
		return Period{}, err
	}
	return updated, nil
}

// AdjustPeriod transitions an OPEN reporting period to ADJUSTING.
func (l *Ledger) AdjustPeriod(ctx context.Context, periodID int64) error {
	_, err := l.TransitionPeriod(ctx, periodID, PeriodAdjusting)
	return err
}

// ReopenPeriod reopens an ADJUSTING or CLOSED reporting period to OPEN.
func (l *Ledger) ReopenPeriod(ctx context.Context, periodID int64) error {
	_, err := l.TransitionPeriod(ctx, periodID, PeriodOpen)
	return err
}
