package ui

import "testing"

func TestDesignDefaultsToClassic(t *testing.T) {
	if got := DesignOf(""); got != DesignClassic {
		t.Errorf("unset: DesignOf = %q, want classic", got)
	}
	if got := DesignOf("neon"); got != DesignClassic {
		t.Errorf("unknown: DesignOf = %q, want classic", got)
	}
	if got := DesignOf("studio"); got != DesignStudio {
		t.Errorf("studio: DesignOf = %q, want studio", got)
	}
}

func TestParseDesignRefusesUnknownAndCanonicalises(t *testing.T) {
	if d, ok := ParseDesign(" Studio "); !ok || d != DesignStudio {
		t.Errorf("ParseDesign(\" Studio \") = %q, %v; want studio, true", d, ok)
	}
	if d, ok := ParseDesign(""); !ok || d != DesignClassic {
		t.Errorf("ParseDesign(\"\") = %q, %v; want classic, true", d, ok)
	}
	if _, ok := ParseDesign("neon"); ok {
		t.Error("ParseDesign(\"neon\") accepted an unknown design")
	}
}
