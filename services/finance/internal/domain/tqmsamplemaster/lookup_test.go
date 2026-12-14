package tqmsamplemaster

import "testing"

func TestParseCategory(t *testing.T) {
	if c, err := ParseCategory("CURRENCY"); err != nil || c != CategoryCurrency {
		t.Fatalf("CURRENCY: %v %v", c, err)
	}
	for _, bad := range []string{"currency", "", "NOPE"} {
		if _, err := ParseCategory(bad); err == nil {
			t.Errorf("ParseCategory(%q) should fail", bad)
		}
	}
}

func TestNewLookupRejectsCurrency(t *testing.T) {
	if _, err := NewLookup("CURRENCY", "EUR", "Euro", 0, "u"); err == nil {
		t.Fatal("CURRENCY lookups are managed by the legacy import")
	}
	l, err := NewLookup("POLYMER", " pet ", " Polyester ", 1, "u")
	if err != nil || l.Code != "PET" || l.Name != "Polyester" || !l.IsActive {
		t.Fatalf("got %+v %v", l, err)
	}
}
