package ifrs

import (
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"math"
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
	Amount                              float64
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
func CompatLedgerHash(options CompatHashOptions, prev string, row CompatLedgerRow) (string, error) {
	data := []byte(compatLedgerString(prev, row, options.Precision))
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

func compatLedgerString(prev string, row CompatLedgerRow, precision int) string {
	integer := func(n int64) string { return strconv.FormatInt(n, 10) }
	nullable := func(n *int64) string {
		if n == nil {
			return ""
		}
		return integer(*n)
	}
	const dateFormat = "2006-01-02 15:04:05"
	raw := strings.Join([]string{integer(row.EntityID), integer(row.TransactionID), integer(row.CurrencyID), nullable(row.VatID), integer(row.PostAccount), integer(row.FolioAccount), nullable(row.LineItemID), row.PostingDate.Format(dateFormat), row.EntryType, phpFloatString(row.Amount, precision), row.CreatedAt.Format(dateFormat), prev}, "")
	var result strings.Builder
	for i := 0; i < len(raw); i++ {
		result.WriteRune(rune(raw[i]))
	}
	return result.String()
}

// phpFloatString matches PHP's float-to-string conversion at the specified precision.
func phpFloatString(value float64, precision int) string {
	if math.IsNaN(value) {
		return "NAN"
	}
	if math.IsInf(value, 1) {
		return "INF"
	}
	if math.IsInf(value, -1) {
		return "-INF"
	}
	if precision == 0 {
		precision = 14
	}
	if precision != -1 {
		formatted := strconv.FormatFloat(value, 'g', precision, 64)
		if !strings.Contains(formatted, "e") {
			return formatted
		}
		parts := strings.Split(formatted, "e")
		if !strings.Contains(parts[0], ".") {
			parts[0] += ".0"
		}
		exponent, _ := strconv.Atoi(parts[1])
		return fmt.Sprintf("%sE%+d", parts[0], exponent)
	}
	abs := math.Abs(value)
	if abs != 0 && (abs < 1e-4 || abs >= 1e17) {
		parts := strings.Split(strconv.FormatFloat(value, 'e', -1, 64), "e")
		if !strings.Contains(parts[0], ".") {
			parts[0] += ".0"
		}
		exponent, _ := strconv.Atoi(parts[1])
		return fmt.Sprintf("%sE%+d", parts[0], exponent)
	}
	return strconv.FormatFloat(value, 'f', -1, 64)
}
