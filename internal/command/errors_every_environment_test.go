package command

import (
	"net/url"
	"reflect"
	"strings"
	"testing"
)

const errorsPage = `"hours":24,"window_start":"2026-10-31T12:00:00Z","state":"unresolved","sort":"count","operation":null,
	"state_counts":{"unresolved":3,"resolving":0,"resolved":5,"ignored":1},"pagination":{"next":null}`

func TestErrorsListWithoutEnvironmentListsEveryEnvironment(t *testing.T) {
	fake := newFakeFlare(t, map[string]string{
		"GET /api/v1/errors": `{"environment":null,` + errorsPage + `,"errors":[
			{"id":42,"error_class":"NoMethodError","message":"undefined method","location":"app/models/user.rb:12",
			 "last_seen_at":"2026-11-01T12:00:00Z","count":17,"environment":{"id":7,"project_id":1,"name":"Production","kind":"production"}},
			{"id":43,"error_class":"Timeout","message":"execution expired","location":"app/jobs/sync.rb:4",
			 "last_seen_at":"2026-11-01T12:00:00Z","count":2,"environment":{"id":8,"project_id":1,"name":"Staging","kind":"other"}}]}`,
	})
	output, _, err := runCLI(t, "errors", "list", "--sort", "count", "--hours", "48")
	if err != nil {
		t.Fatal(err)
	}
	sent := fake.last(t)
	if sent.path != "/api/v1/errors" {
		t.Fatalf("path = %q, want /api/v1/errors", sent.path)
	}
	want := url.Values{"hours": {"48"}, "state": {"unresolved"}, "sort": {"count"}, "limit": {"50"}}
	if !reflect.DeepEqual(sent.query, want) {
		t.Errorf("query = %v, want %v", sent.query, want)
	}
	for _, line := range []string{
		"Every environment: unresolved errors in the last 24 hours, by count (unresolved 3, resolving 0, resolved 5, ignored 1)",
		"ID  ENVIRONMENT     COUNT  CLASS          MESSAGE            LOCATION               LAST SEEN",
		"42  Production (7)  17     NoMethodError  undefined method   app/models/user.rb:12  2026-11-01 07:00 EST",
		"43  Staging (8)     2      Timeout        execution expired  app/jobs/sync.rb:4     2026-11-01 07:00 EST",
	} {
		if !strings.Contains(output, line) {
			t.Errorf("output missing %q:\n%s", line, output)
		}
	}
}

func TestErrorsListOperationNeedsEnvironment(t *testing.T) {
	fake := newFakeFlare(t, nil)
	assertRejected(t, []string{"errors", "list", "--operation", "EventJob"}, "operation needs --environment")
	if len(fake.requests) != 0 {
		t.Fatal("--operation without --environment reached the API")
	}
}

func TestErrorsListWithEnvironmentIsUnchanged(t *testing.T) {
	fake := newFakeFlare(t, map[string]string{
		"GET /api/v1/environments/7/errors": `{` + environmentJSON + `,` + errorsPage + `,"errors":[
			{"id":42,"error_class":"NoMethodError","message":"undefined method","location":"app/models/user.rb:12",
			 "last_seen_at":"2026-11-01T12:00:00Z","count":17}]}`,
	})
	output, _, err := runCLI(t, "errors", "list", "-e", "7")
	if err != nil {
		t.Fatal(err)
	}
	if got := fake.last(t).path; got != "/api/v1/environments/7/errors" {
		t.Fatalf("path = %q, want /api/v1/environments/7/errors", got)
	}
	want := "Production: unresolved errors in the last 24 hours, by count (unresolved 3, resolving 0, resolved 5, ignored 1)\n\n" +
		"ID  COUNT  CLASS          MESSAGE           LOCATION               LAST SEEN\n" +
		"42  17     NoMethodError  undefined method  app/models/user.rb:12  2026-11-01 07:00 EST\n"
	if output != want {
		t.Errorf("output = %q, want %q", output, want)
	}
}
