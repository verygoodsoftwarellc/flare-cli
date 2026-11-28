package command

import (
	"bytes"
	"net/http"
	"strings"
	"testing"
)

func TestAlertsAreHiddenButWork(t *testing.T) {
	root := newRootCommand("flare-cli")
	for _, name := range []string{"alerts", "integrations"} {
		command, _, err := root.Find([]string{name})
		if err != nil || command.Name() != name {
			t.Fatalf("%s command missing: %v", name, err)
		}
		if !command.Hidden {
			t.Fatalf("%s should stay hidden while alerts are behind a feature flag", name)
		}
	}
	output := &bytes.Buffer{}
	root.SetOut(output)
	root.SetArgs([]string{"--help"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"alerts", "integrations"} {
		if strings.Contains(output.String(), "\n  "+name+" ") {
			t.Fatalf("root help lists %s:\n%s", name, output)
		}
	}
}

func TestWritesSurfaceTheScopeHint(t *testing.T) {
	fake := newFakeFlare(t, map[string]string{
		"PUT /api/v1/environments/7/alert_policy": `{"title":"Forbidden","detail":"This token requires the alerts:write scope.","request_id":"r1"}`,
		"PUT /api/v1/environments/7/alert_overrides": `{"title":"Forbidden","detail":"You need to be an admin or owner to manage environments.",
			"request_id":"r2"}`,
	})
	fake.status = http.StatusForbidden
	_, _, err := runCLI(t, "alerts", "policy", "update", "-e", "7", "--enabled")
	want := "This token requires the alerts:write scope. Replace FLARE_TOKEN with a token that has this scope. (request r1)"
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
	// A permission refusal isn't about the token, so no scope hint.
	_, _, err = runCLI(t, "alerts", "override", "set", "-e", "7", "-n", "web", "--target", "X", "--mute", "1h")
	if err == nil || err.Error() != "You need to be an admin or owner to manage environments. (request r2)" {
		t.Fatalf("err = %v", err)
	}
}
