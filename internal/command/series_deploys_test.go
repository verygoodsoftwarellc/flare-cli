package command

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

const seriesDeploysPath = "GET /api/v1/environments/1/namespaces/web/series"

func seriesBody(changes string) string {
	return `{"environment":{"id":1,"project_id":1,"name":"Production"},"namespace":"web","hours":6,"bucket":"minute",
		"as_of":"2026-11-20T15:02:00Z","window_start":"2026-11-20T14:00:00Z","window_end":"2026-11-20T15:02:00Z",
		"buckets":["2026-11-20T14:00:00Z","2026-11-20T15:00:00Z"],"selector":{"target":"UsersController#index"},
		"data_through":"2026-11-20T15:01:00Z","stats":{"count":3,"sum":90,"avg":30,"error_count":1,"error_rate":33.33},
		"series":{"count":[2,1],"sum":[40,50],"error_count":[0,1]},"changes":` + changes + `}`
}

func TestSeriesListsTheWindowsDeploys(t *testing.T) {
	newFakeFlare(t, map[string]string{seriesDeploysPath: seriesBody(`[
		{"id":3,"kind":"deploy","title":"Deploy","revision":"rel-2026-11-20-hotfix","previous_revision":"9f8e7d6c5b4a","rollback":false,"occurred_at":"2026-11-20T15:00:30Z","finished_at":null,"rollout_seconds":null,"bucket":"2026-11-20T15:00:00Z"},
		{"id":2,"kind":"deploy","title":"Deploy","revision":"9f8e7d6c5b4a39281706","previous_revision":"a1b2c3d4e5f6","rollback":true,"occurred_at":"2026-11-20T14:05:00Z","finished_at":"2026-11-20T14:07:05Z","rollout_seconds":125,"bucket":"2026-11-20T14:00:00Z"}]`)})
	text, _, err := runCLI(t, "metrics", "series", "-e", "1", "-n", "web", "--target", "UsersController#index")
	if err != nil {
		t.Fatal(err)
	}

	buckets, deploys, found := strings.Cut(text, "\nDeploys\n")
	if !found {
		t.Fatalf("missing Deploys section in:\n%s", text)
	}
	if !strings.Contains(buckets, "2026-11-20 10:00 EST") || strings.Contains(buckets, "rollback") {
		t.Fatalf("bucket table changed:\n%s", buckets)
	}
	lines := strings.Split(strings.TrimRight(deploys, "\n"), "\n")
	want := [][]string{
		{"TIME", "REVISION", "ROLLOUT"},
		{"2026-11-20", "10:00", "EST", "rel-2026-11-", "rolling", "out"},
		{"2026-11-20", "09:05", "EST", "9f8e7d6", "rollback", "2m", "5s"},
	}
	if len(lines) != len(want) {
		t.Fatalf("want %d deploy lines, got:\n%s", len(want), deploys)
	}
	for index, fields := range want {
		if got := strings.Fields(lines[index]); strings.Join(got, " ") != strings.Join(fields, " ") {
			t.Errorf("line %d = %q, want fields %q", index, lines[index], fields)
		}
	}
}

func TestSeriesWithoutDeploysPrintsOnlyTheBuckets(t *testing.T) {
	newFakeFlare(t, map[string]string{seriesDeploysPath: seriesBody(`[]`)})
	text, _, err := runCLI(t, "metrics", "series", "-e", "1", "-n", "web", "--target", "UsersController#index")
	if err != nil {
		t.Fatal(err)
	}
	want := "Production web: 3 requests, 90ms total, 30ms avg, 33.33% errors (2 minute buckets, data through 2026-11-20 10:01 EST)\n\n" +
		"TIME                  COUNT  SUM   AVG   ERROR\n" +
		"2026-11-20 09:00 EST  2      40ms  20ms  0.00%\n" +
		"2026-11-20 10:00 EST  1      50ms  50ms  100.00%\n"
	if text != want {
		t.Fatalf("got:\n%q\nwant:\n%q", text, want)
	}
}

func TestSeriesJSONStaysTheRawBody(t *testing.T) {
	body := seriesBody(`[{"id":2,"kind":"deploy","title":"Deploy","revision":"abc1234","previous_revision":null,"rollback":true,"occurred_at":"2026-11-20T14:05:00Z","finished_at":null,"rollout_seconds":null,"bucket":"2026-11-20T14:00:00Z"}]`)
	newFakeFlare(t, map[string]string{seriesDeploysPath: body})
	text, _, err := runCLI(t, "metrics", "series", "-e", "1", "-n", "web", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var want bytes.Buffer
	if err := json.Indent(&want, []byte(body), "", "  "); err != nil {
		t.Fatal(err)
	}
	if text != want.String()+"\n" {
		t.Fatalf("--json is not the raw body:\n%s", text)
	}
}
