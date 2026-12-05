package ifrs

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"strconv"
	"strings"
)

// Rate stores hundred-millionths of an exchange rate. Construct it with ParseRate.
type Rate int64

var (
	// ErrInvalidRate indicates that a rate is invalid or not positive.
	ErrInvalidRate = errors.New("ifrs: invalid rate")
	// ErrInvalidDecimal indicates that a decimal or its requested precision is invalid.
	ErrInvalidDecimal = errors.New("ifrs: invalid decimal")
	ratePattern       = regexp.MustCompile(`^[0-9]+(?:\.[0-9]{1,8})?$`)
	decimalPattern    = regexp.MustCompile(`^-?[0-9]+(?:\.[0-9]+)?$`)
)

// ParseRate parses a positive decimal rate without rounding.
func ParseRate(s string) (Rate, error) {
	if !ratePattern.MatchString(s) {
		return 0, fmt.Errorf("%w: %q", ErrInvalidRate, s)
	}
	parts := strings.SplitN(s, ".", 2)
	fraction := ""
	if len(parts) == 2 {
		fraction = parts[1]
	}
	n, err := strconv.ParseInt(parts[0]+fraction+strings.Repeat("0", 8-len(fraction)), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%w: %q", ErrOverflow, s)
	}
	if n <= 0 {
		return 0, fmt.Errorf("%w: %q", ErrInvalidRate, s)
	}
	return Rate(n), nil
}

// String formats a rate with exactly eight fractional digits.
func (r Rate) String() string {
	s := strconv.FormatInt(int64(r), 10)
	sign := ""
	if strings.HasPrefix(s, "-") {
		sign, s = "-", s[1:]
	}
	if len(s) < 9 {
		s = strings.Repeat("0", 9-len(s)) + s
	}
	return sign + s[:len(s)-8] + "." + s[len(s)-8:]
}

// MarshalJSON encodes the rate as a decimal string.
func (r Rate) MarshalJSON() ([]byte, error) { return json.Marshal(r.String()) }

// UnmarshalJSON accepts only positive decimal strings.
func (r *Rate) UnmarshalJSON(data []byte) error {
	if len(data) == 0 || data[0] != '"' {
		return ErrInvalidRate
	}
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	value, err := ParseRate(s)
	if err != nil {
		return err
	}
	*r = value
	return nil
}

// MulRate multiplies an amount by a positive rate and rounds half-up to four places.
func (a Amount) MulRate(r Rate) (Amount, error) {
	if r <= 0 {
		return 0, ErrInvalidRate
	}
	product := new(big.Int).Mul(big.NewInt(int64(a)), big.NewInt(int64(r)))
	negative := product.Sign() < 0
	product.Abs(product)
	quotient, remainder := new(big.Int), new(big.Int)
	quotient.QuoRem(product, big.NewInt(100000000), remainder)
	if remainder.Int64() >= 50000000 {
		quotient.Add(quotient, big.NewInt(1))
	}
	if negative {
		quotient.Neg(quotient)
	}
	if !quotient.IsInt64() {
		return 0, ErrOverflow
	}
	return Amount(quotient.Int64()), nil
}

// RoundHalfUp rounds a decimal string to places fractional digits, with ties away from zero.
func RoundHalfUp(decimal string, places int) (string, error) {
	if places < 0 || !decimalPattern.MatchString(decimal) {
		return "", ErrInvalidDecimal
	}
	negative := strings.HasPrefix(decimal, "-")
	s := strings.TrimPrefix(decimal, "-")
	parts := strings.SplitN(s, ".", 2)
	fraction := ""
	if len(parts) == 2 {
		fraction = parts[1]
	}
	// Avoid allocating an extra digit when no rounding is needed.
	if places >= len(fraction) {
		whole := strings.TrimLeft(parts[0], "0")
		if whole == "" {
			whole = "0"
		}
		fraction += strings.Repeat("0", places-len(fraction))
		result := whole
		if places > 0 {
			result += "." + fraction
		}
		if negative && strings.Trim(result, "0.") != "" {
			result = "-" + result
		}
		return result, nil
	}
	digits := parts[0] + fraction[:places]
	n, _ := new(big.Int).SetString(digits, 10)
	if fraction[places] >= '5' {
		n.Add(n, big.NewInt(1))
	}
	result := n.String()
	if places > 0 {
		if len(result) <= places {
			result = strings.Repeat("0", places+1-len(result)) + result
		}
		result = result[:len(result)-places] + "." + result[len(result)-places:]
	}
	if negative && n.Sign() != 0 {
		result = "-" + result
	}
	return result, nil
}
