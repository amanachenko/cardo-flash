package ingest

// The OTLP path keeps a string only when it is shaped like a name, as the hook allowlist does:
// short, on one line. Text put in a name's place reads as missing and is never stored.

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestOTLPStoresOnlyNameShapedValues(t *testing.T) {
	w := &fakeWriter{}
	p := New(w, fakeSettings{}, &fakeClock{t: time.Unix(at, 0)}, testHasher(t))
	long := strings.Repeat("PASTED-MARKER prompt text ", 10) // 260 characters
	body := logsBytes(t, nil,
		logRecord(at*1e9,
			strKV("session.id", "sess-text"),
			strKV("event.name", "api_request"),
			strKV(AttrSurface, long),
			strKV("model", "claude-sonnet-5\nPASTED-MARKER second line"),
			strKV("skill.name", long),
			intKV("input_tokens", 10),
		),
		logRecord(at*1e9,
			strKV("session.id", "sess-names"),
			strKV("event.name", "api_request"),
			strKV(AttrSurface, "vscode"),
			strKV("model", "claude-sonnet-5"),
			strKV("skill.name", "deploy-check"),
			intKV("input_tokens", 10),
		),
	)
	if err := p.IngestLogs(context.Background(), body); err != nil {
		t.Fatalf("IngestLogs: %v", err)
	}
	stored := w.storedValues()
	for _, e := range w.signals.Events {
		stored = append(stored, e.Label)
	}
	for _, c := range w.signals.Costs {
		stored = append(stored, c.Name, c.Model)
	}
	for _, v := range stored {
		if strings.Contains(v, "PASTED-MARKER") {
			t.Errorf("stored %q: text in a name's place must read as missing", v)
		}
	}
	// The same fields, shaped like names, are kept: the check drops text, not data.
	for _, want := range []string{"vscode", "claude-sonnet-5", "deploy-check"} {
		found := false
		for _, v := range stored {
			if v == want {
				found = true
			}
		}
		if !found {
			t.Errorf("%q was not stored: a name-shaped value must be kept", want)
		}
	}
}

// A skill, plugin or subagent name never has a space in Claude Code, so a short sentence in that
// place is text, not a name: it passes the length and line checks but is still not stored. The
// real shapes, a kebab name and a plugin's plugin:skill, are kept.
func TestOTLPDropsSentencesInArtifactNames(t *testing.T) {
	w := &fakeWriter{}
	p := New(w, fakeSettings{}, &fakeClock{t: time.Unix(at, 0)}, testHasher(t))
	sentence := "fix the flaky login test PASTED-MARKER"
	body := logsBytes(t, nil,
		logRecord(at*1e9,
			strKV("session.id", "sess-sentence"),
			strKV("event.name", "api_request"),
			strKV("model", "claude-sonnet-5"),
			strKV("skill.name", sentence),
			strKV(AttrAttributedSkill, sentence),
			strKV(AttrAttributedPlugin, sentence),
			strKV(AttrAttributedSubagent, sentence),
			doubleKV("cost_usd", 0.01),
			intKV("input_tokens", 10),
		),
		logRecord(at*1e9,
			strKV("session.id", "sess-idents"),
			strKV("event.name", "api_request"),
			strKV("model", "claude-sonnet-5"),
			strKV("skill.name", "acme-plugin:deploy-check"),
			strKV(AttrAttributedPlugin, "acme-plugin"),
			strKV(AttrAttributedSubagent, "code-reviewer"),
			doubleKV("cost_usd", 0.01),
			intKV("input_tokens", 10),
		),
	)
	if err := p.IngestLogs(context.Background(), body); err != nil {
		t.Fatalf("IngestLogs: %v", err)
	}
	stored := w.storedValues()
	for _, c := range w.signals.Costs {
		stored = append(stored, c.Name)
	}
	for _, v := range stored {
		if strings.Contains(v, "PASTED-MARKER") {
			t.Errorf("stored %q: a sentence in a skill, plugin or subagent name must read as missing", v)
		}
	}
	for _, want := range []string{"acme-plugin:deploy-check", "acme-plugin", "code-reviewer"} {
		found := false
		for _, v := range stored {
			if v == want {
				found = true
			}
		}
		if !found {
			t.Errorf("%q was not stored: a real name must be kept", want)
		}
	}
}
