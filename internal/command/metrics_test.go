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
