package ifrs

import (
	"math"
	"testing"
	"time"
)

func TestPHPFloatString(t *testing.T) {
	for _, v := range []struct {
		value float64
		want  string
	}{
		{0, "0"}, {math.Copysign(0, -1), "-0"}, {-42.25, "-42.25"}, {1e-4, "0.0001"}, {1e-5, "1.0E-5"}, {1e16, "10000000000000000"}, {1e17, "1.0E+17"}, {1e25, "1.0E+25"}, {1.2345678901234567, "1.2345678901234567"}, {math.Inf(1), "INF"}, {math.Inf(-1), "-INF"}, {math.NaN(), "NAN"},
	} {
		if got := phpFloatString(v.value); got != v.want {
			t.Errorf("%v: got %q, want %q", v.value, got, v.want)
		}
	}
}

// PHP oracle (literal inputs only): docker run --rm php:8.5-cli php -d precision=-1 -d error_reporting=0 -r '$rows=[[1,2,3,null,4,5,null,"2024-01-02 00:00:00","D",floatval(12.5),"2024-01-02 03:04:05","test-key"],[1,2,3,6,5,4,7,"2024-01-03 00:00:00","C",floatval(-42.25),"2024-01-03 04:05:06","test-key"],[9,8,7,null,6,5,null,"2024-02-01 00:00:00","D",floatval(1e25),"2024-02-01 01:02:03","test-key"],[9,8,7,null,6,5,null,"2024-02-01 00:00:00","\xE9",floatval(1e-5),"2024-02-01 01:02:03","test-key"]]; foreach($rows as $r){$s=utf8_encode(implode($r)); echo bin2hex($s)," ",hash("sha256",$s)," ",hash("sha512",$s),"\n";} $r=$rows[1];$r[11]=hash("sha256",utf8_encode(implode($rows[0])));$s=utf8_encode(implode($r));echo bin2hex($s)," ",hash("sha256",$s),"\n";'
// SHA-1 and MD5 oracle: docker run --rm php:8.5-cli php -d precision=-1 -d error_reporting=0 -r '$s=utf8_encode(implode([1,2,3,null,4,5,null,"2024-01-02 00:00:00","D",floatval(12.5),"2024-01-02 03:04:05","test-key"]));echo hash("sha1",$s)," ",hash("md5",$s),"\n";'
func TestCompatLedgerHash(t *testing.T) {
	date := func(s string) time.Time {
		v, err := time.Parse("2006-01-02 15:04:05", s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	id := func(v int64) *int64 { return &v }
	first := CompatLedgerRow{1, 2, 3, nil, 4, 5, nil, date("2024-01-02 00:00:00"), "D", 12.5, date("2024-01-02 03:04:05")}
	second := CompatLedgerRow{1, 2, 3, id(6), 5, 4, id(7), date("2024-01-03 00:00:00"), "C", -42.25, date("2024-01-03 04:05:06")}
	large := CompatLedgerRow{9, 8, 7, nil, 6, 5, nil, date("2024-02-01 00:00:00"), "D", 1e25, date("2024-02-01 01:02:03")}
	latin := large
	latin.EntryType = "\xe9"
	latin.Amount = 1e-5
	firstHash := "5f397371b0d9da83bfe582f11c5a5fa10bc5b4b6137fa8702b2b29b704a7a224"
	for _, v := range []struct {
		name, algo, prev string
		row              CompatLedgerRow
		serialized, hash string
	}{
		{"first", "", "test-key", first, "123452024-01-02 00:00:00D12.52024-01-02 03:04:05test-key", firstHash},
		{"negative", "sha256", "test-key", second, "12365472024-01-03 00:00:00C-42.252024-01-03 04:05:06test-key", "06bdecae01e49ee0232cfc39509f3b76a9b908f5c1dd7463b96d0d4ea101f10f"},
		{"chain", "sha256", firstHash, second, "12365472024-01-03 00:00:00C-42.252024-01-03 04:05:06" + firstHash, "0901c0f5ce0fe2932462dfc3aaf34956693de88e4ccac0d74252da491bb53281"},
		{"large", "sha256", "test-key", large, "987652024-02-01 00:00:00D1.0E+252024-02-01 01:02:03test-key", "1adf903ce8d27cf6cde6daff3893a0512c7fed8e2d76bf15667184bbe3fccee7"},
		{"latin", "sha256", "test-key", latin, "987652024-02-01 00:00:00é1.0E-52024-02-01 01:02:03test-key", "6e37f98c4fa01b2c2f8d781de40220ae3416af51932b5b86e103f1e32865866e"},
		{"sha1", "sha1", "test-key", first, "123452024-01-02 00:00:00D12.52024-01-02 03:04:05test-key", "739f635f472b2f9365a87f73e7d44ad73c6a3b1a"},
		{"md5", "md5", "test-key", first, "123452024-01-02 00:00:00D12.52024-01-02 03:04:05test-key", "2463dde7128c023ee95d596cdc15bd98"},
		{"sha512", "sha512", "test-key", first, "123452024-01-02 00:00:00D12.52024-01-02 03:04:05test-key", "ef9a7f661f6eb7b9f6d524420f78d4993297dbeaec7f6092c182ef3921b0ddcc99709beae21f2771094c26b137deb303471af5f91dff5ed29e4b50b8cf56b283"},
	} {
		t.Run(v.name, func(t *testing.T) {
			if got := compatLedgerString(v.prev, v.row); got != v.serialized {
				t.Errorf("serialized %q, want %q", got, v.serialized)
			}
			got, err := CompatLedgerHash(v.algo, v.prev, v.row)
			if err != nil || got != v.hash {
				t.Errorf("hash %q, error %v; want %q", got, err, v.hash)
			}
		})
	}
	if _, err := CompatLedgerHash("unknown", "test-key", first); err == nil {
		t.Error("unsupported algorithm accepted")
	}
}
