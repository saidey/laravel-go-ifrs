package ifrs

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// Amount stores ten-thousandths of a currency unit, matching the upstream
// examples' four decimal places. Construct it with ParseAmount, not a float.
// Its range is -922337203685477.5808 through 922337203685477.5807.
type Amount int64

var (
	ErrInvalidAmount = errors.New("ifrs: invalid amount")
	ErrOverflow      = errors.New("ifrs: amount overflow")
	amountPattern    = regexp.MustCompile(`^-?[0-9]+(?:\.[0-9]{1,4})?$`)
)

// ParseAmount parses a decimal string without rounding. Exponents, whitespace,
// and more than four fractional digits are rejected.
func ParseAmount(s string) (Amount, error) {
	if len(s) > 30 || !amountPattern.MatchString(s) {
		return 0, fmt.Errorf("%w: %q", ErrInvalidAmount, s)
	}
	parts := strings.SplitN(s, ".", 2)
	fraction := ""
	if len(parts) == 2 {
		fraction = parts[1]
	}
	digits := parts[0] + fraction + strings.Repeat("0", 4-len(fraction))
	n, err := strconv.ParseInt(digits, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%w: %q", ErrOverflow, s)
	}
	return Amount(n), nil
}

// String formats an amount with exactly four fractional digits.
func (a Amount) String() string {
	s := strconv.FormatInt(int64(a), 10)
	sign := ""
	if strings.HasPrefix(s, "-") {
		sign, s = "-", s[1:]
	}
	if len(s) < 5 {
		s = strings.Repeat("0", 5-len(s)) + s
	}
	return sign + s[:len(s)-4] + "." + s[len(s)-4:]
}

// Add returns an exact sum or ErrOverflow.
func (a Amount) Add(b Amount) (Amount, error) {
	if (b > 0 && a > Amount(math.MaxInt64)-b) || (b < 0 && a < Amount(math.MinInt64)-b) {
		return 0, ErrOverflow
	}
	return a + b, nil
}

// MarshalJSON encodes a decimal string so JavaScript clients retain precision.
func (a Amount) MarshalJSON() ([]byte, error) { return json.Marshal(a.String()) }

// UnmarshalJSON accepts only decimal strings, never JSON numbers or null.
func (a *Amount) UnmarshalJSON(data []byte) error {
	if len(data) == 0 || data[0] != '"' {
		return ErrInvalidAmount
	}
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	value, err := ParseAmount(s)
	if err != nil {
		return err
	}
	*a = value
	return nil
}
