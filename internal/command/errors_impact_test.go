package command

import (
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
