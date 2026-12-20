package build

import "testing"

func TestShort(t *testing.T) {
	for version, want := range map[string]string{
		"v0.2.0":                               "v0.2.0",
		"v0.2.0+dirty":                         "source",
		"(devel)":                              "source",
		"v0.1.1-0.20261219014657-4fded9840ace": "source 4fded98",
		"v0.1.1-0.20261219014657-4fded9840ace+dirty": "source 4fded98",
	} {
		if got := Short(version); got != want {
			t.Errorf("Short(%q) = %q, want %q", version, got, want)
		}
		if got := IsRelease(version); got != (version == "v0.2.0") {
			t.Errorf("IsRelease(%q) = %v", version, got)
		}
	}
}
