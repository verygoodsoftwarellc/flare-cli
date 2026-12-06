package command

import "testing"

func TestTraceRulesCreateRequiresAnArrayOfFilterObjects(t *testing.T) {
	fake := newFakeFlare(t, nil)
	for _, input := range []string{`null`, `[null]`, `[4]`, `[{"field":"url.path"},[]]`} {
		assertRejected(t, []string{"trace-rules", "create", "-e", "7", "--filters", input, "--dry-run"}, "filters must be a JSON array of filter objects")
	}
	if len(fake.requests) != 0 {
		t.Fatal("invalid filters reached the API")
	}
	if _, _, err := runCLI(t, "trace-rules", "create", "-e", "7", "--filters", "[]", "--dry-run"); err != nil {
		t.Fatal(err)
	}
	if got, ok := fake.last(t).body["filters"].([]any); !ok || len(got) != 0 {
		t.Fatalf("empty filters = %#v, want []", fake.last(t).body["filters"])
	}
}
