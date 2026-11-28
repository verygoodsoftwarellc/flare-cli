package command

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestAPIBuildsTheRequest(t *testing.T) {
	fake := newFakeFlare(t, nil)
	file := filepath.Join(t.TempDir(), "filters.json")
	if err := os.WriteFile(file, []byte(`[{"field":"duration_ms"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		args   []string
		stdin  string
		method string
		path   string
		query  url.Values
		body   map[string]any
	}{
		{[]string{"organizations"}, "", "GET", "/api/v1/organizations", url.Values{}, nil},
		{[]string{"/organizations"}, "", "GET", "/api/v1/organizations", url.Values{}, nil},
		{[]string{"/api/v1/organizations"}, "", "GET", "/api/v1/organizations", url.Values{}, nil},
		{[]string{"api/v1/environments/7/errors/"}, "", "GET", "/api/v1/environments/7/errors", url.Values{}, nil},
		{[]string{"environments?project_id=3&limit=5"}, "", "GET", "/api/v1/environments", url.Values{"project_id": {"3"}, "limit": {"5"}}, nil},
		{[]string{"/api/v1/../../../admin"}, "", "GET", "/api/v1/admin", url.Values{}, nil},
		// Fields: GET and DELETE put them in the query, as strings.
		{[]string{"-X", "get", "overviews", "-f", "environment_ids=7,8", "-F", "hours=168", "-F", "series=true", "-F", "q=null"}, "", "GET",
			"/api/v1/overviews", url.Values{"environment_ids": {"7,8"}, "hours": {"168"}, "series": {"true"}, "q": {""}}, nil},
		{[]string{"-X", "DELETE", "environments/7/alert_overrides", "-f", "namespace=job", "-f", "target=EventJob"}, "", "DELETE",
			"/api/v1/environments/7/alert_overrides", url.Values{"namespace": {"job"}, "target": {"EventJob"}}, nil},
		{[]string{"-X", "GET", "overviews", "-F", "environment_ids[]=7", "-F", "environment_ids[]=8"}, "", "GET", "/api/v1/overviews",
			url.Values{"environment_ids[]": {"7", "8"}}, nil},
		// Fields make it a POST with a typed JSON body.
		{[]string{"environments/7/trace_rules", "-f", "count=10", "-F", "dry_run=true", "-F", "limit=1.5", "-F", "x=null", "-F", "filters=@" + file,
			"-F", "tags[]=a", "-F", "tags[]=2"}, "", "POST", "/api/v1/environments/7/trace_rules", url.Values{},
			map[string]any{"count": "10", "dry_run": true, "limit": 1.5, "x": nil, "filters": `[{"field":"duration_ms"}]`, "tags": []any{"a", 2.0}}},
		{[]string{"-X", "PUT", "environments/7/alert_policy", "-F", "enabled=false", "-F", "level=quiet"}, "", "PUT",
			"/api/v1/environments/7/alert_policy", url.Values{}, map[string]any{"enabled": false, "level": "quiet"}},
		{[]string{"-X", "PUT", "environments/7/alert_policy", "-F", "level=@-"}, "balanced", "PUT", "/api/v1/environments/7/alert_policy",
			url.Values{}, map[string]any{"level": "balanced"}},
		// Not JSON numbers stay strings.
		{[]string{"x", "-F", "a=0x10", "-F", "b=+1", "-F", "c=Inf", "-F", "d=-2e3"}, "", "POST", "/api/v1/x", url.Values{},
			map[string]any{"a": "0x10", "b": "+1", "c": "Inf", "d": -2000.0}},
		// --input is the body, and fields go in the query.
		{[]string{"environments/7/trace_rules", "--input", "-", "-f", "dry_run=true"}, `{"capture":"errors"}`, "POST",
			"/api/v1/environments/7/trace_rules", url.Values{"dry_run": {"true"}}, map[string]any{"capture": "errors"}},
		{[]string{"-X", "POST", "trace_rules/3/stop"}, "", "POST", "/api/v1/trace_rules/3/stop", url.Values{}, nil},
	} {
		if _, stderr, err := runCLIWithInput(t, test.stdin, append([]string{"api"}, test.args...)...); err != nil {
			t.Errorf("%v: %v (stderr %q)", test.args, err, stderr)
			continue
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
	}
}

func TestAPISendsTheTokenAndHeaders(t *testing.T) {
	fake := newFakeFlare(t, nil)
	if _, _, err := runCLI(t, "api", "organizations", "-H", "X-Trace: on", "-H", "Accept: text/plain"); err != nil {
		t.Fatal(err)
	}
	if got := fake.last(t).header; got.Get("Authorization") != "Bearer flare_pat_test" || got.Get("X-Trace") != "on" || got.Get("Accept") != "text/plain" {
		t.Fatalf("headers %v", got)
	}
}

func TestAPIPrintsTheBody(t *testing.T) {
	fake := newFakeFlare(t, map[string]string{
		"GET /api/v1/organizations": `{"organizations":[{"id":1,"name":"Acme","extra":1.50}]}`,
	})
	output, _, err := runCLI(t, "api", "organizations")
	if err != nil {
		t.Fatal(err)
	}
	want := "{\n  \"organizations\": [\n    {\n      \"id\": 1,\n      \"name\": \"Acme\",\n      \"extra\": 1.50\n    }\n  ]\n}\n"
	if output != want {
		t.Fatalf("got:\n%s\nwant:\n%s", output, want)
	}

	fake.respond = func(*http.Request) string { return "plain\x1b[31m text\r\nline\ttwo\n" }
	output, _, err = runCLI(t, "api", "organizations")
	if err != nil {
		t.Fatal(err)
	}
	if output != "plain[31m text\nline\ttwo\n" {
		t.Fatalf("non-JSON body %q", output)
	}
}

func TestAPIFailsOnNon2xxWithTheBodyOnStderr(t *testing.T) {
	fake := newFakeFlare(t, map[string]string{
		"PUT /api/v1/environments/7/alert_policy": `{"title":"Forbidden","status":403,"detail":"This token requires the alerts:write scope.","request_id":"r1"}`,
	})
	fake.status = http.StatusForbidden
	output, stderr, err := runCLI(t, "api", "-X", "PUT", "environments/7/alert_policy", "-F", "enabled=true")
	if err == nil || !strings.HasPrefix(err.Error(), "HTTP 403: This token requires the alerts:write scope. Replace FLARE_TOKEN") {
		t.Fatalf("err = %v", err)
	}
	if output != "" || !strings.Contains(stderr, `"detail": "This token requires the alerts:write scope."`) {
		t.Fatalf("stdout %q stderr %q", output, stderr)
	}
}

func TestAPIRefusesOtherHostsAndBadInput(t *testing.T) {
	fake := newFakeFlare(t, nil)
	for _, test := range []struct {
		args []string
		want string
	}{
		{[]string{"https://evil.example/api/v1/organizations"}, "api only calls " + fake.URL},
		{[]string{"//evil.example/api/v1/organizations"}, "api only calls"},
		{[]string{strings.Replace(fake.URL, "http://", "https://", 1) + "/api/v1/organizations"}, "api only calls"},
		{[]string{"environments/7/traces?target=UsersController#show"}, "pass values containing # as fields"},
		{[]string{}, "give one path"},
		{[]string{"a", "b"}, "give one path"},
		{[]string{"x", "-f", "novalue"}, "-f takes key=value"},
		{[]string{"x", "-F", "=1"}, "-F takes key=value"},
		{[]string{"x", "-H", "NoColon"}, `-H takes "Name: value"`},
		{[]string{"x", "-F", "a=@/does/not/exist"}, "field a:"},
		{[]string{"x", "-F", "a=@-", "-F", "b=@-"}, "stdin can be read only once"},
		{[]string{"x", "--input", "-", "-F", "a=@-"}, "stdin can be read only once"},
		{[]string{"x?dry_run=true;a=1"}, "invalid query"},
		{[]string{"x?a=%zz"}, "invalid query"},
		{[]string{"-X", "POST", "x", "--paginate"}, "--paginate works only with GET"},
	} {
		_, _, err := runCLI(t, append([]string{"api"}, test.args...)...)
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%v: err = %v, want %q", test.args, err, test.want)
		}
	}
	if len(fake.requests) != 0 {
		t.Fatalf("refused calls still reached a server: %+v", fake.requests)
	}

	// Input is checked before the token is looked up, so a bad call says
	// what's wrong with it even when signed out.
	t.Setenv("FLARE_TOKEN", "")
	for _, test := range []struct {
		args []string
		want string
	}{
		{[]string{"api", "https://evil.example/api/v1/organizations"}, "api only calls"},
		{[]string{"api", "x", "-F", "a=@/does/not/exist"}, "field a:"},
		{[]string{"api", "x", "--input", "/does/not/exist"}, "no such file"},
		{[]string{"api", "x", "--paginate", "-X", "PUT"}, "--paginate works only with GET"},
		{[]string{"api", "x"}, "run `flare-cli auth login` or set FLARE_TOKEN"},
	} {
		assertRejected(t, test.args, test.want)
	}
	t.Setenv("FLARE_TOKEN", "flare_pat_test")

	// The configured server's own absolute URL is fine.
	if _, _, err := runCLI(t, "api", fake.URL+"/api/v1/organizations?limit=1"); err != nil {
		t.Fatal(err)
	}
	if sent := fake.last(t); sent.path != "/api/v1/organizations" || sent.query.Get("limit") != "1" {
		t.Fatalf("sent %+v", sent)
	}
}

func TestAPIPaginatesWithTheNextCursor(t *testing.T) {
	fake := newFakeFlare(t, nil)
	fake.respond = func(request *http.Request) string {
		if request.URL.Query().Get("cursor") == "p2" {
			return `{"environments":[{"id":2}],"pagination":{"next":null}}`
		}
		return `{"environments":[{"id":1}],"pagination":{"next":"p2"}}`
	}
	output, _, err := runCLI(t, "api", "environments?project_id=3", "--paginate")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(output, `"environments"`) != 2 || !strings.Contains(output, `"id": 2`) {
		t.Fatalf("output:\n%s", output)
	}
	if len(fake.requests) != 2 || fake.requests[1].query.Get("cursor") != "p2" || fake.requests[1].query.Get("project_id") != "3" {
		t.Fatalf("requests %+v", fake.requests)
	}

	// Without --paginate it stops after one page.
	fake.requests = nil
	if _, _, err := runCLI(t, "api", "environments"); err != nil || len(fake.requests) != 1 {
		t.Fatalf("err %v, %d requests", err, len(fake.requests))
	}

	// A server repeating a cursor doesn't loop forever.
	fake.respond = func(*http.Request) string { return `{"pagination":{"next":"same"}}` }
	if _, _, err := runCLI(t, "api", "environments", "--paginate"); err == nil || !strings.Contains(err.Error(), "cursor repeated") {
		t.Fatalf("err = %v", err)
	}
}
