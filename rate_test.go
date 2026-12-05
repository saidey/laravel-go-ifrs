package ifrs_test

import (
	"encoding/json"
	"errors"
	"math"
	"math/big"
	"testing"

	ifrs "github.com/saidey/laravel-go-ifrs"
)

func TestRates(t *testing.T) {
	for _, s := range []string{"0.00000001", "1.00000000", "12.34567890", "92233720368.54775807"} {
		r, err := ifrs.ParseRate(s)
		if err != nil || r.String() != s {
			t.Fatalf("%q: %v %v", s, r, err)
		}
		data, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		var got ifrs.Rate
		if err := json.Unmarshal(data, &got); err != nil || got != r {
			t.Fatalf("%s: %v", data, err)
		}
	}
	for _, s := range []string{"", "0", "-1", "+1", ".1", "1.", "1e2", " 1", "1 ", "1.000000001"} {
		if _, err := ifrs.ParseRate(s); !errors.Is(err, ifrs.ErrInvalidRate) {
			t.Fatalf("%q: %v", s, err)
		}
	}
	if _, err := ifrs.ParseRate("92233720368.54775808"); !errors.Is(err, ifrs.ErrOverflow) {
		t.Fatal(err)
	}
	for _, s := range []string{`null`, `1`, `true`, `"0"`, `"invalid"`, `"1`} {
		r := ifrs.Rate(123456789)
		if err := json.Unmarshal([]byte(s), &r); err == nil {
			t.Fatalf("accepted %s", s)
		}
		if r != 123456789 {
			t.Fatalf("%s changed receiver to %v", s, r)
		}
	}
}

func TestMulRateVectors(t *testing.T) {
	vectors := [][3]string{
		{"0.0001", "0.5", "0.0001"}, {"-0.0001", "0.5", "-0.0001"}, {"0.0001", "0.4999", "0.0000"},
		{"1", "1", "1.0000"}, {"0", "1", "0.0000"}, {"1", "2", "2.0000"}, {"-1", "2", "-2.0000"},
		{"10", "1.25", "12.5000"}, {"-10", "1.25", "-12.5000"}, {"100", "0.01", "1.0000"},
		{"1", "0.00000001", "0.0000"}, {"10000", "0.00000001", "0.0001"}, {"1", "1.23456789", "1.2346"},
		{"-1", "1.23456789", "-1.2346"}, {"2", "1.23456789", "2.4691"}, {"1", "1.23455", "1.2346"},
		{"-1", "1.23455", "-1.2346"}, {"1", "1.23454", "1.2345"}, {"5", "0.1", "0.5000"},
		{"3", "0.33333333", "1.0000"}, {"999.9999", "1", "999.9999"}, {"0.0003", "0.5", "0.0002"},
	}
	for _, v := range vectors {
		r, err := ifrs.ParseRate(v[1])
		if err != nil {
			t.Fatal(err)
		}
		got, err := amount(t, v[0]).MulRate(r)
		if err != nil || got.String() != v[2] {
			t.Errorf("%v: %s %v", v, got, err)
		}
	}
	for _, a := range []ifrs.Amount{math.MaxInt64, math.MinInt64} {
		got, err := a.MulRate(ifrs.Rate(100000000))
		if err != nil || got != a {
			t.Errorf("%d at rate 1: got %d, error %v", a, got, err)
		}
		if _, err := a.MulRate(ifrs.Rate(200000000)); !errors.Is(err, ifrs.ErrOverflow) {
			t.Fatal(err)
		}
	}
	for _, v := range []struct{ amount, rate int64 }{
		{100000002, 9223371852387338760},
		{-100000002, 9223371852387338761},
	} {
		if _, err := ifrs.Amount(v.amount).MulRate(ifrs.Rate(v.rate)); !errors.Is(err, ifrs.ErrOverflow) {
			t.Errorf("%v: expected rounding overflow, got %v", v, err)
		}
	}
	for _, r := range []ifrs.Rate{0, -1} {
		if _, err := ifrs.Amount(1).MulRate(r); !errors.Is(err, ifrs.ErrInvalidRate) {
			t.Fatal(err)
		}
	}
}

func TestRoundHalfUp(t *testing.T) {
	for _, v := range [][3]string{{"0.00005", "4", "0.0001"}, {"-0.00005", "4", "-0.0001"}, {"0.00004999", "4", "0.0000"}, {"-9.99", "0", "-10"}, {"0001.2", "4", "1.2000"}, {"-0.001", "2", "0.00"}, {"-0.00", "4", "0.0000"}, {"0001.23455", "4", "1.2346"}, {"9223372036854775808.12345", "4", "9223372036854775808.1235"}, {"9.99995", "4", "10.0000"}, {"-999999999999999999999.99995", "4", "-1000000000000000000000.0000"}} {
		places := 4
		if v[1] == "0" {
			places = 0
		}
		if v[1] == "2" {
			places = 2
		}
		got, err := ifrs.RoundHalfUp(v[0], places)
		if err != nil || got != v[2] {
			t.Errorf("%v: %s %v", v, got, err)
		}
	}
	for _, s := range []string{"", ".5", "1.", "+1", "1e2", " 1"} {
		if _, err := ifrs.RoundHalfUp(s, 2); err == nil {
			t.Fatal(s)
		}
	}
	if _, err := ifrs.RoundHalfUp("1", -1); err == nil {
		t.Fatal("negative places")
	}
}

func FuzzMulRate(f *testing.F) {
	for _, v := range [][2]int64{{1, 50000000}, {-1, 50000000}, {math.MaxInt64, 100000001}, {math.MinInt64, 1}} {
		f.Add(v[0], v[1])
	}
	f.Fuzz(func(t *testing.T, a, r int64) {
		if r <= 0 {
			return
		}
		product := new(big.Rat).Mul(new(big.Rat).SetInt64(a), new(big.Rat).SetFrac(big.NewInt(r), big.NewInt(100000000)))
		// FloatString rounds rational ties away from zero.
		expected, ok := new(big.Int).SetString(product.FloatString(0), 10)
		if !ok {
			t.Fatal("invalid rational result")
		}
		got, err := ifrs.Amount(a).MulRate(ifrs.Rate(r))
		if !expected.IsInt64() {
			if !errors.Is(err, ifrs.ErrOverflow) {
				t.Fatalf("expected overflow: %v", err)
			}
			return
		}
		if err != nil || int64(got) != expected.Int64() {
			t.Fatalf("%d * %d: got %d, want %s: %v", a, r, got, expected, err)
		}
	})
}
