package ifrs

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// CompatLedgerStoredRow is a ledger row and its stored hash. A nil hash is
// represented by the empty string, as in PHP's implode conversion.
type CompatLedgerStoredRow struct {
	ID int64
	CompatLedgerRow
	Hash string
}

// CompatChainGap identifies a consecutive range of missing ledger IDs.
type CompatChainGap struct{ FromID, ToID int64 }

// CompatChainReport records all checked rows and the first hash mismatch.
type CompatChainReport struct {
	Checked                  int64
	MismatchID               int64
	ExpectedHash, StoredHash string
	Gaps                     []CompatChainGap
	HeadHash                 string
	UnverifiedPredecessor    bool
}

// CompatQueryer reads ledger pages from a database, transaction, or connection.
type CompatQueryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// VerifyCompatLedgerRows verifies ordered rows using eloquent-ifrs (MIT) hashing.
// predecessor, when non-nil, is the row immediately before the requested range;
// only its ID and stored hash are used. Rows must have strictly increasing IDs.
// Gaps are advisory, a supplied predecessor is unverified, and this function
// cannot detect a missing tail without an independently stored anchor.
func VerifyCompatLedgerRows(rows []CompatLedgerStoredRow, opts CompatHashOptions, appKey string, predecessor *CompatLedgerStoredRow) (CompatChainReport, error) {
	var report CompatChainReport
	report.UnverifiedPredecessor = predecessor != nil
	prev := predecessor
	for i := range rows {
		row := &rows[i]
		if prev != nil && row.ID <= prev.ID {
			return report, fmt.Errorf("ifrs: ledger IDs must increase")
		}
		prior := appKey
		if prev != nil && row.ID-prev.ID == 1 {
			prior = prev.Hash
		} else if prev != nil && row.ID-prev.ID > 1 {
			report.Gaps = append(report.Gaps, CompatChainGap{prev.ID + 1, row.ID - 1})
		}
		expected, err := CompatLedgerHash(opts, prior, row.CompatLedgerRow)
		if err != nil {
			return report, err
		}
		report.Checked++
		if report.MismatchID == 0 && expected != row.Hash {
			report.MismatchID, report.ExpectedHash, report.StoredHash = row.ID, expected, row.Hash
		}
		prev = row
		report.HeadHash = row.Hash
	}
	return report, nil
}

// VerifyCompatLedgerChain checks rows from fromID onward in pages of limit rows.
// limit must be between 1 and 1000. For a consistent result over a live ledger,
// pass a read-only *sql.Tx at REPEATABLE READ or higher. For MySQL use START
// TRANSACTION WITH CONSISTENT SNAPSHOT, READ ONLY; for PostgreSQL use BEGIN
// ISOLATION LEVEL REPEATABLE READ READ ONLY. This function opens no transaction.
// Gaps and a leading predecessor are reported but do not cause an error.
// This function cannot detect truncation without an independent anchor. Use
// VerifyCompatLedgerChainStrict when these conditions must fail verification.
func VerifyCompatLedgerChain(ctx context.Context, db CompatQueryer, dialect string, opts CompatHashOptions, appKey string, fromID, limit int64) (CompatChainReport, error) {
	var report CompatChainReport
	if fromID < 1 || limit < 1 || limit > 1000 {
		return report, fmt.Errorf("ifrs: invalid ledger start ID or page limit")
	}
	var p1, p2, amountColumn string
	switch dialect {
	case "sqlite":
		p1, p2 = "?", "?"
		// SQLite stores non-integral NUMERIC values as REAL. Ask for enough
		// digits to recover the stored value, preserving integers as text.
		amountColumn = "CASE WHEN typeof(amount) = 'real' THEN printf('%!.17g', amount) ELSE CAST(amount AS TEXT) END"
	case "mysql":
		p1, p2 = "?", "?"
		amountColumn = "CAST(amount AS CHAR)"
	case "postgres":
		p1, p2 = "$1", "$2"
		amountColumn = "CAST(amount AS TEXT)"
	default:
		return report, fmt.Errorf("ifrs: unsupported dialect %q", dialect)
	}
	// Include the predecessor in the ordered stream, even when fromID is absent.
	start := fromID - 1
	columns := []string{CompatColumnID, CompatColumnEntityID, CompatColumnTransactionID, CompatColumnCurrencyID, CompatColumnVatID, CompatColumnPostAccount, CompatColumnFolioAccount, CompatColumnLineItemID, CompatColumnPostingDate, CompatColumnEntryType, amountColumn, CompatColumnCreatedAt, CompatColumnHash}
	query := "SELECT " + strings.Join(columns, ", ") + " FROM " + CompatTableLedgers + " WHERE " + CompatColumnID + " >= " + p1 + " ORDER BY " + CompatColumnID + " LIMIT " + p2
	var prev *CompatLedgerStoredRow
	for {
		result, err := db.QueryContext(ctx, query, start, limit)
		if err != nil {
			return report, err
		}
		var page []CompatLedgerStoredRow
		for result.Next() {
			var row CompatLedgerStoredRow
			var vat, line sql.NullInt64
			var hash sql.NullString
			var posting, created compatTime
			if err = result.Scan(&row.ID, &row.EntityID, &row.TransactionID, &row.CurrencyID, &vat, &row.PostAccount, &row.FolioAccount, &line, &posting, &row.EntryType, &row.Amount, &created, &hash); err != nil {
				break
			}
			if dialect == "sqlite" {
				row.Amount = expandCompatSQLiteAmount(row.Amount)
			}
			if vat.Valid {
				row.VatID = &vat.Int64
			}
			if line.Valid {
				row.LineItemID = &line.Int64
			}
			row.PostingDate, row.CreatedAt, row.Hash = posting.Time, created.Time, hash.String
			page = append(page, row)
		}
		if err == nil {
			err = result.Err()
		}
		closeErr := result.Close()
		if err != nil {
			return report, err
		}
		if closeErr != nil {
			return report, closeErr
		}
		if len(page) == 0 {
			break
		}
		if page[0].ID < fromID {
			report.UnverifiedPredecessor = true
			prev = &page[0]
			page = page[1:]
		}
		if len(page) > 0 {
			if prev == nil && page[0].ID > fromID {
				report.Gaps = append(report.Gaps, CompatChainGap{fromID, page[0].ID - 1})
			}
			part, err := VerifyCompatLedgerRows(page, opts, appKey, prev)
			if err != nil {
				return report, err
			}
			report.Checked += part.Checked
			report.HeadHash = part.HeadHash
			report.Gaps = append(report.Gaps, part.Gaps...)
			if report.MismatchID == 0 && part.MismatchID != 0 {
				report.MismatchID, report.ExpectedHash, report.StoredHash = part.MismatchID, part.ExpectedHash, part.StoredHash
			}
			prev = &page[len(page)-1]
		}
		if prev.ID == int64(^uint64(0)>>1) {
			break
		}
		start = prev.ID + 1
	}
	return report, nil
}

// CompatChainAnchor is a trusted, independently stored checkpoint of the full
// ledger. At least one field must be supplied. A row count of zero is valid.
type CompatChainAnchor struct {
	ExpectedHeadHash string
	ExpectedRowCount *int64
}

// VerifyCompatLedgerChainStrict checks chain continuity from ID 1. It rejects
// gaps, an unverified leading predecessor, and legacy hash mismatches. It
// requires an expected head hash, row count, or both from independently
// maintained trusted storage. Every supplied anchor must match, allowing
// detection of truncation relative to the checkpoint. A row count only
// anchors the length of the chain.
//
// Even with both anchors, strict verification cannot attest exact row values.
// The legacy PHP format concatenates fields without delimiters and rounds
// decimal amounts, so different rows can produce the same digest. See
// VerifyCompatLedgerChain for consistent snapshot requirements.
func VerifyCompatLedgerChainStrict(ctx context.Context, db CompatQueryer, dialect string, opts CompatHashOptions, appKey string, limit int64, anchor CompatChainAnchor) (CompatChainReport, error) {
	if anchor.ExpectedHeadHash == "" && anchor.ExpectedRowCount == nil {
		return CompatChainReport{}, fmt.Errorf("ifrs: strict ledger verification requires an anchor")
	}
	if anchor.ExpectedRowCount != nil && *anchor.ExpectedRowCount < 0 {
		return CompatChainReport{}, fmt.Errorf("ifrs: invalid expected ledger row count")
	}
	if limit < 1 || limit > 1000 {
		return CompatChainReport{}, fmt.Errorf("ifrs: invalid ledger page limit")
	}
	invalid, err := db.QueryContext(ctx, "SELECT "+CompatColumnID+" FROM "+CompatTableLedgers+" WHERE "+CompatColumnID+" < 1 LIMIT 1")
	if err != nil {
		return CompatChainReport{}, err
	}
	hasInvalidID := invalid.Next()
	queryErr := invalid.Err()
	closeErr := invalid.Close()
	if queryErr != nil {
		return CompatChainReport{}, queryErr
	}
	if closeErr != nil {
		return CompatChainReport{}, closeErr
	}
	if hasInvalidID {
		return CompatChainReport{UnverifiedPredecessor: true}, fmt.Errorf("ifrs: invalid leading ledger ID")
	}
	report, err := VerifyCompatLedgerChain(ctx, db, dialect, opts, appKey, 1, limit)
	if err != nil {
		return report, err
	}
	if report.UnverifiedPredecessor || len(report.Gaps) != 0 || report.MismatchID != 0 {
		return report, fmt.Errorf("ifrs: ledger chain verification failed")
	}
	if anchor.ExpectedHeadHash != "" && report.HeadHash != anchor.ExpectedHeadHash {
		return report, fmt.Errorf("ifrs: ledger head does not match anchor")
	}
	if anchor.ExpectedRowCount != nil && report.Checked != *anchor.ExpectedRowCount {
		return report, fmt.Errorf("ifrs: ledger row count does not match anchor")
	}
	return report, nil
}

func expandCompatSQLiteAmount(amount string) string {
	mantissa, exponent, scientific := strings.Cut(amount, "e")
	if !scientific || !compatLedgerAmountPattern.MatchString(mantissa) {
		return amount
	}
	shift, err := strconv.Atoi(exponent)
	if err != nil || shift < -324 || shift > 308 {
		return amount
	}
	sign := ""
	if mantissa[0] == '-' {
		sign, mantissa = "-", mantissa[1:]
	}
	whole, fraction, _ := strings.Cut(mantissa, ".")
	return sign + compatPlainDecimal(whole+fraction, len(whole)+shift)
}

type compatTime struct{ time.Time }

func (t *compatTime) Scan(value any) error {
	switch v := value.(type) {
	case time.Time:
		t.Time = v
		return nil
	case []byte:
		return t.parse(string(v))
	case string:
		return t.parse(v)
	default:
		return fmt.Errorf("ifrs: invalid ledger timestamp %T", value)
	}
}
func (t *compatTime) parse(s string) error {
	for _, layout := range []string{"2006-01-02 15:04:05", time.RFC3339Nano, "2006-01-02 15:04:05.999999999-07:00"} {
		if v, err := time.Parse(layout, s); err == nil {
			t.Time = v
			return nil
		}
	}
	return fmt.Errorf("ifrs: invalid ledger timestamp %q", s)
}
