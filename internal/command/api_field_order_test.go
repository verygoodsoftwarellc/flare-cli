package command

import (
	"reflect"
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
