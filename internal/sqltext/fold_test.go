package sqltext

import "testing"

func TestFoldASCII(t *testing.T) {
	// Dotless i, long s, the Kelvin sign and É fold in Unicode, not here.
	const mixed = "aZ_9$ \u0131\u017f\u212a\u00c9\u00e9"
	if got, want := UpperASCII(mixed), "AZ_9$ \u0131\u017f\u212a\u00c9\u00e9"; got != want {
		t.Errorf("UpperASCII: %q, want %q", got, want)
	}
	if got, want := LowerASCII(mixed), "az_9$ \u0131\u017f\u212a\u00c9\u00e9"; got != want {
		t.Errorf("LowerASCII: %q, want %q", got, want)
	}
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"", "", true},
		{"InTo", "iNtO", true},
		{"into", "int", false},
		{"[", "{", false}, // 0x20 apart, but no letters
		{"@", "`", false},
		{"\u0131nto", "INTO", false},
		{"\u017felect", "SELECT", false},
		{"\u212a", "k", false},
		{"\u00e9", "\u00c9", false},
		{"A\u00e9", "a\u00e9", true},
	} {
		if got := EqualFoldASCII(c.a, c.b); got != c.want {
			t.Errorf("EqualFoldASCII(%q, %q) = %v", c.a, c.b, got)
		}
	}
}
