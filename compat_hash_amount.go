package ifrs

import (
	"fmt"
	"math/big"
	"math/bits"
	"regexp"
	"strings"
)

// The smallest binary64 rounding midpoint is 2^-1075. Its exact decimal
// needs 1075 fractional digits, plus room for the sign, leading zero, and dot.
const maxCompatLedgerAmountLength = 1075 + 3

var compatLedgerAmountPattern = regexp.MustCompile(`^-?[0-9]+(?:\.[0-9]+)?$`)

// phpLedgerAmountString reproduces implode's conversion of floatval(amount).
// It rounds the exact fraction to PHP's binary64 value with integer arithmetic,
// then formats that value with zend_gcvt's precision and notation rules.
func phpLedgerAmountString(amount string, precision int) (string, error) {
	if precision < -1 {
		return "", fmt.Errorf("ifrs: invalid ledger hash precision %d", precision)
	}
	if len(amount) > maxCompatLedgerAmountLength || !compatLedgerAmountPattern.MatchString(amount) {
		return "", ErrInvalidAmount
	}
	if precision == 0 {
		precision = 14
	}
	sign := ""
	if amount[0] == '-' {
		sign, amount = "-", amount[1:]
	}
	value, _ := new(big.Rat).SetString(amount)
	binary := roundCompatBinary(value.Num(), value.Denom())
	if binary.exponent > 971 { // Beyond the largest finite binary64 exponent with a 53-bit significand.
		return "", ErrInvalidAmount
	}
	if binary.significand == 0 {
		return sign + "0", nil
	}

	coefficient, scale := binary.decimal()
	digits := len(coefficient.String())
	if precision == -1 {
		coefficient, scale = binary.shortestDecimal(coefficient, scale, digits)
		precision = 17
	} else if digits > precision {
		discard := digits - precision
		coefficient = roundCompatQuotient(coefficient, compatPower(10, discard))
		scale -= discard
	}
	digitString := coefficient.String()
	point := len(digitString) - scale
	digitString = strings.TrimRight(digitString, "0")
	if point > precision || point < -3 {
		fraction := digitString[1:]
		if fraction == "" {
			fraction = "0"
		}
		return fmt.Sprintf("%s%s.%sE%+d", sign, digitString[:1], fraction, point-1), nil
	}
	return sign + compatPlainDecimal(digitString, point), nil
}

// compatBinary represents a nonnegative binary64 value as significand × 2^exponent.
type compatBinary struct {
	significand uint64
	exponent    int
}

func roundCompatBinary(numerator, denominator *big.Int) compatBinary {
	if numerator.Sign() == 0 {
		return compatBinary{}
	}
	// Find the leading bit of the fraction and align the 53-bit significand.
	// Subnormal values share the smallest exponent.
	leading := numerator.BitLen() - denominator.BitLen()
	if leading >= 0 {
		if numerator.Cmp(new(big.Int).Lsh(denominator, uint(leading))) < 0 {
			leading--
		}
	} else if new(big.Int).Lsh(numerator, uint(-leading)).Cmp(denominator) < 0 {
		leading--
	}
	exponent := max(leading-52, -1074)
	if exponent >= 0 {
		denominator = new(big.Int).Lsh(denominator, uint(exponent))
	} else {
		numerator = new(big.Int).Lsh(numerator, uint(-exponent))
	}
	significand := roundCompatQuotient(numerator, denominator).Uint64()
	if significand == 1<<53 {
		significand >>= 1
		exponent++
	}
	return compatBinary{significand, exponent}
}

func roundCompatQuotient(numerator, denominator *big.Int) *big.Int {
	quotient, remainder := new(big.Int), new(big.Int)
	quotient.QuoRem(numerator, denominator, remainder)
	half := remainder.Lsh(remainder, 1).Cmp(denominator)
	if half > 0 || half == 0 && quotient.Bit(0) == 1 {
		quotient.Add(quotient, big.NewInt(1))
	}
	return quotient
}

// decimal returns a terminating decimal as coefficient × 10^-scale.
func (b compatBinary) decimal() (coefficient *big.Int, scale int) {
	if b.exponent >= 0 {
		coefficient = new(big.Int).SetUint64(b.significand)
		return coefficient.Lsh(coefficient, uint(b.exponent)), 0
	}
	reduce := min(-b.exponent, bits.TrailingZeros64(b.significand))
	scale = -b.exponent - reduce
	coefficient = new(big.Int).SetUint64(b.significand >> reduce)
	return coefficient.Mul(coefficient, compatPower(5, scale)), scale
}

func (b compatBinary) shortestDecimal(exact *big.Int, scale, digits int) (*big.Int, int) {
	one := big.NewInt(1)
	for discard := digits - 1; discard > 0; discard-- {
		divisor := compatPower(10, discard)
		candidateScale := scale - discard
		nearest := roundCompatQuotient(exact, divisor)
		if b.matchesDecimal(nearest, candidateScale) {
			return nearest, candidateScale
		}

		// At a power of two the round-trip interval can be asymmetric.
		// Check the adjacent decimal on the other side of the exact value.
		if new(big.Int).Mul(nearest, divisor).Cmp(exact) > 0 {
			nearest.Sub(nearest, one)
		} else {
			nearest.Add(nearest, one)
		}
		if b.matchesDecimal(nearest, candidateScale) {
			return nearest, candidateScale
		}
	}
	return exact, scale
}

func (b compatBinary) matchesDecimal(coefficient *big.Int, scale int) bool {
	if scale >= 0 {
		return b == roundCompatBinary(coefficient, compatPower(10, scale))
	}
	numerator := new(big.Int).Mul(coefficient, compatPower(10, -scale))
	return b == roundCompatBinary(numerator, big.NewInt(1))
}

func compatPower(base int64, exponent int) *big.Int {
	return new(big.Int).Exp(big.NewInt(base), big.NewInt(int64(exponent)), nil)
}

func compatPlainDecimal(digits string, point int) string {
	switch {
	case point <= 0:
		return "0." + strings.Repeat("0", -point) + digits
	case point >= len(digits):
		return digits + strings.Repeat("0", point-len(digits))
	default:
		return digits[:point] + "." + digits[point:]
	}
}
