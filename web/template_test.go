package web

// The overview's insight strip is a row of buttons. A button that carries a measure name but no
// destination is a dead control; keep the destination in the template so every rendered insight
// opens the same measure page as its tile.

import (
	"bytes"
	"testing"
)

func TestOverviewInsightButtonsCarryTheirMeasureLink(t *testing.T) {
	b, err := FS.ReadFile("templates/overview.html")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(b, []byte(`class="insight {{.Tone}}" data-measure="{{.Measure}}" {{navattr .Href}}`)) {
		t.Fatal("an insight button has no measure destination")
	}
}

func TestArtifactSessionsLinkIsNotTheSameTable(t *testing.T) {
	b, err := FS.ReadFile("templates/artifact.html")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(b, []byte("Sessions with this artifact")) {
		t.Fatal("the artifact page still promises a session list that does not exist")
	}
	if !bytes.Contains(b, []byte("Sessions by artifact")) {
		t.Fatal("the artifact page lost its sessions destination")
	}
}
