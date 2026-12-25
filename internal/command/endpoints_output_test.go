package command

import (
	"strings"
	"testing"
)

const environmentJSON = `"environment":{"id":7,"project_id":1,"name":"Production","kind":"production"}`

func TestEndpointCommandsRenderTables(t *testing.T) {
	newFakeFlare(t, map[string]string{
		"GET /api/v1/environments/7/integrations": `{` + environmentJSON + `,"integrations":[
			{"id":3,"kind":"slack","name":"#alerts","state":"enabled","needs_you":true,"worth_a_look":false},
			{"id":4,"kind":"webhook","state":"failed","needs_you":false,"worth_a_look":true}]}`,
		"GET /api/v1/environments/7/changes": `{` + environmentJSON + `,"hours":24,"bucket":"hour","changes":[
			{"id":1,"kind":"deploy","title":"Deploy","revision":"0123456789abcdef","previous_revision":null,"rollback":true,
			 "occurred_at":"2026-11-01T12:00:00Z","finished_at":"2026-11-01T12:01:30Z","rollout_seconds":90,"bucket":"2026-11-01T12:00:00Z"}]}`,
		"GET /api/v1/environments/7/errors": `{` + environmentJSON + `,"hours":24,"window_start":"2026-10-31T12:00:00Z","state":"unresolved",
			"sort":"count","operation":null,"state_counts":{"unresolved":2,"resolving":0,"resolved":5,"ignored":1},
			"errors":[{"id":42,"fingerprint":"f","error_class":"NoMethodError","message":"undefined method 'name' for nil\u001b[31m",
			 "location":"app/models/user.rb:12","operation":"UsersController#show","state":"unresolved",
			 "first_seen_at":"2026-10-30T12:00:00Z","last_seen_at":"2026-11-01T12:00:00Z","count":17,"url":"https://flare.am/e/42"}],
			"pagination":{"next":"next-errors"}}`,
		"GET /api/v1/errors/42": `{` + environmentJSON + `,"hours":168,"bucket":"hour","window_start":"2026-10-25T12:00:00Z",
			"error":{"id":42,"error_class":"NoMethodError","message":"undefined method","location":"app/models/user.rb:12",
			 "operation":"UsersController#show","state":"unresolved","first_seen_at":"2026-10-30T12:00:00Z","last_seen_at":"2026-11-01T12:00:00Z",
			 "count":17,"url":"https://flare.am/e/42","unhandled":3,"first_revision":"abcdef1234567","resolved_at":null,"resolved_in_revision":null},
			"buckets":[],"series":[],"operations":[{"operation":"UsersController#show","count":15},{"operation":"EventJob","count":2}],
			"samples":[{"id":900,"occurred_at":"2026-11-01T12:00:00Z","revision":"abcdef1234567","hex_trace_id":null}],
			"sample":{"id":900,"occurred_at":"2026-11-01T12:00:00Z","revision":"abcdef1234567","trace_id":55,"available":true,
			 "message":"undefined method 'name' for nil","handled":false,"route":"UsersController#show","host":"web-1",
			 "cause":{"class":"ActiveRecord::RecordNotFound","message":"missing"},
			 "backtrace":[{"file":"app/models/user.rb","line":12,"method":"name","app":true},{"file":"gems/rack.rb","line":3,"method":"call","app":false}],
			 "omitted_frames":4}}`,
		"GET /api/v1/environments/7/traces": `{` + environmentJSON + `,"traces":[
			{"id":5,"environment_id":7,"root_name":"UsersController#show","started_at":"2026-11-01T12:00:00.123Z","duration_ms":1500,
			 "span_count":40,"rule":"UsersController#show","capture_reason":"slow"}],"pagination":{"next":null}}`,
		"GET /api/v1/traces/5": `{"trace":{"id":5,"root_name":"UsersController#show","started_at":"2026-11-01T12:00:00Z","duration_ms":1500,"span_count":3},
			"available":true,"collapsed":true,"truncated":false,"spans":[
			{"id":"a","depth":0,"name":"process_action.action_controller","label":"UsersController#show","kind":"controller","offset_ms":0,"duration_ms":1500},
			{"id":"b","parent_id":"a","depth":1,"name":"sql.active_record","label":"User Load","kind":"sql","offset_ms":12,"duration_ms":900,"count":30,
			 "source":"app/models/user.rb:12"}]}`,
		"GET /api/v1/environments/7/trace_rules": `{` + environmentJSON + `,"trace_rules":[
			{"id":3,"environment_id":7,"operation":{"namespace":"web","target":"UsersController#show"},"name":"UsersController#show",
			 "capture":"slo_failures","keeps":"Keeps up to 5 requests slower than 1s or that fail","filters":[],"filter_descriptions":[],
			 "requested_count":5,"captured_count":2,"baseline_count":1,"status":"capturing","started_by":"person",
			 "started_at":"2026-11-01T12:00:00Z","expires_at":"2026-11-01T13:00:00Z","estimate":{"per_hour":4,"minutes":45,"fills_in_time":true,"text":"about 45 minutes"}}]}`,
		"GET /api/v1/trace_rules/3": `{"id":3,"name":"UsersController#show","capture":"slo_failures","keeps":"Keeps up to 5 requests",
			"filter_descriptions":["path starts with /users"],"requested_count":5,"captured_count":2,"baseline_count":1,"status":"capturing",
			"reason":"12 slow and 3 failed of 900 requests in the last hour","started_by":"flare","started_at":"2026-11-01T12:00:00Z",
			"expires_at":"2026-11-01T13:00:00Z","analysis":{"summary":{"headline":"SQL took the most time in 2 of 2 slow or failed traces."}},
			"fix_check":{"text":"Failures: 4/hour before the deploy, 0/hour since."},
			"traces":[{"id":5,"root_name":"UsersController#show","started_at":"2026-11-01T12:00:00Z","duration_ms":1500,"span_count":40,
			 "rule":"UsersController#show","capture_reason":"baseline"}]}`,
		"POST /api/v1/environments/7/trace_rules": `{` + environmentJSON + `,"dry_run":true,"would_start":[
			{"namespace":"web","target":"UsersController#show","reason":"12 slow of 900 requests in the last hour","keeps":"Keeps up to 5 requests",
			 "estimate":{"text":"about 10 minutes"}},
			{"namespace":"job","target":"EventJob","reason":null,"already_active":3}]}`,
		"GET /api/v1/environments/7/namespaces/web/operations": `{` + environmentJSON + `,"namespace":"web","operations":[
			{"operation":"UsersController#index","impact":42.5,"count":4,"sum":400,"avg":100,"error_rate":25}],"pagination":{"next":null,"previous":null}}`,
		"GET /api/v1/environments/7/namespaces/job/series": `{` + environmentJSON + `,"namespace":"job","hours":1,"bucket":"minute",
			"buckets":["2026-11-01T12:00:00Z","2026-11-01T12:01:00Z"],"data_through":"2026-11-01T12:01:00Z","selector":{"target":"EventJob"},
			"stats":{"count":4,"sum":90000,"avg":22500,"error_count":1,"error_rate":25},
			"series":{"count":[3,1],"sum":[60000,30000],"error_count":[1,0]}}`,
		"GET /api/v1/alerts/13": `{"severity":"needs_you","id":13,"kind":"silence","state":"firing","operation":"all traffic",
			"started_at":"2026-11-01T12:00:00Z","prior_count":12000000,"window_minutes":15,"url":"https://flare.am/a/13"}`,
		"GET /api/v1/environments/7/alerts": `{` + environmentJSON + `,"alerts":[
			{"severity":"needs_you","id":11,"kind":"fast_burn","state":"firing","namespace":"web","service":"rails","target":"UsersController#show",
			 "operation":"UsersController#show","started_at":"2026-11-01T12:00:00Z","slo_target":99.5,"burn_rate":{"1h":14.4,"5m":20.1},
			 "failure_rate":{"1h":0.072},"url":"https://flare.am/a/11"},
			{"severity":"worth_a_look","id":12,"kind":"new_error","state":"reported","started_at":"2026-11-01T11:00:00Z","resolved_at":null,
			 "error":{"id":42},"url":"https://flare.am/a/12"}],"pagination":{"next":null}}`,
		"GET /api/v1/alerts/11": `{"severity":"needs_you","id":11,"kind":"fast_burn","state":"resolved","operation":"UsersController#show",
			"started_at":"2026-11-01T12:00:00Z","resolved_at":"2026-11-01T12:30:00Z","slo_target":99.5,"burn_rate":{"1h":14.4,"5m":null},
			"failure_rate":{"1h":0.072},"suspect_change":{"id":1,"revision":"0123456789ab","occurred_at":"2026-11-01T11:55:00Z"},"url":"https://flare.am/a/11"}`,
		"GET /api/v1/environments/7/alert_policy": `{` + environmentJSON + `,"enabled":true,"level":"balanced","slo_target":99.5,
			"deploy_regressions":false,"system_alerts":true,"overrides":[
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
		args       []string
		want       []string
		wantErrors string
	}{
		{[]string{"integrations", "list", "-e", "7"}, []string{
			"ID  KIND     NAME     STATE    NEEDS YOU  WORTH A LOOK",
			"3   slack    #alerts  enabled  yes        no",
			"4   webhook  -        failed   no         yes"}, ""},
		{[]string{"changes", "list", "-e", "7"}, []string{
			"Production: 1 deploys in the last 24 hours",
			"2026-11-01 07:00 EST  0123456 rollback  1m 30s"}, ""},
		{[]string{"errors", "list", "-e", "7"}, []string{
			"Production: unresolved errors in the last 24 hours, by count (unresolved 2, resolving 0, resolved 5, ignored 1)",
			"ID  COUNT  CLASS          MESSAGE",
			"42  17     NoMethodError  undefined method 'name' for nil[31m  app/models/user.rb:12  2026-11-01 07:00 EST"},
			"More errors: run the same command with --cursor next-errors"},
		{[]string{"errors", "view", "42"}, []string{
			"Error:           NoMethodError",
			"Events:          17 in the last 168 hours (3 unhandled)",
			"First revision:  abcdef1",
			"UsersController#show  15",
			"900  2026-11-01 07:00 EST  abcdef1",
			"Cause:     ActiveRecord::RecordNotFound: missing",
			"Trace:     55",
			"app/models/user.rb:12  name    app",
			"4 more frames"}, ""},
		{[]string{"traces", "list", "-e", "7"}, []string{
			"ID  STARTED               DURATION  SPANS  ROOT                  REASON  RULE",
			"5   2026-11-01 07:00 EST  1.5s      40     UsersController#show  slow    UsersController#show"}, ""},
		{[]string{"traces", "view", "5"}, []string{
			"UsersController#show: 1.5s, 3 spans, started 2026-11-01 07:00 EST",
			"0ms     1.5s             controller  UsersController#show",
			"12ms    900ms     x30    sql           User Load           app/models/user.rb:12"}, ""},
		{[]string{"trace-rules", "list", "-e", "7"}, []string{
			"ID  STATUS     RULE                  CAPTURE       CAPTURED  EXPIRES               ESTIMATE",
			"3   capturing  UsersController#show  slo_failures  2/5       2026-11-01 08:00 EST  about 45 minutes"}, ""},
		{[]string{"trace-rules", "view", "3"}, []string{
			"Rule:       3 UsersController#show",
			"Filters:    path starts with /users",
			"Captured:   2 of 5 (1 baseline)",
			"Started:    2026-11-01 07:00 EST by flare",
			"Analysis:   SQL took the most time",
			"Fix check:  Failures: 4/hour",
			"5   2026-11-01 07:00 EST  1.5s      40     UsersController#show  baseline"}, ""},
		{[]string{"trace-rules", "create", "-e", "7", "--dry-run"}, []string{
			"Production: dry run, nothing started",
			"web        UsersController#show  Keeps up to 5 requests    about 10 minutes  12 slow of 900",
			"job        EventJob              already active as rule 3"}, ""},
		{[]string{"metrics", "namespace", "-e", "7", "-n", "web", "--sort", "impact"}, []string{
			"OPERATION              COUNT  SUM    AVG    95% UNDER  ERROR   IMPACT",
			"UsersController#index  4      400ms  100ms             25.00%  42.5%"}, ""},
		{[]string{"metrics", "series", "-e", "7", "-n", "job", "--target", "EventJob", "--hours", "1"}, []string{
			"Production job: 4 runs, 1.5m total, 22.5s avg, 25.00% errors (2 minute buckets, data through 2026-11-01 07:01 EST)\n\nTIME",
			"2026-11-01 07:01 EST  1"}, ""},
		{[]string{"alerts", "view", "13"}, []string{"Prior count:  12000000 in 15 minutes"}, ""},
		{[]string{"alerts", "list", "-e", "7"}, []string{
			"11  2026-11-01 07:00 EST  fast_burn  needs_you     firing    UsersController#show",
			"12  2026-11-01 06:00 EST  new_error  worth_a_look  reported  error 42"}, ""},
		{[]string{"alerts", "view", "11"}, []string{
			"Alert:           11 fast_burn",
			"Resolved:        2026-11-01 07:30 EST",
			"SLO target:      99.5%",
			"Burn rate:       1h 14.4x\n",
			"Failure rate:    1h 7.20%",
			"Suspect deploy:  0123456789ab at 2026-11-01 06:55 EST"}, ""},
		{[]string{"alerts", "policy", "view", "-e", "7"}, []string{
			"Enabled:             yes",
			"Level:               balanced (99.5%)",
			"Deploy regressions:  no",
			"Hosts:               yes",
			"EventJob              job        -        EventJob              -            until unmuted",
			"UsersController#show  web        rails    UsersController#show  quiet (99%)  no"}, ""},
		{[]string{"alerts", "override", "set", "-e", "7", "-n", "job", "--target", "EventJob", "--mute", "1d"}, []string{
			"EventJob: alerts at the environment's level, balanced (99.5%), muted until 2026-11-02 07:00 EST"}, ""},
		{[]string{"alerts", "override", "remove", "-e", "7", "-n", "job", "--target", "EventJob"}, []string{
			"EventJob: no override, alerts at the environment's level, balanced (99.5%)"}, ""},
	} {
		output, errors, err := runCLI(t, test.args...)
		if err != nil {
			t.Errorf("%v: %v", test.args, err)
			continue
		}
		for _, want := range test.want {
			if !strings.Contains(output, want) {
				t.Errorf("%v: missing %q in:\n%s", test.args, want, output)
			}
		}
		if strings.Contains(output, "\x1b") {
			t.Errorf("%v: escape sequence reached the terminal:\n%q", test.args, output)
		}
		if test.wantErrors != "" && !strings.Contains(errors, test.wantErrors) {
			t.Errorf("%v: stderr %q, want %q", test.args, errors, test.wantErrors)
		}
	}
}

func TestTraceViewClampsSpanDepth(t *testing.T) {
	newFakeFlare(t, map[string]string{
		"GET /api/v1/traces/5": `{"trace":{"id":5,"root_name":"x","started_at":"2026-11-01T12:00:00Z","duration_ms":1,"span_count":2},
			"available":true,"spans":[{"id":"a","depth":-3,"name":"shallow","offset_ms":0,"duration_ms":1},
			{"id":"b","depth":100000000,"name":"deep","offset_ms":0,"duration_ms":1}]}`,
	})
	stdout, _, err := runCLI(t, "traces", "view", "5")
	if err != nil {
		t.Fatal(err)
	}
	// Columns pad to the widest span: one indented maxDepth levels.
	if !strings.Contains(stdout, "shallow") || !strings.Contains(stdout, strings.Repeat("  ", maxDepth)+"deep") || len(stdout) > 1000 {
		t.Fatalf("depth not clamped:\n%s", stdout)
	}
}

func TestTraceViewLabelsOutgoingRequests(t *testing.T) {
	// Span rows as Flare's trace presenter builds them: an outgoing request's
	// label is its method and host, with http_status and url beside it.
	newFakeFlare(t, map[string]string{
		"GET /api/v1/traces/5": `{"trace":{"id":5,"root_name":"GET /charges","started_at":"2026-11-01T12:00:00Z","duration_ms":90,"span_count":8},
			"available":true,"collapsed":true,"spans":[
			{"id":"root","depth":0,"name":"GET /charges","kind":"http","offset_ms":0,"duration_ms":90},
			{"id":"a","parent_id":"root","depth":1,"name":"GET","label":"GET api.stripe.com","kind":"http","http_status":503,
			 "url":"api.stripe.com/v1/charges","offset_ms":1,"duration_ms":40},
			{"id":"b","parent_id":"root","depth":1,"name":"GET","label":"GET api.example.com","kind":"http","http_status":404,"offset_ms":41,"duration_ms":5},
			{"id":"c","parent_id":"root","depth":1,"name":"GET","label":"GET api.example.com","kind":"http","offset_ms":46,"duration_ms":5,"status":"error"},
			{"id":"d","parent_id":"root","depth":1,"name":"sql.active_record","label":"Charge Load","kind":"sql","offset_ms":51,"duration_ms":2},
			{"id":"e","parent_id":"root","depth":1,"name":"GET","label":"GET api.example.com","kind":"http","http_status":200,
			 "url":"api.example.com/v2/events/1","offset_ms":53,"duration_ms":30,"count":3}]}`,
	})
	stdout, _, err := runCLI(t, "traces", "view", "5")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"http  GET /charges",
		"http    GET 503 api.stripe.com/v1/charges",
		"http    GET 404 api.example.com",
		"http    GET api.example.com",
		"sql     Charge Load",
		// A collapsed row's requests share a host but maybe not a path.
		"x3     http    GET 200 api.example.com",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("missing %q in:\n%s", want, stdout)
		}
	}
	if strings.Contains(stdout, "/v2/events/1") {
		t.Errorf("collapsed row shows one request's path:\n%s", stdout)
	}
}
