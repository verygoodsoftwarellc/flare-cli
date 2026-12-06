package command

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestTraceRulesCreateRequiresAnArrayOfFilterObjects(t *testing.T) {
	fake := newFakeFlare(t, nil)
	for _, input := range []string{`null`, `[null]`, `[4]`, `[{"field":"url.path"},[]]`} {
		assertRejected(t, []string{"trace-rules", "create", "-e", "7", "--filters", input, "--dry-run"}, "filters must be a JSON array of filter objects")
	}
	filter := `{"field":"url.path","op":"prefix","value":"/items"}`
	tooMany := "[" + strings.Repeat(filter+",", maxTraceFilters) + filter + "]"
	assertRejected(t, []string{"trace-rules", "create", "-e", "7", "--filters", tooMany, "--dry-run"}, "filters accepts at most")
	if len(fake.requests) != 0 {
		t.Fatal("invalid filters reached the API")
	}
	if _, _, err := runCLI(t, "trace-rules", "create", "-e", "7", "--filters", "[]", "--dry-run"); err != nil {
		t.Fatal(err)
	}
	if got, ok := fake.last(t).body["filters"].([]any); !ok || len(got) != 0 {
		t.Fatalf("empty filters = %#v, want []", fake.last(t).body["filters"])
	}
	if _, _, err := runCLI(t, "trace-rules", "create", "-e", "7", "--filters", "["+filter+"]", "--dry-run"); err != nil {
		t.Fatal(err)
	}
	want := []any{map[string]any{"field": "url.path", "op": "prefix", "value": "/items"}}
	if got := fake.last(t).body["filters"]; !reflect.DeepEqual(got, want) {
		t.Fatalf("filters = %#v, want %#v", got, want)
	}
	maximum := "[" + strings.Repeat(filter+",", maxTraceFilters-1) + filter + "]"
	if _, _, err := runCLI(t, "trace-rules", "create", "-e", "7", "--filters", maximum, "--dry-run"); err != nil {
		t.Fatal(err)
	}
	if got, expected := fake.last(t).body["filters"], slices.Repeat(want, maxTraceFilters); !reflect.DeepEqual(got, expected) {
		t.Fatalf("filters at the limit = %#v, want %#v", got, expected)
	}
}
