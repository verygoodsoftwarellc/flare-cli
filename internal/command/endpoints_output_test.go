package command

import (
	"strings"
	"testing"
)

const environmentJSON = `"environment":{"id":7,"project_id":1,"name":"Production","kind":"production"}`

func TestEndpointCommandsRenderTables(t *testing.T) {
	newFakeFlare(t, map[string]string{
		"GET /api/v1/environments/7/integrations": `{` + environmentJSON + `,"integrations":[
			{"id":3,"kind":"slack","name":"#alerts","state":"enabled","urgent":true,"heads_up":false},
			{"id":4,"kind":"webhook","state":"failed","urgent":true,"heads_up":true}]}`,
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
	})
	for _, test := range []struct {
		args       []string
		want       []string
		wantErrors string
	}{
		{[]string{"integrations", "list", "-e", "7"}, []string{
			"ID  KIND     NAME     STATE    URGENT  HEADS UP",
			"3   slack    #alerts  enabled  yes     no",
			"4   webhook  -        failed   yes     yes"}, ""},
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
