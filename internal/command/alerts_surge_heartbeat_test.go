package command

import (
	"strings"
	"testing"
)

// Bodies shaped like Flare's Api::V1::AlertPresenter.alert, which is
// Alerts::Payload.incident_json plus severity.
const (
	spikeAlert = `{"severity":"worth_a_look","id":21,"kind":"error_spike","state":"reported","operation":"UsersController#show",
		"started_at":"2026-12-16T15:04:00Z","error":{"id":42,"fingerprint":"f1","error_class":"NoMethodError",
		"message":"undefined method 'name' for nil","location":"app/models/user.rb:12","first_seen_at":"2026-11-01T12:00:00Z",
		"unhandled":true,"count":1200,"hourly_average":2.5,"baseline_hours":168},"url":"https://flare.am/e/42"}`
	quietSpikeAlert = `{"severity":"worth_a_look","id":22,"kind":"error_spike","state":"reported","operation":"EventJob",
		"started_at":"2026-12-16T15:04:00Z","error":{"id":43,"count":20,"hourly_average":0.0,"baseline_hours":30},"url":"https://flare.am/e/43"}`
	sprayAlert = `{"severity":"worth_a_look","id":23,"kind":"error_spray","state":"reported","operation":"15 operations",
		"started_at":"2026-12-16T15:04:00Z","error":{"id":44,"error_class":"Redis::TimeoutError","operation_count":15,
		"new_operation_count":12,"new_operations":["A#a","B#b","C#c","D#d","E#e","F#f","G#g","H#h","I#i","J#j"]},
		"url":"https://flare.am/e/44"}`
	missedAlert = `{"severity":"needs_you","id":31,"kind":"missed_heartbeat","state":"firing","target":"backup","operation":"backup",
		"started_at":"2026-12-15T03:15:00Z","heartbeat_id":5,"due_at":"2026-12-15T03:00:00Z","last_seen_at":"2026-12-14T03:01:00Z",
		"url":"https://flare.am/a/31"}`
	firstMissedAlert = `{"severity":"worth_a_look","id":32,"kind":"missed_heartbeat","state":"resolved","target":"backup",
		"operation":"backup","started_at":"2026-12-15T03:15:00Z","resolved_at":"2026-12-15T03:20:00Z","heartbeat_id":5,
		"due_at":"2026-12-15T03:00:00Z","url":"https://flare.am/a/32"}`
	failedAlert = `{"severity":"needs_you","id":33,"kind":"failed_heartbeat","state":"firing","target":"backup","operation":"backup",
		"started_at":"2026-12-15T03:01:00Z","heartbeat_id":5,"message":"disk full","exit_code":2,"url":"https://flare.am/a/33"}`
	bareFailedAlert = `{"severity":"needs_you","id":34,"kind":"failed_heartbeat","state":"firing","target":"backup","operation":"backup",
		"started_at":"2026-12-15T03:01:00Z","heartbeat_id":5,"url":"https://flare.am/a/34"}`
)

func TestAlertsViewShowsSurgeAndHeartbeatNumbers(t *testing.T) {
	newFakeFlare(t, map[string]string{
		"GET /api/v1/alerts/21": spikeAlert,
		"GET /api/v1/alerts/22": quietSpikeAlert,
		"GET /api/v1/alerts/23": sprayAlert,
		"GET /api/v1/alerts/31": missedAlert,
		"GET /api/v1/alerts/32": firstMissedAlert,
		"GET /api/v1/alerts/33": failedAlert,
		"GET /api/v1/alerts/34": bareFailedAlert,
	})
	for _, test := range []struct {
		id   string
		want string
	}{
		{"21", `Alert:      21 error_spike
Severity:   worth_a_look
State:      reported
Operation:  UsersController#show
Started:    2026-12-16 10:04 EST
Spike:      1200 this hour, usually 2.5 an hour (averaged over 168 hours)
Error:      42 NoMethodError app/models/user.rb:12
Message:    undefined method 'name' for nil
URL:        https://flare.am/e/42
`},
		{"22", `Alert:      22 error_spike
Severity:   worth_a_look
State:      reported
Operation:  EventJob
Started:    2026-12-16 10:04 EST
Spike:      20 this hour, usually close to none (averaged over 30 hours)
Error:      43
URL:        https://flare.am/e/43
`},
		{"23", `Alert:           23 error_spray
Severity:        worth_a_look
State:           reported
Operation:       15 operations
Started:         2026-12-16 10:04 EST
Spread:          Hit 12 new operations this hour
New operations:  A#a, B#b, C#c, D#d, E#e, F#f, G#g, H#h, I#i, J#j and 2 more
Error:           44 Redis::TimeoutError
URL:             https://flare.am/e/44
`},
		{"31", `Alert:      31 missed_heartbeat
Severity:   needs_you
State:      firing
Operation:  backup
Started:    2026-12-14 22:15 EST
Heartbeat:  5
Expected:   2026-12-14 22:00 EST
Last run:   2026-12-13 22:01 EST
URL:        https://flare.am/a/31
`},
		{"32", `Alert:      32 missed_heartbeat
Severity:   worth_a_look
State:      resolved
Operation:  backup
Started:    2026-12-14 22:15 EST
Resolved:   2026-12-14 22:20 EST
Heartbeat:  5
Expected:   2026-12-14 22:00 EST
URL:        https://flare.am/a/32
`},
		{"33", `Alert:      33 failed_heartbeat
Severity:   needs_you
State:      firing
Operation:  backup
Started:    2026-12-14 22:01 EST
Heartbeat:  5
Failure:    Exit code 2: disk full
URL:        https://flare.am/a/33
`},
		{"34", `Alert:      34 failed_heartbeat
Severity:   needs_you
State:      firing
Operation:  backup
Started:    2026-12-14 22:01 EST
Heartbeat:  5
URL:        https://flare.am/a/34
`},
	} {
		output, _, err := runCLI(t, "alerts", "view", test.id)
		if err != nil {
			t.Errorf("alerts view %s: %v", test.id, err)
			continue
		}
		if output != test.want {
			t.Errorf("alerts view %s:\n%s\nwant:\n%s", test.id, output, test.want)
		}
	}
}

func TestAlertsListHelpNamesEveryKind(t *testing.T) {
	root := newRootCommand("flare-cli")
	list, _, err := root.Find([]string{"alerts", "list"})
	if err != nil {
		t.Fatal(err)
	}
	// Flare's AlertIncidentRecord kinds.
	for _, kind := range []string{"fast_burn", "slow_burn", "silence", "deploy_regression", "new_error", "error_regression",
		"error_spike", "error_spray", "missed_heartbeat", "failed_heartbeat"} {
		if !strings.Contains(list.Long, kind) {
			t.Errorf("alerts list help doesn't name %s", kind)
		}
	}
}
