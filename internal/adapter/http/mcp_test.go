package httpd

// The MCP surface at /mcp: admin token required, every v1 tool listed, and every tool on the
// designed full week returns data without naming a group below the floor (the home-grown
// 'deploy-check' used by 3 people, the 3-person 'Data' team) or any pseudonym.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	adaptermcp "github.com/amanachenko/cardo-flash/internal/adapter/mcp"
)

const initBody = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}`

func TestMCPRequiresAdminToken(t *testing.T) {
	e := newEnv(t)
	for _, auth := range []string{"", "Bearer wrong-token"} {
		req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(initBody))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		rec := e.raw(req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("auth %q: status %d, want 401", auth, rec.Code)
		}
	}
	// With the token the same request initializes.
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(initBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+testToken)
	rec := e.raw(req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"cardo-flash"`) {
		t.Fatalf("with token: status %d body %s", rec.Code, rec.Body.String())
	}
}

// bearerRT adds the admin bearer token to every request the MCP client sends.
type bearerRT struct{ token string }

func (b bearerRT) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r)
}

func mcpSession(t *testing.T, e *env) *sdk.ClientSession {
	t.Helper()
	srv := httptest.NewServer(e.mux)
	t.Cleanup(srv.Close)
	client := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "0"}, nil)
	cs, err := client.Connect(context.Background(), &sdk.StreamableClientTransport{
		Endpoint:             srv.URL + "/mcp",
		HTTPClient:           &http.Client{Transport: bearerRT{token: testToken}},
		DisableStandaloneSSE: true,
		MaxRetries:           -1,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

func TestMCPListsEveryTool(t *testing.T) {
	e := newEnv(t)
	cs := mcpSession(t, e)
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, tool := range res.Tools {
		got = append(got, tool.Name)
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			t.Errorf("tool %s is not annotated read-only", tool.Name)
		}
		if tool.OutputSchema == nil {
			t.Errorf("tool %s has no output schema", tool.Name)
		}
	}
	for _, want := range adaptermcp.ToolNames {
		if !slices.Contains(got, want) {
			t.Errorf("tools/list is missing %s (got %v)", want, got)
		}
	}
	if len(got) != len(adaptermcp.ToolNames) {
		t.Errorf("tools/list returned %d tools, want %d: %v", len(got), len(adaptermcp.ToolNames), got)
	}

	rs, err := cs.ListResources(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var uris []string
	for _, r := range rs.Resources {
		uris = append(uris, r.URI)
	}
	for _, want := range []string{"flash://definitions", "flash://privacy"} {
		if !slices.Contains(uris, want) {
			t.Errorf("resources/list is missing %s (got %v)", want, uris)
		}
	}
}

func TestMCPToolsNeverNameAGroupBelowTheFloor(t *testing.T) {
	e := newEnv(t)
	e.seedFull()
	cs := mcpSession(t, e)
	ctx := context.Background()
	week := map[string]any{"week": string(testWeek)}

	calls := []struct {
		name string
		args map[string]any
	}{
		{"overview", week},
		{"measure", map[string]any{"week": string(testWeek), "key": "active"}},
		{"measure", map[string]any{"week": string(testWeek), "key": "sessions"}},
		{"spend", week},
		{"workflow", week},
		{"artifacts_list", week},
		{"artifacts_list", map[string]any{"week": string(testWeek), "kind": "skill"}},
		{"artifact_detail", map[string]any{"week": string(testWeek), "kind": "subagent", "name": "test-writer"}},
		{"artifact_detail", map[string]any{"week": string(testWeek), "kind": "skill", "name": "deploy-check"}},
		{"artifact_detail", map[string]any{"week": string(testWeek), "kind": "aggregate", "name": "other"}},
		{"delivery", week},
		{"teams", week},
		{"enrollment_summary", week},
		{"rollouts", nil},
		{"settings_get", nil},
	}
	all := map[string]string{}
	for _, c := range calls {
		res, err := cs.CallTool(ctx, &sdk.CallToolParams{Name: c.name, Arguments: c.args})
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if res.IsError {
			t.Fatalf("%s returned a tool error: %v", c.name, res.Content)
		}
		if res.StructuredContent == nil {
			t.Fatalf("%s: no structured content", c.name)
		}
		raw, _ := json.Marshal(res)
		body := string(raw)
		for _, banned := range []string{"deploy-check", `"Data"`, "aaaa1111code", "hhhh8888code", testToken} {
			if strings.Contains(body, banned) {
				t.Errorf("%s(%v) leaks %q below the floor: %s", c.name, c.args, banned, body)
			}
		}
		all[c.name] += body
	}

	// The data is there: named rows above the floor, the fold row, and why no team is named.
	// Platform has five people, but the week's eight minus Platform's five is Data's three, so
	// Platform is left out too, as on the Teams page, and the note says why.
	if strings.Contains(all["teams"], `"team":"Platform"`) {
		t.Errorf("teams names Platform, and the fleet minus Platform gives Data's three away: %s", all["teams"])
	}
	for tool, want := range map[string][]string{
		"overview":        {`"active"`, `"spend"`},
		"artifacts_list":  {"test-writer", "/review", `"is_other":true`, `"filter":"ours"`},
		"artifact_detail": {"test-writer", `"aggregate":true`},
		"teams":           {"worked out by subtraction"},
		"delivery":        {"acme/api"},
		"spend":           {`"cost_per_commit"`},
	} {
		for _, w := range want {
			if !strings.Contains(all[tool], w) {
				t.Errorf("%s output is missing %s", tool, w)
			}
		}
	}

	// The privacy resource states the floor in effect.
	pr, err := cs.ReadResource(ctx, &sdk.ReadResourceParams{URI: "flash://privacy"})
	if err != nil {
		t.Fatal(err)
	}
	if len(pr.Contents) != 1 || !strings.Contains(pr.Contents[0].Text, "**5** people") {
		t.Errorf("privacy resource does not state the floor: %+v", pr.Contents)
	}
	def, err := cs.ReadResource(ctx, &sdk.ReadResourceParams{URI: "flash://definitions"})
	if err != nil {
		t.Fatal(err)
	}
	if len(def.Contents) != 1 || !strings.Contains(def.Contents[0].Text, "| failed |") {
		t.Errorf("definitions resource lacks the measure table: %+v", def.Contents)
	}
}

func TestMCPRejectsABadWeek(t *testing.T) {
	e := newEnv(t)
	cs := mcpSession(t, e)
	res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: "overview", Arguments: map[string]any{"week": "last week"}})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError {
		t.Fatalf("a malformed week should be a tool error")
	}
}
