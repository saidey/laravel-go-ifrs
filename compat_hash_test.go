package ifrs

import (
	"math"
	"testing"
	"time"
)

// PHP oracle: docker run --rm php:8.5-cli php -d precision=14 -r '$v=[100.0,12.5,-12.5,0.1+0.2,1e15,1e14,99999999999999.0,123456789012345678.0,0.0001,0.00001,-0.0,1234567890.1234];foreach($v as $x){echo (string)$x,"|";}'
func TestPHPFloatString(t *testing.T) {
	for _, v := range []struct {
		value     float64
		precision int
		want      string
	}{
		{100, 14, "100"}, {12.5, 14, "12.5"}, {-12.5, 14, "-12.5"}, {0.1 + 0.2, 14, "0.3"}, {1e15, 14, "1.0E+15"}, {1e14, 14, "1.0E+14"}, {99999999999999.0, 14, "99999999999999"}, {123456789012345678.0, 14, "1.2345678901235E+17"}, {1e-4, 14, "0.0001"}, {1e-5, 14, "1.0E-5"}, {math.Copysign(0, -1), 14, "-0"}, {1234567890.1234, 14, "1234567890.1234"},
		{1e14, 0, "1.0E+14"}, {1e14, -1, "100000000000000"}, {1e17, -1, "1.0E+17"}, {1.2345678901234567, -1, "1.2345678901234567"}, {1e-5, -1, "1.0E-5"}, {math.Inf(1), 14, "INF"}, {math.Inf(-1), 14, "-INF"}, {math.NaN(), 14, "NAN"},
		{12345, 3, "1.23E+4"},
	} {
		if got := phpFloatString(v.value, v.precision); got != v.want {
			t.Errorf("%v precision %d: got %q, want %q", v.value, v.precision, got, v.want)
		}
	}
}

// PHP oracle (literal inputs only): docker run --rm php:8.5-cli php -d precision=14 -d error_reporting=0 -r '$rows=[[1,2,3,null,4,5,null,"2024-01-02 00:00:00","D",floatval(12.5),"2024-01-02 03:04:05","test-key"],[1,2,3,6,5,4,7,"2024-01-03 00:00:00","C",floatval(-42.25),"2024-01-03 04:05:06","test-key"],[9,8,7,null,6,5,null,"2024-02-01 00:00:00","D",floatval(1e25),"2024-02-01 01:02:03","test-key"],[9,8,7,null,6,5,null,"2024-02-01 00:00:00","\xE9",floatval(1e-5),"2024-02-01 01:02:03","test-key"]]; foreach($rows as $r){$s=utf8_encode(implode($r)); echo bin2hex($s)," ",hash("sha256",$s)," ",hash("sha512",$s),"\n";} $r=$rows[1];$r[11]=hash("sha256",utf8_encode(implode($rows[0])));$s=utf8_encode(implode($r));echo bin2hex($s)," ",hash("sha256",$s),"\n";'
// SHA-1 and MD5 oracle: docker run --rm php:8.5-cli php -d precision=14 -d error_reporting=0 -r '$s=utf8_encode(implode([1,2,3,null,4,5,null,"2024-01-02 00:00:00","D",floatval(12.5),"2024-01-02 03:04:05","test-key"]));echo hash("sha1",$s)," ",hash("md5",$s),"\n";'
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
			if got := compatLedgerString(v.prev, v.row, 0); got != v.serialized {
				t.Errorf("serialized %q, want %q", got, v.serialized)
			}
			got, err := CompatLedgerHash(CompatHashOptions{Algorithm: v.algo}, v.prev, v.row)
			if err != nil || got != v.hash {
				t.Errorf("hash %q, error %v; want %q", got, err, v.hash)
			}
		})
	}
	// PHP oracle: docker run --rm php:8.5-cli php -d error_reporting=0 -r 'foreach([14,-1,3] as $p){ini_set("precision",$p);$r=[1,2,3,null,4,5,null,"2024-01-02 00:00:00","D",1e14,"2024-01-02 03:04:05","test-key"];echo hash("sha256",utf8_encode(implode($r))),"\n";}'
	precisionRow := first
	precisionRow.Amount = 1e14
	for _, v := range []struct {
		precision int
		want      string
	}{
		{0, "9a3655c61fb8cda1d5bd230dbc3f29010a691fa45f1f515cd30888055fdc97bf"},
		{-1, "e997ae4959327d9ab6177a7706815a629aaf2a2abdb9da2eaff315616d9d90fd"},
		{3, "9a3655c61fb8cda1d5bd230dbc3f29010a691fa45f1f515cd30888055fdc97bf"},
	} {
		got, err := CompatLedgerHash(CompatHashOptions{Precision: v.precision}, "test-key", precisionRow)
		if err != nil || got != v.want {
			t.Errorf("precision %d: hash %q, error %v; want %q", v.precision, got, err, v.want)
		}
	}
	if _, err := CompatLedgerHash(CompatHashOptions{Algorithm: "unknown"}, "test-key", first); err == nil {
		t.Error("unsupported algorithm accepted")
	}
}
