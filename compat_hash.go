package ifrs

import (
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// CompatLedgerRow contains the fields hashed by eloquent-ifrs (MIT).
// EntryType and prev are PHP byte strings: non-ASCII bytes are interpreted as Latin-1.
type CompatLedgerRow struct {
	EntityID, TransactionID, CurrencyID int64
	VatID                               *int64
	PostAccount, FolioAccount           int64
	LineItemID                          *int64
	PostingDate                         time.Time
	EntryType                           string
	Amount                              string // Exact decimal text, such as "-12.3400".
	CreatedAt                           time.Time
}

// CompatHashOptions controls PHP-compatible ledger hashing.
// Precision must match the host PHP precision ini setting; zero selects PHP's default of 14.
// Use -1 for PHP's shortest round-trip representation.
type CompatHashOptions struct {
	Algorithm string
	Precision int
}

// CompatLedgerHash computes the eloquent-ifrs ledger hash. An empty algorithm
// selects sha256. prev is the previous hash, or the application key for the first row.
// Amounts longer than 1078 bytes or that round to binary64 infinity return ErrInvalidAmount.
func CompatLedgerHash(options CompatHashOptions, prev string, row CompatLedgerRow) (string, error) {
	serialized, err := compatLedgerString(prev, row, options.Precision)
	if err != nil {
		return "", err
	}
	data := []byte(serialized)
	switch options.Algorithm {
	case "", "sha256":
		h := sha256.Sum256(data)
		return hex.EncodeToString(h[:]), nil
	case "sha512":
		h := sha512.Sum512(data)
		return hex.EncodeToString(h[:]), nil
	case "sha1":
		h := sha1.Sum(data)
		return hex.EncodeToString(h[:]), nil
	case "md5":
		h := md5.Sum(data)
		return hex.EncodeToString(h[:]), nil
	default:
		return "", fmt.Errorf("ifrs: unsupported ledger hash algorithm %q", options.Algorithm)
	}
}

func compatLedgerString(prev string, row CompatLedgerRow, precision int) (string, error) {
	amount, err := phpLedgerAmountString(row.Amount, precision)
	if err != nil {
		return "", err
	}
	integer := func(n int64) string { return strconv.FormatInt(n, 10) }
	nullable := func(n *int64) string {
		if n == nil {
			return ""
		}
		return integer(*n)
	}
	const dateFormat = "2006-01-02 15:04:05"
	raw := strings.Join([]string{integer(row.EntityID), integer(row.TransactionID), integer(row.CurrencyID), nullable(row.VatID), integer(row.PostAccount), integer(row.FolioAccount), nullable(row.LineItemID), row.PostingDate.Format(dateFormat), row.EntryType, amount, row.CreatedAt.Format(dateFormat), prev}, "")
	var result strings.Builder
	for i := 0; i < len(raw); i++ {
		result.WriteRune(rune(raw[i]))
	}
	return result.String(), nil
}
