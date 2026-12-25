package command

import (
	"testing"
)

// Bodies shaped like Flare's Alerts::Payload.incident_json for its
// system_high and system_critical kinds (Alerts::SystemUsage).
const (
	memoryAlert = `{"severity":"needs_you","id":41,"kind":"system_critical","state":"firing","namespace":"system","service":"web-1",
		"target":"memory","operation":"web-1","started_at":"2026-12-22T15:04:00Z","resource":"memory","host":"web-1",
		"percent":96.4,"threshold":95,"window_minutes":5,"total_bytes":2147483648,"url":"https://flare.am/h/web-1"}`
	diskAlert = `{"severity":"worth_a_look","id":42,"kind":"system_high","state":"resolved","namespace":"system","service":"db-1",
		"target":"disk:/data","operation":"db-1","started_at":"2026-12-22T15:04:00Z","resolved_at":"2026-12-22T16:00:00Z",
		"resource":"disk","host":"db-1","percent":87.0,"threshold":85,"window_minutes":5,"total_bytes":250059350016,
		"url":"https://flare.am/h/db-1"}`
	throttledAlert = `{"severity":"worth_a_look","id":43,"kind":"system_high","state":"firing","namespace":"system","service":"worker-1",
		"target":"cpu","operation":"worker-1","started_at":"2026-12-22T15:04:00Z","resource":"cpu_throttled","host":"worker-1",
		"percent":9.96,"threshold":25,"window_minutes":30,"url":"https://flare.am/h/worker-1"}`
)

func TestAlertsViewShowsHostUsage(t *testing.T) {
	newFakeFlare(t, map[string]string{
		"GET /api/v1/alerts/41": memoryAlert,
		"GET /api/v1/alerts/42": diskAlert,
		"GET /api/v1/alerts/43": throttledAlert,
	})
	for _, test := range []struct {
		id   string
		want string
	}{
		{"41", `Alert:      41 system_critical
Severity:   needs_you
State:      firing
Operation:  web-1
Started:    2026-12-22 10:04 EST
Usage:      Memory at 96% of 2 GB for 5 minutes (alerts at 95%)
URL:        https://flare.am/h/web-1
`},
		{"42", `Alert:      42 system_high
Severity:   worth_a_look
State:      resolved
Operation:  db-1
Started:    2026-12-22 10:04 EST
Resolved:   2026-12-22 11:00 EST
Usage:      Disk /data at 87% of 233 GB for 5 minutes (alerts at 85%)
URL:        https://flare.am/h/db-1
`},
		{"43", `Alert:      43 system_high
Severity:   worth_a_look
State:      firing
Operation:  worker-1
Started:    2026-12-22 10:04 EST
Usage:      CPU throttled at 10% for 30 minutes (alerts at 25%)
URL:        https://flare.am/h/worker-1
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

// Expected values from ActiveSupport::NumberHelper.number_to_human_size,
// which Flare's alert summaries use.
func TestHumanSizeMatchesRails(t *testing.T) {
	for bytes, want := range map[int64]string{
		1: "1 Byte", 512: "512 Bytes", 1024: "1 KB", 1048575: "1020 KB", 2147483648: "2 GB", 3997696000: "3.72 GB",
		8000000000: "7.45 GB", 107374182400: "100 GB", 250059350016: "233 GB", 1099511627776: "1 TB",
	} {
		if got := humanSize(bytes); got != want {
			t.Errorf("humanSize(%d) = %q, want %q", bytes, got, want)
		}
	}
}
