package command

import "testing"

func TestErrorsViewChecksExplicitSampleID(t *testing.T) {
	fake := newFakeFlare(t, nil)
	for _, value := range []string{"0", "-1"} {
		assertRejected(t, []string{"errors", "view", "42", "--sample-id", value}, "sample-id must be a positive whole number")
	}
	if len(fake.requests) != 0 {
		t.Fatal("invalid sample IDs reached the API")
	}
	if _, _, err := runCLI(t, "errors", "view", "42"); err != nil {
		t.Fatal(err)
	}
	if fake.last(t).query.Has("sample_id") {
		t.Fatal("default lookup should let the server choose a sample")
	}
	if _, _, err := runCLI(t, "errors", "view", "42", "--sample-id", "7"); err != nil {
		t.Fatal(err)
	}
	if got := fake.last(t).query.Get("sample_id"); got != "7" {
		t.Fatalf("sample_id = %q, want 7", got)
	}
}
