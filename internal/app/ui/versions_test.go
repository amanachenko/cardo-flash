package ui

import "testing"

func TestInstructionFamiliesGroupNewestFirst(t *testing.T) {
	fams := instructionFamilies([]string{"acme-standards-v2.md", "CLAUDE.md", "acme-standards-v3.md", "acme_standards.v1.md", "style-v10"})
	vs := fams["acme-standards.md"]
	if len(vs) != 2 || vs[0].V != 3 || vs[1].V != 2 {
		t.Fatalf("acme-standards.md family = %+v, want v3 then v2", vs)
	}
	if len(fams["acme_standards.md"]) != 1 || len(fams["style"]) != 1 {
		t.Fatalf("families = %+v", fams)
	}
	if _, _, ok := instructionVersion("CLAUDE.md"); ok {
		t.Fatal("CLAUDE.md has no version")
	}
}

func TestVersionLessComparesNumbers(t *testing.T) {
	if !versionLess("2.1.94", "2.1.101") || versionLess("2.1.101", "2.1.94") {
		t.Fatal("2.1.94 must sort before 2.1.101")
	}
}

func TestCacheOutliersNamesOnlyTheLowVersions(t *testing.T) {
	cells := map[string][]cacheSums{
		"2.1.80":  {{in: 15, read: 85}},
		"2.1.85":  {{in: 100, read: 0}},
		"2.1.101": {{}, {in: 15, read: 85}},
	}
	line, low := cacheOutliers([]string{"2.1.80", "2.1.85", "2.1.101"}, cells)
	want := "Read less from cache: <b>2.1.85</b> · <b>0%</b> cached over 100 input tokens, against <b>85%</b> for every other version over 200."
	if string(line) != want || !low["2.1.85"] || len(low) != 1 {
		t.Fatalf("got  %s %v\nwant %s", line, low, want)
	}
	cells["2.1.85"] = []cacheSums{{in: 20, read: 80}}
	if got, _ := cacheOutliers([]string{"2.1.80", "2.1.85", "2.1.101"}, cells); got != "" {
		t.Fatalf("five points apart is not an outlier: %s", got)
	}
}
