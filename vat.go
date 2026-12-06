package ifrs

import (
	"fmt"
	"math/big"
)

// CalculateLineVAT computes per-VAT tax amounts for a positive line amount,
// matching eloquent-ifrs LineItem::applyVats() with four-decimal-place
// half-up rounding at the storage boundary.
func CalculateLineVAT(base Amount, vats []VAT, inclusive, compound bool) ([]Amount, error) {
	if base <= 0 {
		return nil, fmt.Errorf("%w: line amount must be positive", ErrInvalid)
	}
	if len(vats) == 0 {
		if inclusive || compound {
			return nil, fmt.Errorf("%w: VAT flags require at least one VAT", ErrInvalid)
		}
		return nil, nil
	}
	if inclusive && compound {
		return nil, fmt.Errorf("%w: VAT inclusive lines cannot have compound VAT", ErrInvalid)
	}
	if inclusive && len(vats) > 1 {
		return nil, fmt.Errorf("%w: VAT inclusive lines cannot have more than one VAT", ErrInvalid)
	}

	itemAmount := base
	taxes := make([]Amount, len(vats))
	for i, vat := range vats {
		if vat.Rate < 0 {
			return nil, fmt.Errorf("%w: VAT rate cannot be negative", ErrInvalid)
		}
		if vat.Rate == 0 && compound {
			return nil, fmt.Errorf("%w: zero-rated VAT cannot be applied to a compound VAT line", ErrInvalid)
		}
		if vat.Rate == 0 {
			taxes[i] = 0
			continue
		}
		var tax Amount
		var err error
		if inclusive {
			tax, err = calculateInclusiveVAT(itemAmount, vat.Rate)
		} else {
			tax, err = calculateExclusiveVAT(itemAmount, vat.Rate)
		}
		if err != nil {
			return nil, err
		}
		taxes[i] = tax
		if compound {
			itemAmount, err = itemAmount.Add(tax)
			if err != nil {
				return nil, err
			}
		}
	}
	return taxes, nil
}

func calculateExclusiveVAT(base, rate Amount) (Amount, error) {
	// base and rate each have 4 decimal places; rate is a percentage (/ 100),
	// so the divisor is 100 * 10^4 = 1_000_000.
	product := new(big.Int).Mul(big.NewInt(int64(base)), big.NewInt(int64(rate)))
	return divideHalfUp(product, big.NewInt(1_000_000))
}

func calculateInclusiveVAT(base, rate Amount) (Amount, error) {
	// base - base / (1 + rate/100) = base * rate / (100 + rate).
	// In 4-decimal-place scaled units, (100 + rate) is 1_000_000 + rate.
	product := new(big.Int).Mul(big.NewInt(int64(base)), big.NewInt(int64(rate)))
	divisor := big.NewInt(1_000_000 + int64(rate))
	return divideHalfUp(product, divisor)
}

func divideHalfUp(numerator, divisor *big.Int) (Amount, error) {
	quotient, remainder := new(big.Int), new(big.Int)
	quotient.QuoRem(numerator, divisor, remainder)
	twiceRem := new(big.Int).Lsh(remainder, 1)
	if twiceRem.Cmp(divisor) >= 0 {
		quotient.Add(quotient, big.NewInt(1))
	}
	if !quotient.IsInt64() {
		return 0, ErrOverflow
	}
	return Amount(quotient.Int64()), nil
}
