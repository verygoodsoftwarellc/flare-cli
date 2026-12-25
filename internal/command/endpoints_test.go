package command

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"
)

// sentRequest is what a command sent to the fake Flare.
type sentRequest struct {
	method      string
	path        string
	query       url.Values
	body        map[string]any
	contentType string
	header      http.Header
}

// fakeFlare answers each "METHOD /path" with a canned body (or {} when none
// is given), or with what respond returns when it's set, and records every
// request.
type fakeFlare struct {
	*httptest.Server
	mutex     sync.Mutex
	requests  []sentRequest
	responses map[string]string
	respond   func(*http.Request) string
	status    int
}

func newFakeFlare(t *testing.T, responses map[string]string) *fakeFlare {
	t.Helper()
	fake := &fakeFlare{responses: responses, status: http.StatusOK}
	fake.Server = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		raw, _ := io.ReadAll(request.Body)
		sent := sentRequest{method: request.Method, path: request.URL.Path, query: request.URL.Query(),
			contentType: request.Header.Get("Content-Type"), header: request.Header.Clone()}
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &sent.body); err != nil {
				t.Errorf("%s %s: body is not a JSON object: %s", request.Method, request.URL.Path, raw)
			}
		}
		fake.mutex.Lock()
		fake.requests = append(fake.requests, sent)
		status, respond := fake.status, fake.respond
		fake.mutex.Unlock()
		body, found := fake.responses[request.Method+" "+request.URL.Path]
		switch {
		case respond != nil:
			body = respond(request)
		case !found:
			body = `{}`
		}
		writer.Header().Set("Content-Type", "application/json")
		writer.WriteHeader(status)
		_, _ = writer.Write([]byte(body))
	}))
	t.Cleanup(fake.Close)
	t.Setenv("FLARE_API_URL", fake.URL)
	t.Setenv("FLARE_TOKEN", "flare_pat_test")
	return fake
}

func (fake *fakeFlare) last(t *testing.T) sentRequest {
	t.Helper()
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	if len(fake.requests) == 0 {
		t.Fatal("no request was sent")
	}
	return fake.requests[len(fake.requests)-1]
}

// runCLI runs the whole command tree with args and returns stdout and stderr.
func runCLI(t *testing.T, args ...string) (string, string, error) {
	t.Helper()
	return runCLIWithInput(t, "", args...)
}

// runCLIWithInput is runCLI with stdin.
func runCLIWithInput(t *testing.T, stdin string, args ...string) (string, string, error) {
	t.Helper()
	output, errors := &bytes.Buffer{}, &bytes.Buffer{}
	root := newRootCommandWith(&rootOptions{name: "flare-cli", output: output, errors: errors, input: strings.NewReader(stdin)})
	root.SetArgs(args)
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	err := root.Execute()
	return output.String(), errors.String(), err
}

// sentCase is a command and the request it should send.
type sentCase struct {
	args   []string
	method string
	path   string
	query  url.Values
	body   map[string]any
}

// assertSent runs the command with --json and checks the request it sent.
func assertSent(t *testing.T, fake *fakeFlare, test sentCase) {
	t.Helper()
	if _, _, err := runCLI(t, append(test.args, "--json")...); err != nil {
		t.Errorf("%v: %v", test.args, err)
		return
	}
	sent := fake.last(t)
	if sent.method != test.method || sent.path != test.path {
		t.Errorf("%v: sent %s %s, want %s %s", test.args, sent.method, sent.path, test.method, test.path)
	}
	if !reflect.DeepEqual(sent.query, test.query) {
		t.Errorf("%v: query %v, want %v", test.args, sent.query, test.query)
	}
	if !reflect.DeepEqual(sent.body, test.body) {
		t.Errorf("%v: body %#v, want %#v", test.args, sent.body, test.body)
	}
	if test.body != nil && sent.contentType != "application/json" {
		t.Errorf("%v: content type %q", test.args, sent.contentType)
	}
}

// assertRejected runs the command and checks it failed with want.
func assertRejected(t *testing.T, args []string, want string) {
	t.Helper()
	_, _, err := runCLI(t, args...)
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("%v: err = %v, want %q", args, err, want)
	}
}

func TestEndpointCommandsSendTheControllersParams(t *testing.T) {
	fake := newFakeFlare(t, nil)
	for _, test := range []sentCase{
		{[]string{"environment", "overviews", "-e", "1,2", "--hours", "6", "--sort", "slo", "--limit", "3"}, "GET", "/api/v1/overviews",
			url.Values{"environment_ids": {"1,2"}, "hours": {"6"}, "sort": {"slo"}, "limit": {"3"}}, nil},
		{[]string{"metrics", "namespace", "-e", "7", "-n", "web"}, "GET", "/api/v1/environments/7/namespaces/web/operations",
			url.Values{"hours": {"24"}, "sort": {"sum"}, "direction": {"desc"}, "q": {""}, "limit": {"25"}}, nil},
		{[]string{"metrics", "namespace", "-e", "7", "-n", "web", "--limit", "100", "--cursor", "c2"}, "GET",
			"/api/v1/environments/7/namespaces/web/operations",
			url.Values{"hours": {"24"}, "sort": {"sum"}, "direction": {"desc"}, "q": {""}, "limit": {"100"}, "cursor": {"c2"}}, nil},
		{[]string{"metrics", "namespace", "-e", "7", "-n", "job", "--sort", "under_95"}, "GET", "/api/v1/environments/7/namespaces/job/operations",
			url.Values{"hours": {"24"}, "sort": {"under_95"}, "direction": {"desc"}, "q": {""}, "limit": {"25"}}, nil},
		{[]string{"metrics", "namespace", "-e", "7", "-n", "web", "--direction", "asc"}, "GET", "/api/v1/environments/7/namespaces/web/operations",
			url.Values{"hours": {"24"}, "sort": {"sum"}, "direction": {"asc"}, "q": {""}, "limit": {"25"}}, nil},
		{[]string{"metrics", "namespace-overview", "-e", "7", "-n", "job"}, "GET", "/api/v1/environments/7/namespaces/job",
			url.Values{"hours": {"24"}, "limit": {"10"}}, nil},
		{[]string{"metrics", "series", "-e", "7", "-n", "db", "--target", "users"}, "GET", "/api/v1/environments/7/namespaces/db/series",
			url.Values{"hours": {"24"}, "target": {"users"}}, nil},
		{[]string{"metrics", "query", "-e", "7", "-n", "web"}, "GET", "/api/v1/environments/7/metrics",
			url.Values{"hours": {"24"}, "namespace": {"web"}, "sort": {"sum"}, "direction": {"desc"}, "limit": {"10"}}, nil},
		{[]string{"metrics", "query", "-e", "7"}, "GET", "/api/v1/environments/7/metrics",
			url.Values{"hours": {"24"}, "sort": {"sum"}, "direction": {"desc"}, "limit": {"10"}}, nil},
		{[]string{"integrations", "list", "-e", "7"}, "GET", "/api/v1/environments/7/integrations", url.Values{}, nil},
		{[]string{"changes", "list", "-e", "7", "--hours", "168"}, "GET", "/api/v1/environments/7/changes", url.Values{"hours": {"168"}}, nil},
		{[]string{"errors", "list", "-e", "7"}, "GET", "/api/v1/environments/7/errors",
			url.Values{"hours": {"24"}, "state": {"unresolved"}, "sort": {"count"}, "limit": {"50"}}, nil},
		{[]string{"errors", "list", "-e", "7", "--state", "resolved", "--operation", "EventJob", "--hours", "48", "--limit", "5", "--cursor", "abc"},
			"GET", "/api/v1/environments/7/errors",
			url.Values{"hours": {"48"}, "state": {"resolved"}, "sort": {"count"}, "operation": {"EventJob"}, "limit": {"5"}, "cursor": {"abc"}}, nil},
		{[]string{"errors", "view", "42"}, "GET", "/api/v1/errors/42", url.Values{"hours": {"168"}}, nil},
		{[]string{"errors", "view", "42", "--hours", "24", "--sample-id", "9"}, "GET", "/api/v1/errors/42", url.Values{"hours": {"24"}, "sample_id": {"9"}}, nil},
		{[]string{"traces", "list", "-e", "7"}, "GET", "/api/v1/environments/7/traces", url.Values{"limit": {"50"}}, nil},
		{[]string{"traces", "list", "-e", "7", "-n", "web", "--target", "UsersController#show", "--limit", "10"}, "GET", "/api/v1/environments/7/traces",
			url.Values{"namespace": {"web"}, "target": {"UsersController#show"}, "limit": {"10"}}, nil},
		{[]string{"traces", "view", "5"}, "GET", "/api/v1/traces/5", url.Values{}, nil},
		{[]string{"trace-rules", "list", "-e", "7"}, "GET", "/api/v1/environments/7/trace_rules", url.Values{"status": {"active"}, "limit": {"50"}}, nil},
		{[]string{"trace-rules", "list", "-e", "7", "--status", "all", "--limit", "2"}, "GET", "/api/v1/environments/7/trace_rules",
			url.Values{"status": {"all"}, "limit": {"2"}}, nil},
		{[]string{"trace-rules", "view", "3"}, "GET", "/api/v1/trace_rules/3", url.Values{}, nil},
		{[]string{"trace-rules", "create", "-e", "7"}, "POST", "/api/v1/environments/7/trace_rules", url.Values{},
			map[string]any{"capture": "slo_failures", "count": 5.0}},
		{[]string{"trace-rules", "create", "-e", "7", "-n", "job", "--target", "EventJob", "--capture", "errors", "--count", "20", "--dry-run",
			"--filters", `[{"field":"duration_ms","op":"between","value":[500,null]}]`}, "POST", "/api/v1/environments/7/trace_rules", url.Values{},
			map[string]any{"capture": "errors", "count": 20.0, "namespace": "job", "target": "EventJob", "dry_run": true,
				"filters": []any{map[string]any{"field": "duration_ms", "op": "between", "value": []any{500.0, nil}}}}},
		{[]string{"trace-rules", "extend", "3"}, "POST", "/api/v1/trace_rules/3/extend", url.Values{}, map[string]any{}},
		{[]string{"trace-rules", "extend", "3", "--count", "10"}, "POST", "/api/v1/trace_rules/3/extend", url.Values{}, map[string]any{"count": 10.0}},
		{[]string{"trace-rules", "stop", "3"}, "POST", "/api/v1/trace_rules/3/stop", url.Values{}, nil},
		{[]string{"alerts", "list", "-e", "7"}, "GET", "/api/v1/environments/7/alerts", url.Values{"state": {"all"}, "limit": {"50"}}, nil},
		{[]string{"alerts", "list", "-e", "7", "--state", "firing", "--cursor", "c1"}, "GET", "/api/v1/environments/7/alerts",
			url.Values{"state": {"firing"}, "limit": {"50"}, "cursor": {"c1"}}, nil},
		{[]string{"alerts", "view", "11"}, "GET", "/api/v1/alerts/11", url.Values{}, nil},
		{[]string{"alerts", "policy", "view", "-e", "7"}, "GET", "/api/v1/environments/7/alert_policy", url.Values{}, nil},
		{[]string{"alerts", "policy", "update", "-e", "7", "--enabled=false"}, "PUT", "/api/v1/environments/7/alert_policy", url.Values{},
			map[string]any{"enabled": false}},
		{[]string{"alerts", "policy", "update", "-e", "7", "--enabled", "--level", "quiet", "--deploy-regressions"}, "PUT", "/api/v1/environments/7/alert_policy",
			url.Values{}, map[string]any{"enabled": true, "level": "quiet", "deploy_regressions": true}},
		{[]string{"alerts", "policy", "update", "-e", "7", "--system-alerts=false"}, "PUT", "/api/v1/environments/7/alert_policy",
			url.Values{}, map[string]any{"system_alerts": false}},
		{[]string{"alerts", "override", "set", "-e", "7", "-n", "web", "--service", "rails", "--target", "UsersController#show", "--level", "sensitive"},
			"PUT", "/api/v1/environments/7/alert_overrides", url.Values{},
			map[string]any{"namespace": "web", "service": "rails", "target": "UsersController#show", "level": "sensitive"}},
		{[]string{"alerts", "override", "set", "-e", "7", "-n", "job", "--target", "EventJob", "--mute", "forever"},
			"PUT", "/api/v1/environments/7/alert_overrides", url.Values{},
			map[string]any{"namespace": "job", "service": "", "target": "EventJob", "mute": "forever"}},
		{[]string{"alerts", "override", "remove", "-e", "7", "-n", "job", "--target", "EventJob"}, "DELETE", "/api/v1/environments/7/alert_overrides",
			url.Values{"namespace": {"job"}, "service": {""}, "target": {"EventJob"}}, nil},
	} {
		assertSent(t, fake, test)
	}
}

func TestEndpointCommandsCheckFlagsBeforeCallingFlare(t *testing.T) {
	fake := newFakeFlare(t, nil)
	for _, test := range []struct {
		args []string
		want string
	}{
		{[]string{"changes", "list"}, "environment is required"},
		{[]string{"changes", "list", "-e", "1", "--hours", "2"}, "hours must be one of 1, 6, 24, 48, 168, 672"},
		{[]string{"environment", "overviews"}, "at least one --environment is required"},
		{[]string{"environment", "overviews", "-e", "1", "--sort", "fastest"}, "sort must be one of"},
		{[]string{"environment", "overviews", "-e", "1", "--limit", "26"}, "limit must be between 1 and 25"},
		{[]string{"metrics", "namespace", "-e", "1"}, "namespace is required"},
		{[]string{"metrics", "namespace", "-n", "web"}, "environment is required"},
		{[]string{"metrics", "namespace", "-e", "1", "-n", "web", "--limit", "101"}, "limit must be between 1 and 100"},
		{[]string{"metrics", "namespace", "-e", "1", "-n", "db", "--sort", "under_95"}, "under_95 sorts web and job operations only"},
		{[]string{"metrics", "namespace", "-e", "1", "-n", "web", "--sort", "fastest"}, "sort must be one of count, sum, avg, error_rate, slow, slo, impact, under_95"},
		{[]string{"metrics", "namespace", "-e", "1", "-n", "web", "--direction", "up"}, "direction must be one of asc, desc"},
		{[]string{"metrics", "series", "-e", "1", "-n", "queue"}, "namespace must be one of web, job, db, http, cache, view"},
		{[]string{"metrics", "series", "-e", "1", "-n", "web", "--target", strings.Repeat("x", 256)}, "target accepts at most 255 characters"},
		{[]string{"metrics", "query", "-e", "1", "--min-count", "-1"}, "min-count must be 0 or more"},
		{[]string{"errors", "list", "-e", "1", "--state", "open"}, "state must be one of unresolved, resolving, resolved, ignored"},
		{[]string{"errors", "list", "-e", "1", "--sort", "last_seen", "--operation", "EventJob"}, "operation only sorts by count"},
		{[]string{"errors", "list", "-e", "1", "--limit", "101"}, "limit must be between 1 and 100"},
		{[]string{"errors", "view"}, "give one error id"},
		{[]string{"errors", "view", "abc"}, "error id must be a positive whole number"},
		{[]string{"traces", "list", "-e", "1", "-n", "web"}, "namespace and target go together"},
		{[]string{"traces", "list", "-e", "1", "-n", "db", "--target", "users"}, "namespace must be one of web, job"},
		{[]string{"trace-rules", "list", "-e", "1", "--status", "done"}, "status must be one of active, all"},
		{[]string{"trace-rules", "create", "-e", "1", "--count", "51"}, "count must be between 1 and 50"},
		{[]string{"trace-rules", "create", "-e", "1", "--capture", "slow"}, "capture must be one of slo_failures, errors, all_requests"},
		{[]string{"trace-rules", "create", "-e", "1", "--filters", `{"field":"url.path"}`}, "filters must be a JSON array"},
		{[]string{"trace-rules", "extend", "1", "--count", "0"}, "count must be between 1 and 50"},
		{[]string{"alerts", "list", "-e", "1", "--state", "open"}, "state must be one of all, firing, resolved, reported"},
		{[]string{"alerts", "policy", "update", "-e", "1"}, "give at least one of --enabled, --level, --deploy-regressions or --system-alerts"},
		{[]string{"alerts", "policy", "update", "-e", "1", "--level", "loud"}, "level must be one of sensitive, balanced, quiet"},
		{[]string{"alerts", "override", "set", "-e", "1", "-n", "web", "--target", "X"}, "give --level or --mute"},
		{[]string{"alerts", "override", "set", "-e", "1", "-n", "web", "--target", "X", "--level", "quiet", "--mute", "1h"}, "not both"},
		{[]string{"alerts", "override", "set", "-e", "1", "-n", "web", "--target", "X", "--mute", "2h"}, "mute must be one of 1h, 1d, 1w, forever"},
		{[]string{"alerts", "override", "remove", "-e", "1", "--target", "X"}, "namespace is required"},
		{[]string{"alerts", "override", "remove", "-e", "1", "-n", "web"}, "target is required"},
		{[]string{"alerts", "override", "remove", "-n", "web", "--target", "X"}, "environment is required"},
	} {
		assertRejected(t, test.args, test.want)
	}
	if len(fake.requests) != 0 {
		t.Fatalf("bad flags still reached Flare: %+v", fake.requests)
	}
}

func TestJSONPrintsTheResponseBodyAsSent(t *testing.T) {
	// Fields the CLI's types don't know, and number formats, survive.
	newFakeFlare(t, map[string]string{
		"GET /api/v1/environments/7/errors": `{"errors":[],"brand_new_field":{"x":1.50},"pagination":{"next":null}}`,
		"GET /api/v1/overviews":             `{"overviews":[{"namespaces":[{"namespace":"web","slow_rate":2.50}]}]}`,
		"GET /api/v1/environments/7/namespaces/web/operations": `{"operations":[{"operation":"UsersController#index","slow_rate":2.50}],
			"pagination":{"next":null}}`,
	})
	output, _, err := runCLI(t, "errors", "list", "-e", "7", "--json")
	if err != nil {
		t.Fatal(err)
	}
	want := "{\n  \"errors\": [],\n  \"brand_new_field\": {\n    \"x\": 1.50\n  },\n  \"pagination\": {\n    \"next\": null\n  }\n}\n"
	if output != want {
		t.Fatalf("got:\n%s\nwant:\n%s", output, want)
	}
	for _, args := range [][]string{{"environment", "overviews", "-e", "7"}, {"metrics", "overview", "-e", "7"}, {"metrics", "namespace", "-e", "7", "-n", "web"}} {
		output, _, err := runCLI(t, append(args, "--json")...)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(output, `"slow_rate": 2.50`) {
			t.Fatalf("%v dropped a field:\n%s", args, output)
		}
	}
}

func TestJSONEscapesWhatTheTerminalWouldDrop(t *testing.T) {
	// A text direction override and a line separator may sit raw in a JSON
	// string; escaped, the JSON stays valid and keeps them.
	newFakeFlare(t, map[string]string{
		"GET /api/v1/environments/7/integrations": "{\"integrations\":[{\"name\":\"#alerts\u202e\u2028\\u001b[31m\"}]}",
	})
	output, _, err := runCLI(t, "integrations", "list", "-e", "7", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if !json.Valid([]byte(output)) || !strings.Contains(output, `"name": "#alerts\u202e\u2028\u001b[31m"`) {
		t.Fatalf("output %q", output)
	}
}

func TestNextPageHintsNeverEchoAnUnsafeCursor(t *testing.T) {
	const evil = `"next-\u001b]0;pwned\u0007; rm -rf ~"`
	page := `"environment":{"id":7,"name":"Production"},"pagination":{"next":` + evil + `}`
	newFakeFlare(t, map[string]string{
		"GET /api/v1/environments/7/errors":                    `{"errors":[],` + page + `}`,
		"GET /api/v1/environments/7/traces":                    `{"traces":[],` + page + `}`,
		"GET /api/v1/environments/7/alerts":                    `{"alerts":[],` + page + `}`,
		"GET /api/v1/environments/7/namespaces/web/operations": `{"operations":[],` + page + `}`,
	})
	for _, args := range [][]string{
		{"errors", "list", "-e", "7"},
		{"traces", "list", "-e", "7"},
		{"alerts", "list", "-e", "7"},
		{"metrics", "namespace", "-e", "7", "-n", "web"},
	} {
		output, errors, err := runCLI(t, args...)
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if strings.ContainsAny(output+errors, "\x1b\x07") || strings.Contains(errors, "rm -rf") {
			t.Errorf("%v: unsafe cursor echoed: stdout %q stderr %q", args, output, errors)
		}
		if !strings.Contains(errors, "see pagination.next with --json") {
			t.Errorf("%v: stderr %q should still say there's more", args, errors)
		}
	}

	newFakeFlare(t, map[string]string{"GET /api/v1/environments/7/traces": `{"traces":[],"pagination":{"next":"eyJpZCI6MX0-_="}}`})
	if _, errors, _ := runCLI(t, "traces", "list", "-e", "7"); !strings.Contains(errors, "--cursor eyJpZCI6MX0-_=\n") {
		t.Errorf("a URL-safe cursor should be offered, stderr %q", errors)
	}
}
