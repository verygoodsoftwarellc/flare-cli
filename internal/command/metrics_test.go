package command

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBucketTimesAreLocalLikeTheWebCharts(t *testing.T) {
	through := "2026-11-03T14:04:00Z"
	for _, test := range []struct{ got, want string }{
		{bucketTime("2026-11-03T14:02:00Z", "minute"), "2026-11-03 09:02 EST"},
		{bucketTime("2026-11-03T03:00:00Z", "hour"), "2026-11-02 22:00 EST"},
		{bucketTime("2026-11-03T00:00:00Z", "day"), "2026-11-03"},
		{bucketTime("not a time", "hour"), "not a time"},
		{dataThrough(&through, "minute"), "data through 2026-11-03 09:04 EST"},
		{dataThrough(nil, "minute"), "no data"},
	} {
		if test.got != test.want {
			t.Errorf("got %q, want %q", test.got, test.want)
		}
	}
}

func TestBucketTimesStayDistinctWhenClocksFallBack(t *testing.T) {
	first, second := bucketTime("2026-11-01T05:00:00Z", "hour"), bucketTime("2026-11-01T06:00:00Z", "hour")
	if first != "2026-11-01 01:00 EDT" || second != "2026-11-01 01:00 EST" {
		t.Fatalf("got %q and %q", first, second)
	}
}

func TestOverviewTableShowsTopOperations(t *testing.T) {
	var query string
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		query = request.URL.RawQuery
		_, _ = writer.Write([]byte(`{"overviews":[{"environment":{"id":1,"project_id":1,"name":"Production"},"namespaces":[
			{"namespace":"web","impact":100,"count":10,"sum":500,"avg":50,"error_rate":0,"operations":[{"operation":"UsersController#index","impact":80,"count":4,"sum":400,"avg":100,"error_rate":25}]},
			{"namespace":"job","impact":0,"count":0,"sum":0,"avg":0,"error_rate":0,"operations":[]}
		]}]}`))
	}))
	defer server.Close()
	t.Setenv("FLARE_TOKEN", "flare_pat_test")

	output := &bytes.Buffer{}
	options := &rootOptions{name: "flare-cli", apiURL: server.URL, output: output, errors: &bytes.Buffer{}}
	command := newOverviewCommand(options, "overview")
	command.SetArgs([]string{"-e", "1", "--sort", "count", "--limit", "1"})
	if err := command.Execute(); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(query, "sort=count") || !strings.Contains(query, "limit=1") {
		t.Fatalf("query = %s", query)
	}
	text := output.String()
	for _, want := range []string{"Production web: top operations by count", "UsersController#index", "25.00%", "80.0%"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in:\n%s", want, text)
		}
	}
	if strings.Contains(text, "Production job: top") {
		t.Fatalf("empty namespace got a section:\n%s", text)
	}
}

func TestNamespaceSortsAndShowsWebAndJobByNinetyFifthPercentile(t *testing.T) {
	fake := newFakeFlare(t, map[string]string{
		"GET /api/v1/environments/7/namespaces/web/operations": `{` + environmentJSON + `,"namespace":"web","operations":[
			{"operation":"HomeController#show","impact":10,"count":90,"sum":900,"avg":10,"error_rate":0,"measured":90,"under_ms":{"50":1,"95":2.5,"99":5}},
			{"operation":"ReportsController#index","impact":60,"count":4,"sum":6000,"avg":1500,"error_rate":0,"measured":4,"under_ms":{"50":1000,"95":300000,"99":null}},
			{"operation":"ExportsController#create","impact":20,"count":2,"sum":700000,"avg":350000,"error_rate":50,"measured":2,"under_ms":{"50":null,"95":null,"99":null}},
			{"operation":"LegacyController#index","impact":10,"count":10,"sum":100,"avg":10,"error_rate":0,"measured":0,"under_ms":null}],
			"pagination":{"next":null,"previous":null}}`,
		"GET /api/v1/environments/7/namespaces/db/operations": `{` + environmentJSON + `,"namespace":"db","operations":[
			{"operation":"users SELECT","impact":100,"count":3,"sum":30,"avg":10,"error_rate":0}],"pagination":{"next":null,"previous":null}}`,
	})

	output, _, err := runCLI(t, "metrics", "namespace", "-e", "7", "-n", "web", "--sort", "under_95")
	if err != nil {
		t.Fatal(err)
	}
	if got := fake.last(t).query.Get("sort"); got != "under_95" {
		t.Fatalf("sort = %q, want under_95", got)
	}
	want := "OPERATION                 COUNT  SUM    AVG     95% UNDER  ERROR   IMPACT\n" +
		"HomeController#show       90     900ms  10ms    2.5ms      0.00%   10.0%\n" +
		"ReportsController#index   4      6.0s   1.5s    5m         0.00%   60.0%\n" +
		"ExportsController#create  2      11.7m  350.0s  over 5m    50.00%  20.0%\n" +
		"LegacyController#index    10     100ms  10ms               0.00%   10.0%\n"
	if output != want {
		t.Fatalf("got:\n%s\nwant:\n%s", output, want)
	}

	if _, _, err := runCLI(t, "metrics", "namespace", "-e", "7", "-n", "job", "--sort", "under_95"); err != nil {
		t.Fatal(err)
	}
	if got := fake.last(t).query.Get("sort"); got != "under_95" {
		t.Fatalf("job sort = %q, want under_95", got)
	}

	fake.mutex.Lock()
	sent := len(fake.requests)
	fake.mutex.Unlock()
	assertRejected(t, []string{"metrics", "namespace", "-e", "7", "-n", "db", "--sort", "under_95"}, "under_95 sorts web and job operations only")
	assertRejected(t, []string{"metrics", "namespace", "-e", "7", "-n", "web", "--sort", "fastest"}, "sort must be one of count, sum, avg, error_rate, slow, slo, impact, under_95")
	assertRejected(t, []string{"metrics", "overview", "-e", "7", "--sort", "under_95"}, "sort must be one of")
	fake.mutex.Lock()
	rejected := fake.requests[sent:]
	fake.mutex.Unlock()
	if len(rejected) != 0 {
		t.Fatalf("rejected sorts still reached Flare: %+v", rejected)
	}

	output, _, err = runCLI(t, "metrics", "namespace", "-e", "7", "-n", "db")
	if err != nil {
		t.Fatal(err)
	}
	want = "OPERATION     COUNT  SUM   AVG   ERROR  IMPACT\n" +
		"users SELECT  3      30ms  10ms  0.00%  100.0%\n"
	if output != want {
		t.Fatalf("db table changed, got:\n%s\nwant:\n%s", output, want)
	}
}
