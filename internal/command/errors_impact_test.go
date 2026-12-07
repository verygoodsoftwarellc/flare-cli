package command

import (
	"net/http"
	"strings"
	"testing"
)

func TestErrorsListSortByImpact(t *testing.T) {
	fake := newFakeFlare(t, map[string]string{
		"GET /api/v1/environments/7/errors": `{"environment":{"name":"Production"},"sort":"impact","errors":[
			{"id":2,"error_class":"Timeout","failed":12.34,"failed_operation":"Jobs::Refresh"},
			{"id":1,"error_class":"Unavailable","failed":0},
			{"id":3,"error_class":"Unknown","failed":null}
		]}`,
	})
	output, _, err := runCLI(t, "errors", "list", "-e", "7", "--sort", "impact")
	if err != nil {
		t.Fatal(err)
	}
	if got := fake.last(t).query.Get("sort"); got != "impact" {
		t.Fatalf("sort = %q, want impact", got)
	}
	for _, want := range []string{"IMPACT", "12.34%", "Jobs::Refresh", "0.00%"} {
		if !strings.Contains(output, want) {
			t.Errorf("output missing %q:\n%s", want, output)
		}
	}
	for _, line := range strings.Split(output, "\n") {
		if strings.Contains(line, "Unknown") && strings.Contains(line, "%") {
			t.Errorf("unknown impact should be blank: %q", line)
		}
	}
}

func TestErrorsListImpactRespectsServerSortAndScope(t *testing.T) {
	fake := newFakeFlare(t, map[string]string{
		"GET /api/v1/environments/7/errors": `{"sort":"count"}`,
	})
	output, _, err := runCLI(t, "errors", "list", "-e", "7", "--sort", "impact")
	if err != nil || strings.Contains(output, "IMPACT") {
		t.Fatalf("server used count, got %q with error %v", output, err)
	}
	if got := fake.last(t).query.Get("sort"); got != "impact" {
		t.Fatalf("sort = %q, want impact", got)
	}
	assertRejected(t, []string{"errors", "list", "-e", "7", "--sort", "impact", "--operation", "Jobs::Refresh"}, "operation only sorts by count")

	fake.mutex.Lock()
	fake.status = http.StatusForbidden
	fake.respond = func(*http.Request) string { return `{"detail":"This token requires the metrics:read scope."}` }
	fake.mutex.Unlock()
	assertRejected(t, []string{"errors", "list", "-e", "7", "--sort", "impact"}, "requires the metrics:read scope")
}

func TestErrorsListDoesNotClaimARequestedSortTheServerOmitted(t *testing.T) {
	fake := newFakeFlare(t, map[string]string{
		"GET /api/v1/environments/7/errors": `{"environment":{"name":"Production"},"state":"unresolved","hours":24,"errors":[{"id":42,"error_class":"Timeout"}]}`,
	})
	output, _, err := runCLI(t, "errors", "list", "-e", "7", "--sort", "impact")
	if err != nil || strings.Contains(output, ", by ") || strings.Contains(output, "IMPACT") || !strings.Contains(output, "Timeout") {
		t.Fatalf("wanted rows without a claimed sort, got %q with error %v", output, err)
	}
	if got := fake.last(t).query.Get("sort"); got != "impact" {
		t.Fatalf("sort = %q, want impact", got)
	}
}
