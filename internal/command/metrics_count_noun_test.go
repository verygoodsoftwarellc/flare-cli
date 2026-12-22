package command

import (
	"fmt"
	"strings"
	"testing"
)

const countNounStats = `"stats":{"count":4,"sum":400,"avg":100,"error_count":1,"error_rate":25}`

func countNounEnvelope(namespace string) string {
	return `{` + environmentJSON + fmt.Sprintf(`,"namespace":%q,`, namespace) + `"hours":24,"bucket":"hour",
		"buckets":["2026-11-01T12:00:00Z"],"data_through":null,` + countNounStats + `,
		"series":{"count":[4],"sum":[400],"error_count":[1]},"top_by_sum":[],"top_by_count":[]}`
}

func TestMetricsSummariesCountInEachNamespacesUnit(t *testing.T) {
	query := `{` + environmentJSON + `,"hours":24,"bucket":"hour","group_by":[],"sort":"sum","data_through":null,
		"total":{"count":4,"sum":400,"avg":100,"error_count":1,"error_rate":25},"groups":[]}`
	for namespace, noun := range map[string]string{
		"web": "requests", "job": "runs", "db": "queries", "view": "renders", "http": "calls", "cache": "calls",
	} {
		newFakeFlare(t, map[string]string{
			"GET /api/v1/environments/7/namespaces/" + namespace:             countNounEnvelope(namespace),
			"GET /api/v1/environments/7/namespaces/" + namespace + "/series": countNounEnvelope(namespace),
			"GET /api/v1/environments/7/metrics":                             query,
		})
		want := fmt.Sprintf("4 %s, 400ms total, 100ms avg, 25.00%% errors", noun)
		for _, args := range [][]string{
			{"metrics", "namespace-overview", "-e", "7", "-n", namespace},
			{"metrics", "series", "-e", "7", "-n", namespace},
			{"metrics", "query", "-e", "7", "-n", namespace},
		} {
			output, _, err := runCLI(t, args...)
			if err != nil {
				t.Fatalf("%v: %v", args, err)
			}
			if !strings.Contains(output, want) {
				t.Errorf("%v: missing %q in:\n%s", args, want, output)
			}
		}
	}

	output, _, err := runCLI(t, "metrics", "query", "-e", "7")
	if err != nil {
		t.Fatal(err)
	}
	if want := "Production: 4 calls, 400ms total, 100ms avg, 25.00% errors (no data)\n"; output != want {
		t.Errorf("query across namespaces got %q, want %q", output, want)
	}
}
