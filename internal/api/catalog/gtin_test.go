package catalog

import "testing"

func TestManufacturerGTIN(t *testing.T) {
	shop := "200000000001"
	shop += string(rune('0' + ean13Check(shop)))
	for code, want := range map[string]string{
		"4006381333931":  "4006381333931",  // EAN-13
		"036000291452":   "036000291452",   // UPC-A
		"96385074":       "96385074",       // EAN-8
		"10614141000415": "10614141000415", // GTIN-14
		"4006381333932":  "",               // wrong check digit
		"KM-SBB0610-60":  "",
		"":               "",
		shop:             "", // a code this shop made itself
	} {
		if got := manufacturerGTIN(code); got != want {
			t.Errorf("manufacturerGTIN(%q) = %q, want %q", code, got, want)
		}
	}
}
