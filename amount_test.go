package ifrs_test

import (
	"encoding/json"
	"errors"
	"math"
	"testing"

	ifrs "github.com/saidey/laravel-go-ifrs"
)

func amount(t testing.TB, s string) ifrs.Amount {
	t.Helper()
	a, err := ifrs.ParseAmount(s)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestAmountsAreExactAndRoundTrip(t *testing.T) {
	for _, s := range []string{"0.0000", "0.0001", "-0.0001", "83.3333", "-16.6667", "922337203685477.5807", "-922337203685477.5808"} {
		t.Run(s, func(t *testing.T) {
			a := amount(t, s)
			if a.String() != s {
				t.Fatalf("got %s", a)
			}
			data, err := json.Marshal(a)
			if err != nil {
				t.Fatal(err)
			}
			var got ifrs.Amount
			if err := json.Unmarshal(data, &got); err != nil || got != a {
				t.Fatalf("round trip: %s, %v", data, err)
			}
		})
	}
	a, err := amount(t, "0.1").Add(amount(t, "0.2"))
	if err != nil || a != amount(t, "0.3") {
		t.Fatalf("exact addition: %s, %v", a, err)
	}
}

func TestAmountRejectsLossyInputsAndOverflow(t *testing.T) {
	for _, s := range []string{"", "1.00001", "1e2", " 1", "1 ", "+1", ".5", "NaN", "1."} {
		if _, err := ifrs.ParseAmount(s); !errors.Is(err, ifrs.ErrInvalidAmount) {
			t.Fatalf("accepted %q: %v", s, err)
		}
	}
	for _, s := range []string{"922337203685477.5808", "-922337203685477.5809"} {
		if _, err := ifrs.ParseAmount(s); !errors.Is(err, ifrs.ErrOverflow) {
			t.Fatalf("overflow %q: %v", s, err)
		}
	}
	for _, pair := range [][2]ifrs.Amount{{math.MaxInt64, 1}, {math.MinInt64, -1}} {
		if _, err := pair[0].Add(pair[1]); !errors.Is(err, ifrs.ErrOverflow) {
			t.Fatalf("missing overflow: %v", err)
		}
	}
	for _, s := range []string{`1.2`, `null`, `true`, `{}`} {
		var a ifrs.Amount
		if err := json.Unmarshal([]byte(s), &a); err == nil {
			t.Fatalf("accepted JSON %s", s)
		}
	}
}

func FuzzAmountRoundTrip(f *testing.F) {
	for _, n := range []int64{0, 1, -1, math.MinInt64, math.MaxInt64} {
		f.Add(n)
	}
	f.Fuzz(func(t *testing.T, n int64) {
		s := ifrs.Amount(n).String()
		a, err := ifrs.ParseAmount(s)
		if err != nil || int64(a) != n {
			t.Fatalf("%d -> %q -> %d: %v", n, s, a, err)
		}
	})
}
