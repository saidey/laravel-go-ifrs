package ifrs

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

// RecyclableType identifies a native table supported by recycling.
type RecyclableType string

const (
	RecyclableEntity   RecyclableType = "entity"
	RecyclableAccount  RecyclableType = "account"
	RecyclableCategory RecyclableType = "category"
	RecyclablePeriod   RecyclableType = "period"
	RecyclableJournal  RecyclableType = "journal"
	RecyclableEntry    RecyclableType = "entry"
)

// Recyclable identifies a record within an entity for recycling operations.
type Recyclable struct {
	Type RecyclableType
	ID   int64
}

func (t RecyclableType) table() (string, bool) {
	switch t {
	case RecyclableEntity:
		return "ifrs_entities", true
	case RecyclableAccount:
		return "ifrs_accounts", true
	case RecyclableCategory:
		return "ifrs_categories", true
	case RecyclablePeriod:
		return "ifrs_periods", true
	case RecyclableJournal:
		return "ifrs_journals", true
	case RecyclableEntry:
		return "ifrs_entries", true
	default:
		return "", false
	}
}

func targetQuery(table string, entityID int64, obj Recyclable) *db.Query {
	q := db.Table(table).WhereEq("id", obj.ID)
	if obj.Type != RecyclableEntity {
		q = q.WhereEq("entity_id", entityID)
	}
	return q
}

func checkDeleteGuards(tx context.Context, entityID int64, obj Recyclable) error {
	switch obj.Type {
	case RecyclableAccount:
		hasEntries, err := db.Table("ifrs_entries").
			WhereEq("entity_id", entityID).
			WhereEq("account_id", obj.ID).
			WhereNull("deleted_at").
			Exists(tx)
		if err != nil {
			return err
		}
		if hasEntries {
			return ErrHangingTransactions
		}
		hasBalancesTable, err := schema.HasTable(tx, "ifrs_balances")
		if err != nil {
			return err
		}
		if hasBalancesTable {
			hasBalances, err := db.Table("ifrs_balances").
				WhereEq("entity_id", entityID).
				WhereEq("account_id", obj.ID).
				Exists(tx)
			if err != nil {
				return err
			}
			if hasBalances {
				return ErrHangingTransactions
			}
		}
	case RecyclableJournal:
		posted, err := db.Table("ifrs_entries").
			WhereEq("entity_id", entityID).
			WhereEq("journal_id", obj.ID).
			WhereNull("deleted_at").
			Exists(tx)
		if err != nil {
			return err
		}
		if posted {
			return ErrPostedTransaction
		}
	case RecyclableEntry:
		return ErrPostedTransaction
	}
	return nil
}

// Delete soft-deletes an entity-scoped record and records a RecycledObject in
// one database transaction. Optional userID is stored without a foreign key.
func Delete(ctx context.Context, entityID int64, obj Recyclable, userID *int64) error {
	table, ok := obj.Type.table()
	if !ok || entityID <= 0 || obj.ID <= 0 || (userID != nil && *userID <= 0) {
		return ErrInvalid
	}
	if obj.Type == RecyclableEntity && obj.ID != entityID {
		return ErrNotFound
	}
	return db.Transaction(ctx, func(tx context.Context) error {
		l := ForEntity(entityID)
		if _, err := l.lock(tx); err != nil {
			return err
		}
		var row struct {
			ID int64 `json:"id"`
		}
		err := targetQuery(table, entityID, obj).WhereNull("deleted_at").Select("id").FirstInto(tx, &row)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if err := checkDeleteGuards(tx, entityID, obj); err != nil {
			return err
		}
		now := time.Now().UTC()
		count, err := targetQuery(table, entityID, obj).WhereNull("deleted_at").Update(tx, db.Values{"deleted_at": now})
		if err != nil {
			return err
		}
		if count == 0 {
			return ErrNotFound
		}
		var uid any
		if userID != nil {
			uid = *userID
		}
		return db.Table("ifrs_recycled_objects").Insert(tx, db.Values{
			"entity_id":       entityID,
			"user_id":         uid,
			"recyclable_type": string(obj.Type),
			"recyclable_id":   obj.ID,
			"created_at":      now,
			"updated_at":      now,
		})
	})
}

// Restore clears deleted_at on a soft-deleted record and marks its active
// RecycledObject as deleted. Destroyed records cannot be restored.
func Restore(ctx context.Context, entityID int64, obj Recyclable) error {
	table, ok := obj.Type.table()
	if !ok || entityID <= 0 || obj.ID <= 0 {
		return ErrInvalid
	}
	if obj.Type == RecyclableEntity && obj.ID != entityID {
		return ErrNotFound
	}
	return db.Transaction(ctx, func(tx context.Context) error {
		l := ForEntity(entityID)
		if _, err := l.lockEntity(tx, obj.Type == RecyclableEntity); err != nil {
			return err
		}
		var row struct {
			ID        int64      `json:"id"`
			DeletedAt *time.Time `json:"deleted_at"`
		}
		err := targetQuery(table, entityID, obj).Select("id", "deleted_at").FirstInto(tx, &row)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		destroyed, err := db.Table("ifrs_recycled_objects").
			WhereEq("entity_id", entityID).
			WhereEq("recyclable_type", string(obj.Type)).
			WhereEq("recyclable_id", obj.ID).
			WhereNotNull("destroyed_at").
			Exists(tx)
		if err != nil {
			return err
		}
		if destroyed {
			return ErrDestroyed
		}
		if row.DeletedAt == nil {
			return ErrNotFound
		}
		if _, err := targetQuery(table, entityID, obj).Update(tx, db.Values{"deleted_at": nil}); err != nil {
			return err
		}
		var recycled struct {
			ID int64 `json:"id"`
		}
		err = db.Table("ifrs_recycled_objects").
			WhereEq("entity_id", entityID).
			WhereEq("recyclable_type", string(obj.Type)).
			WhereEq("recyclable_id", obj.ID).
			WhereNull("deleted_at").
			OrderByDesc("id").
			Select("id").
			FirstInto(tx, &recycled)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err == nil {
			now := time.Now().UTC()
			if _, err := db.Table("ifrs_recycled_objects").
				WhereEq("entity_id", entityID).
				WhereEq("id", recycled.ID).
				Update(tx, db.Values{"deleted_at": now, "updated_at": now}); err != nil {
				return err
			}
		}
		return nil
	})
}

// Destroy permanently prevents restoration by setting destroyed_at on the
// RecycledObject while keeping the underlying row for financial history.
func Destroy(ctx context.Context, entityID int64, obj Recyclable, userID *int64) error {
	table, ok := obj.Type.table()
	if !ok || entityID <= 0 || obj.ID <= 0 || (userID != nil && *userID <= 0) {
		return ErrInvalid
	}
	if obj.Type == RecyclableEntity && obj.ID != entityID {
		return ErrNotFound
	}
	return db.Transaction(ctx, func(tx context.Context) error {
		l := ForEntity(entityID)
		if _, err := l.lockEntity(tx, obj.Type == RecyclableEntity); err != nil {
			return err
		}
		var row struct {
			ID        int64      `json:"id"`
			DeletedAt *time.Time `json:"deleted_at"`
		}
		err := targetQuery(table, entityID, obj).Select("id", "deleted_at").FirstInto(tx, &row)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if err := checkDeleteGuards(tx, entityID, obj); err != nil {
			return err
		}
		now := time.Now().UTC()
		if row.DeletedAt == nil {
			if _, err := targetQuery(table, entityID, obj).WhereNull("deleted_at").Update(tx, db.Values{"deleted_at": now}); err != nil {
				return err
			}
		}
		var recycled struct {
			ID          int64      `json:"id"`
			DestroyedAt *time.Time `json:"destroyed_at"`
		}
		err = db.Table("ifrs_recycled_objects").
			WhereEq("entity_id", entityID).
			WhereEq("recyclable_type", string(obj.Type)).
			WhereEq("recyclable_id", obj.ID).
			WhereNull("deleted_at").
			OrderByDesc("id").
			Select("id", "destroyed_at").
			FirstInto(tx, &recycled)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if errors.Is(err, sql.ErrNoRows) {
			var uid any
			if userID != nil {
				uid = *userID
			}
			return db.Table("ifrs_recycled_objects").Insert(tx, db.Values{
				"entity_id":       entityID,
				"user_id":         uid,
				"recyclable_type": string(obj.Type),
				"recyclable_id":   obj.ID,
				"destroyed_at":    now,
				"created_at":      now,
				"updated_at":      now,
			})
		}
		if recycled.DestroyedAt == nil {
			if _, err := db.Table("ifrs_recycled_objects").
				WhereEq("entity_id", entityID).
				WhereEq("id", recycled.ID).
				Update(tx, db.Values{"destroyed_at": now, "updated_at": now}); err != nil {
				return err
			}
		}
		return nil
	})
}

func (l *Ledger) Delete(ctx context.Context, obj Recyclable, userID *int64) error {
	return Delete(ctx, l.entityID, obj, userID)
}

func (l *Ledger) Restore(ctx context.Context, obj Recyclable) error {
	return Restore(ctx, l.entityID, obj)
}

func (l *Ledger) Destroy(ctx context.Context, obj Recyclable, userID *int64) error {
	return Destroy(ctx, l.entityID, obj, userID)
}
