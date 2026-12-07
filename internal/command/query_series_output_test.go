package command

import "testing"

func TestMetricsQuerySeriesRequiresJSONOutput(t *testing.T) {
	fake := newFakeFlare(t, nil)
	assertRejected(t, []string{"metrics", "query", "-e", "7", "--series"}, "--series requires --json")
	if len(fake.requests) != 0 {
		t.Fatal("a series request without JSON output reached the API")
	}
	if _, _, err := runCLI(t, "metrics", "query", "-e", "7", "--series", "--json"); err != nil {
		t.Fatal(err)
	}
	if got := fake.last(t).query.Get("series"); got != "true" {
		t.Fatalf("series = %q, want true", got)
	}
}
