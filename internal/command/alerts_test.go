package command

import (
	"bytes"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

func TestAlertCommandsSendTheControllersParams(t *testing.T) {
	fake := newFakeFlare(t, nil)
	for _, test := range []struct {
		args   []string
		method string
		path   string
		query  url.Values
		body   map[string]any
	}{
		{[]string{"alerts", "list", "-e", "7"}, "GET", "/api/v1/environments/7/alerts", url.Values{"state": {"all"}, "limit": {"50"}}, nil},
		{[]string{"alerts", "list", "-e", "7", "--state", "firing", "--cursor", "c1"}, "GET", "/api/v1/environments/7/alerts",
			url.Values{"state": {"firing"}, "limit": {"50"}, "cursor": {"c1"}}, nil},
		{[]string{"alerts", "view", "11"}, "GET", "/api/v1/alerts/11", url.Values{}, nil},
		{[]string{"alerts", "policy", "view", "-e", "7"}, "GET", "/api/v1/environments/7/alert_policy", url.Values{}, nil},
		{[]string{"alerts", "policy", "update", "-e", "7", "--enabled=false"}, "PUT", "/api/v1/environments/7/alert_policy", url.Values{},
			map[string]any{"enabled": false}},
		{[]string{"alerts", "policy", "update", "-e", "7", "--enabled", "--level", "quiet", "--deploy-regressions"}, "PUT", "/api/v1/environments/7/alert_policy",
			url.Values{}, map[string]any{"enabled": true, "level": "quiet", "deploy_regressions": true}},
		{[]string{"alerts", "override", "set", "-e", "7", "-n", "web", "--service", "rails", "--target", "UsersController#show", "--level", "sensitive"},
			"PUT", "/api/v1/environments/7/alert_overrides", url.Values{},
			map[string]any{"namespace": "web", "service": "rails", "target": "UsersController#show", "level": "sensitive"}},
		{[]string{"alerts", "override", "set", "-e", "7", "-n", "job", "--target", "EventJob", "--mute", "forever"},
			"PUT", "/api/v1/environments/7/alert_overrides", url.Values{},
			map[string]any{"namespace": "job", "service": "", "target": "EventJob", "mute": "forever"}},
		{[]string{"alerts", "override", "remove", "-e", "7", "-n", "job", "--target", "EventJob"}, "DELETE", "/api/v1/environments/7/alert_overrides",
			url.Values{"namespace": {"job"}, "service": {""}, "target": {"EventJob"}}, nil},
	} {
		if _, _, err := runCLI(t, append(test.args, "--json")...); err != nil {
			t.Errorf("%v: %v", test.args, err)
			continue
		}
		sent := fake.last(t)
		if sent.method != test.method || sent.path != test.path || !reflect.DeepEqual(sent.query, test.query) || !reflect.DeepEqual(sent.body, test.body) {
			t.Errorf("%v: sent %s %s query %v body %#v, want %s %s query %v body %#v",
				test.args, sent.method, sent.path, sent.query, sent.body, test.method, test.path, test.query, test.body)
		}
	}
}

func TestAlertCommandsCheckFlagsBeforeCallingFlare(t *testing.T) {
	fake := newFakeFlare(t, nil)
	for _, test := range []struct {
		args []string
		want string
	}{
		{[]string{"alerts", "list", "-e", "1", "--state", "open"}, "state must be one of all, firing, resolved, reported"},
		{[]string{"alerts", "policy", "update", "-e", "1"}, "give at least one of --enabled, --level or --deploy-regressions"},
		{[]string{"alerts", "policy", "update", "-e", "1", "--level", "loud"}, "level must be one of sensitive, balanced, quiet"},
		{[]string{"alerts", "override", "set", "-e", "1", "-n", "web", "--target", "X"}, "give --level or --mute"},
		{[]string{"alerts", "override", "set", "-e", "1", "-n", "web", "--target", "X", "--level", "quiet", "--mute", "1h"}, "not both"},
		{[]string{"alerts", "override", "set", "-e", "1", "-n", "web", "--target", "X", "--mute", "2h"}, "mute must be one of 1h, 1d, 1w, forever"},
		{[]string{"alerts", "override", "remove", "-e", "1", "--target", "X"}, "namespace is required"},
		{[]string{"alerts", "override", "remove", "-e", "1", "-n", "web"}, "target is required"},
	} {
		_, _, err := runCLI(t, test.args...)
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%v: err = %v, want %q", test.args, err, test.want)
		}
	}
	if len(fake.requests) != 0 {
		t.Fatalf("bad flags still reached Flare: %+v", fake.requests)
	}
}

func TestAlertCommandsRenderTables(t *testing.T) {
	newFakeFlare(t, map[string]string{
		"GET /api/v1/environments/7/alerts": `{` + environmentJSON + `,"alerts":[
			{"severity":"urgent","id":11,"kind":"fast_burn","state":"firing","namespace":"web","service":"rails","target":"UsersController#show",
			 "operation":"UsersController#show","started_at":"2026-11-01T12:00:00Z","slo_target":99.5,"burn_rate":{"1h":14.4,"5m":20.1},
			 "failure_rate":{"1h":0.072},"url":"https://flare.am/a/11"},
			{"severity":"heads_up","id":12,"kind":"new_error","state":"reported","started_at":"2026-11-01T11:00:00Z","resolved_at":null,
			 "error":{"id":42},"url":"https://flare.am/a/12"}],"pagination":{"next":null}}`,
		"GET /api/v1/alerts/11": `{"severity":"urgent","id":11,"kind":"fast_burn","state":"resolved","operation":"UsersController#show",
			"started_at":"2026-11-01T12:00:00Z","resolved_at":"2026-11-01T12:30:00Z","slo_target":99.5,"burn_rate":{"1h":14.4,"5m":null},
			"failure_rate":{"1h":0.072},"suspect_change":{"id":1,"revision":"0123456789ab","occurred_at":"2026-11-01T11:55:00Z"},"url":"https://flare.am/a/11"}`,
		"GET /api/v1/environments/7/alert_policy": `{` + environmentJSON + `,"enabled":true,"level":"balanced","slo_target":99.5,
			"deploy_regressions":false,"overrides":[
			{"namespace":"job","service":null,"target":"EventJob","operation":"EventJob","level":null,"slo_target":null,"muted":true,"muted_until":null},
			{"namespace":"web","service":"rails","target":"UsersController#show","operation":"UsersController#show","level":"quiet","slo_target":99.0,
			 "muted":false,"muted_until":null}]}`,
		"PUT /api/v1/environments/7/alert_overrides": `{` + environmentJSON + `,"operation":"EventJob","environment_level":{"level":"balanced","slo_target":99.5},
			"override":{"namespace":"job","service":null,"target":"EventJob","operation":"EventJob","level":null,"slo_target":null,
			 "muted":true,"muted_until":"2026-11-02T12:00:00Z"}}`,
		"DELETE /api/v1/environments/7/alert_overrides": `{` + environmentJSON + `,"operation":"EventJob",
			"environment_level":{"level":"balanced","slo_target":99.5},"override":null}`,
	})
	for _, test := range []struct {
		args []string
		want []string
	}{
		{[]string{"alerts", "list", "-e", "7"}, []string{
			"11  2026-11-01 07:00 EST  fast_burn  urgent    firing    UsersController#show",
			"12  2026-11-01 06:00 EST  new_error  heads_up  reported  error 42"}},
		{[]string{"alerts", "view", "11"}, []string{
			"Alert:           11 fast_burn",
			"Resolved:        2026-11-01 07:30 EST",
			"SLO target:      99.5%",
			"Burn rate:       1h 14.4x\n",
			"Failure rate:    1h 7.20%",
			"Suspect deploy:  0123456789ab at 2026-11-01 06:55 EST"}},
		{[]string{"alerts", "policy", "view", "-e", "7"}, []string{
			"Enabled:             yes",
			"Level:               balanced (99.5%)",
			"Deploy regressions:  no",
			"EventJob              job        -        EventJob              -            until unmuted",
			"UsersController#show  web        rails    UsersController#show  quiet (99%)  no"}},
		{[]string{"alerts", "override", "set", "-e", "7", "-n", "job", "--target", "EventJob", "--mute", "1d"}, []string{
			"EventJob: alerts at the environment's level, balanced (99.5%), muted until 2026-11-02 07:00 EST"}},
		{[]string{"alerts", "override", "remove", "-e", "7", "-n", "job", "--target", "EventJob"}, []string{
			"EventJob: no override, alerts at the environment's level, balanced (99.5%)"}},
	} {
		output, _, err := runCLI(t, test.args...)
		if err != nil {
			t.Errorf("%v: %v", test.args, err)
			continue
		}
		for _, want := range test.want {
			if !strings.Contains(output, want) {
				t.Errorf("%v: missing %q in:\n%s", test.args, want, output)
			}
		}
	}
}

func TestAlertsAreHiddenButWork(t *testing.T) {
	root := newRootCommand("flare-cli")
	for _, name := range []string{"alerts", "integrations"} {
		command, _, err := root.Find([]string{name})
		if err != nil || command.Name() != name {
			t.Fatalf("%s command missing: %v", name, err)
		}
		if !command.Hidden {
			t.Fatalf("%s should stay hidden while alerts are behind a feature flag", name)
		}
	}
	output := &bytes.Buffer{}
	root.SetOut(output)
	root.SetArgs([]string{"--help"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"alerts", "integrations"} {
		if strings.Contains(output.String(), "\n  "+name+" ") {
			t.Fatalf("root help lists %s:\n%s", name, output)
		}
	}
}

func TestWritesSurfaceTheScopeHint(t *testing.T) {
	fake := newFakeFlare(t, map[string]string{
		"PUT /api/v1/environments/7/alert_policy": `{"title":"Forbidden","detail":"This token requires the alerts:write scope.","request_id":"r1"}`,
		"PUT /api/v1/environments/7/alert_overrides": `{"title":"Forbidden","detail":"You need to be an admin or owner to manage environments.",
			"request_id":"r2"}`,
	})
	fake.status = http.StatusForbidden
	_, _, err := runCLI(t, "alerts", "policy", "update", "-e", "7", "--enabled")
	want := "This token requires the alerts:write scope. Replace FLARE_TOKEN with a token that has this scope. (request r1)"
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
	// A permission refusal isn't about the token, so no scope hint.
	_, _, err = runCLI(t, "alerts", "override", "set", "-e", "7", "-n", "web", "--target", "X", "--mute", "1h")
	if err == nil || err.Error() != "You need to be an admin or owner to manage environments. (request r2)" {
		t.Fatalf("err = %v", err)
	}
}
