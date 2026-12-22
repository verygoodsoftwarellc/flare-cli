package command

import (
	"strings"
	"testing"
)

const countNounStats = `{"count":4,"sum":400,"avg":100,"error_count":1,"error_rate":25}`

func TestCountNounMatchesFlareUnitNames(t *testing.T) {
	for namespace, want := range map[string]string{
		"web": "requests", "job": "runs", "db": "queries", "view": "renders", "http": "calls", "cache": "calls", "": "calls",
	} {
		if got := countNoun(namespace); got != want {
			t.Errorf("countNoun(%q) = %q, want %q", namespace, got, want)
		}
	}
}

func TestMetricsSummariesCountInTheNamespacesUnit(t *testing.T) {
	envelope := `{` + environmentJSON + `,"namespace":"job","hours":24,"bucket":"hour",
		"buckets":["2026-11-01T12:00:00Z"],"data_through":null,"stats":` + countNounStats + `,
		"series":{"count":[4],"sum":[400],"error_count":[1]},"top_by_sum":[],"top_by_count":[]}`
	newFakeFlare(t, map[string]string{
		"GET /api/v1/environments/7/namespaces/job":        envelope,
		"GET /api/v1/environments/7/namespaces/job/series": envelope,
		"GET /api/v1/environments/7/metrics": `{` + environmentJSON + `,"hours":24,"bucket":"hour","group_by":[],"sort":"sum",
			"data_through":null,"total":` + countNounStats + `,"groups":[]}`,
	})

	const runs = "4 runs, 400ms total, 100ms avg, 25.00% errors"
	for _, args := range [][]string{
		{"metrics", "namespace-overview", "-e", "7", "-n", "job"},
		{"metrics", "series", "-e", "7", "-n", "job"},
		{"metrics", "query", "-e", "7", "-n", "job"},
	} {
		output, _, err := runCLI(t, args...)
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if !strings.Contains(output, runs) {
			t.Errorf("%v: missing %q in:\n%s", args, runs, output)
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
