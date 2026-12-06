package command

import (
	"reflect"
	"strings"
	"testing"
)

func TestAPIKeepsMixedFieldArgumentsInOrder(t *testing.T) {
	fake := newFakeFlare(t, nil)
	fields := []string{"-F", "tags[]=2", "-f", "tags[]=plain", "-F", "tags[]=true"}
	if _, _, err := runCLI(t, append([]string{"api", "example"}, fields...)...); err != nil {
		t.Fatal(err)
	}
	if got := fake.last(t).body["tags"]; !reflect.DeepEqual(got, []any{2.0, "plain", true}) {
		t.Errorf("array = %#v, want [2,\"plain\",true]", got)
	}
	if _, _, err := runCLI(t, append([]string{"api", "-X", "GET", "example"}, fields...)...); err != nil {
		t.Fatal(err)
	}
	if got := fake.last(t).query["tags[]"]; !reflect.DeepEqual(got, []string{"2", "plain", "true"}) {
		t.Errorf("query values = %q, want [2 plain true]", got)
	}
}

func TestAPIMixedFieldsKeepLastScalarAndReadStdinOnce(t *testing.T) {
	fake := newFakeFlare(t, nil)
	fields := []string{"api", "example", "-F", "key=2", "-f", "key=final", "-F", "tags[]=@-", "-f", "tags[]=after"}
	if _, _, err := runCLIWithInput(t, "from stdin", fields...); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"key": "final", "tags": []any{"from stdin", "after"}}
	if got := fake.last(t).body; !reflect.DeepEqual(got, want) {
		t.Fatalf("body = %#v, want %#v", got, want)
	}
	if _, _, err := runCLI(t, "api", "example", "-f", "key=first", "-F", "key=2"); err != nil {
		t.Fatal(err)
	}
	if got := fake.last(t).body["key"]; got != 2.0 {
		t.Errorf("body key = %#v, want 2", got)
	}
	assertRejected(t, append(append([]string(nil), fields...), "--input", "-"), "stdin can be read only once")
	assertRejected(t, []string{"api", "example", "-F", "key=2", "-f", "bad"}, "-f takes key=value")
	fake.mutex.Lock()
	requests := len(fake.requests)
	fake.mutex.Unlock()
	if requests != 2 {
		t.Fatalf("sent %d requests, want only the two valid ones", requests)
	}
}

func TestAPIMixedFieldsKeepRepeatedQueryValues(t *testing.T) {
	for _, test := range []struct {
		name  string
		stdin string
		flags []string
	}{
		{"GET", "", []string{"-X", "GET"}},
		{"DELETE", "", []string{"-X", "DELETE"}},
		{"POST with input", `{"example":true}`, []string{"--input", "-"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			fake := newFakeFlare(t, nil)
			args := append([]string{"api", "example", "-F", "key=2", "-f", "key=final"}, test.flags...)
			if _, _, err := runCLIWithInput(t, test.stdin, args...); err != nil {
				t.Fatal(err)
			}
			if got := fake.last(t).query["key"]; !reflect.DeepEqual(got, []string{"2", "final"}) {
				t.Errorf("query key = %q, want [2 final]", got)
			}
		})
	}
}

func TestAPIFieldHelpDoesNotShowAnEmptyArrayDefault(t *testing.T) {
	root := newRootCommand("flare-cli")
	var output strings.Builder
	root.SetOut(&output)
	root.SetArgs([]string{"api", "--help"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	help := output.String()
	if !strings.Contains(help, "--raw-field") || !strings.Contains(help, "--field") || strings.Contains(help, "(default [])") {
		t.Fatalf("unexpected field help:\n%s", help)
	}
}
