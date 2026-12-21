package httpd

// The Design setting (ui_design) is server-wide: classic by default, studio on request, saved from
// Settings › Server through the same POST as the other Server fields, and read by every page shell.

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func TestDesignDefaultsToClassic(t *testing.T) {
	e := newEnv(t)
	page := mustPage(t, e, "/settings")
	if !strings.Contains(page, `data-design="classic"`) {
		t.Error("unset design: <html> does not say classic")
	}
	if strings.Contains(page, "studio.css") {
		t.Error("unset design links studio.css")
	}
	if !strings.Contains(page, `name="ui_design" value="classic" checked`) {
		t.Error("unset design: Classic is not the checked option")
	}
}

func TestDesignUnknownValueFallsBackToClassic(t *testing.T) {
	e := newEnv(t)
	if err := e.store.Set(context.Background(), "ui_design", "neon", "test"); err != nil {
		t.Fatal(err)
	}
	page := mustPage(t, e, "/")
	if !strings.Contains(page, `data-design="classic"`) || strings.Contains(page, "studio.css") {
		t.Error("an unknown stored design did not fall back to classic")
	}
}

func TestDesignSavingStudioRoundTrips(t *testing.T) {
	e := newEnv(t)
	rec := e.postForm("/api/settings/server", map[string]string{"ui_design": "studio"})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("save studio: status = %d, want 303 back to Settings; body %s", rec.Code, rec.Body.String())
	}
	if got, _ := e.store.Get(context.Background(), "ui_design"); got != "studio" {
		t.Fatalf("stored ui_design = %q, want studio", got)
	}

	settings := mustPage(t, e, "/settings")
	if !strings.Contains(settings, `name="ui_design" value="studio" checked`) {
		t.Error("settings page does not check Studio after saving it")
	}
	if strings.Contains(settings, `name="ui_design" value="classic" checked`) {
		t.Error("settings page still checks Classic after saving Studio")
	}
}

func TestDesignLayoutLinksStudioOnlyForStudio(t *testing.T) {
	e := newEnv(t)
	for _, path := range []string{"/", "/settings", "/spend", "/me"} {
		page := mustPage(t, e, path)
		if !strings.Contains(page, `data-design="classic"`) || strings.Contains(page, "studio.css") {
			t.Errorf("%s in classic: want data-design=classic and no studio.css", path)
		}
	}

	if rec := e.postForm("/api/settings/server", map[string]string{"ui_design": "studio"}); rec.Code != http.StatusSeeOther {
		t.Fatalf("save studio: status = %d", rec.Code)
	}
	for _, path := range []string{"/", "/settings", "/spend", "/me"} {
		page := mustPage(t, e, path)
		if !strings.Contains(page, `<html lang="en" data-theme="light" data-design="studio">`) {
			t.Errorf("%s in studio: <html> does not carry data-design=studio", path)
		}
		if !strings.Contains(page, `<link rel="stylesheet" href="/assets/app.css"><link rel="stylesheet" href="/assets/studio.css">`) {
			t.Errorf("%s in studio: studio.css is not linked right after app.css", path)
		}
	}
}

func TestDesignRejectsUnknownValue(t *testing.T) {
	e := newEnv(t)
	if rec := e.postForm("/api/settings/server", map[string]string{"ui_design": "neon"}); rec.Code != http.StatusBadRequest {
		t.Errorf("save neon: status = %d, want 400", rec.Code)
	}
	if got, _ := e.store.Get(context.Background(), "ui_design"); got != "" {
		t.Errorf("a refused design was stored as %q", got)
	}
}

// A demo page reads the design from the live server: Settings writes never go to a demo, so a
// demo reading its own database would never see the admin's choice.
func TestDesignDemoReadsTheLiveChoice(t *testing.T) {
	demo := &UIServer{deps: UIDeps{Demo: DemoInfo{Active: true, Design: func() string { return "studio" }}}}
	if got := demo.design(); got != "studio" {
		t.Fatalf("demo design = %q, want the live studio", got)
	}
	demo.deps.Demo.Design = func() string { return "neon" }
	if got := demo.design(); got != "classic" {
		t.Fatalf("demo design for an unknown live value = %q, want classic", got)
	}
}
