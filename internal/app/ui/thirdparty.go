package ui

import (
	"context"
	"regexp"
	"strings"

	"github.com/amanachenko/cardo-flash/internal/app/rollup"
)

// KeyThirdParty is the setting that names third-party artifacts: a pattern over artifact names,
// like org_artifacts. Empty means DefaultThirdParty.
const KeyThirdParty = "third_party_artifacts"

// DefaultThirdParty names the public services teams commonly connect Claude Code to, with any
// suffix ("stripe-docs", "github_enterprise"). The organization edits it in Settings.
const DefaultThirdParty = `^(atlassian|asana|aws|azure|bitbucket|cloudflare|context7|datadog|dbt|figma|gcp|github|gitlab|grafana|hubspot|linear|netlify|notion|pagerduty|playwright|postgres|puppeteer|sentry|slack|snowflake|stripe|supabase|vercel|zendesk)([-_].*)?$`

// ScopeThird is the label for a home-grown row whose name matches the third-party pattern. It is
// a label only: the floor reads the rollup's scope, so a third-party name below the floor folds
// into "other" exactly as a home-grown one does. A public name used by one person still points at
// that person.
const ScopeThird = "third"

// thirdPartyPattern reads the organization's pattern; empty is the default, and a pattern that
// does not compile names nothing (as a broken org pattern does).
func thirdPartyPattern(ctx context.Context, s SettingsReader) *regexp.Regexp {
	p := ""
	if s != nil {
		if v, err := s.Get(ctx, KeyThirdParty); err == nil {
			p = strings.TrimSpace(v)
		}
	}
	if p == "" {
		p = DefaultThirdParty
	}
	re, err := regexp.Compile(p)
	if err != nil {
		return nil
	}
	return re
}

// shownScope is the scope a screen labels a row with: home-grown splits into home-grown and
// third-party; every other scope is unchanged. An org rollout of a public tool stays org.
func shownScope(scope, name string, re *regexp.Regexp) string {
	if scope == rollup.ScopeHome && re != nil && re.MatchString(name) {
		return ScopeThird
	}
	return scope
}
