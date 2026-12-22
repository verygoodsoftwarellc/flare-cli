package command

import (
	"strings"
	"testing"
)

func TestAgentRunNeedsTheKeyAndAProject(t *testing.T) {
	t.Setenv("FLARE_KEY", "")
	if _, _, err := runCLI(t, "agent", "run", "--project", "shop"); err == nil || !strings.Contains(err.Error(), "FLARE_KEY is not set") {
		t.Fatalf("got %v", err)
	}

	t.Setenv("FLARE_KEY", "k")
	t.Setenv("FLARE_PROJECT", "")
	if _, _, err := runCLI(t, "agent", "run"); err == nil || !strings.Contains(err.Error(), "--project") {
		t.Fatalf("got %v", err)
	}
}

func TestAgentInstallDryRunShowsTheFilesWithoutTheKey(t *testing.T) {
	t.Setenv("FLARE_KEY", "secret")

	out, _, err := runCLI(t, "agent", "install", "--project", "shop", "--environment", "staging", "--disk", "/,/data", "--dry-run")

	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"FLARE_KEY=<your key>", "FLARE_PROJECT=shop", "FLARE_ENVIRONMENT=staging", "FLARE_DISKS=/,/data", "agent run", "EnvironmentFile=/etc/flare/agent.env"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in\n%s", want, out)
		}
	}
	if strings.Contains(out, "secret") {
		t.Fatal("printed the key")
	}
}

func TestAgentInstallNeedsAProject(t *testing.T) {
	t.Setenv("FLARE_PROJECT", "")
	if _, _, err := runCLI(t, "agent", "install", "--dry-run"); err == nil || !strings.Contains(err.Error(), "--project") {
		t.Fatalf("got %v", err)
	}
}

func TestAgentRefusesToSendTheKeyOverPlainHTTP(t *testing.T) {
	t.Setenv("FLARE_KEY", "k")
	t.Setenv("FLARE_URL", "http://ingest.example.com")

	if _, _, err := runCLI(t, "agent", "run", "--project", "shop"); err == nil || !strings.Contains(err.Error(), "HTTPS") {
		t.Fatalf("got %v", err)
	}
}
