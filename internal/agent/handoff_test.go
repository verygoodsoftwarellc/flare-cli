package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestHandoffNameMatchesTheGems(t *testing.T) {
	// The gem's Reporter.destination_digest("key", "acme-shop", "production"),
	// pinned in its test_destination_matches_flares_keys_and_the_agents_handoff_name.
	want := "flare-system-metrics-0316c1d5a10734c9.json"
	for _, project := range []string{"acme-shop", "acme/shop", " Acme::Shop "} {
		if got := HandoffName(Destination{Key: "key", Project: project, Environment: "Production"}); got != want {
			t.Fatalf("%q: got %q", project, got)
		}
	}
}

func TestHandoffListsWhatWasSent(t *testing.T) {
	metrics := []Metric{
		{Target: "memory", Operation: "used_pct"}, {Target: "memory", Operation: "total_bytes"},
		{Target: "disk:/", Operation: "used_pct"}, {Target: "disk:/", Operation: "total_bytes"},
		{Target: "disk:/data", Operation: "used_pct"},
	}
	if got := handoffFor("db-1", metrics); !reflect.DeepEqual(got, handoff{Hostname: "db-1", Targets: []string{"memory", "disk:/", "disk:/data"}}) {
		t.Fatalf("got %+v", got)
	}
}

func TestStoppingLeavesAHandoffAnotherAgentWroteSince(t *testing.T) {
	path := filepath.Join(t.TempDir(), "handoff.json")
	ours, err := writeHandoff(path, handoff{Hostname: "manual"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writeHandoff(path, handoff{Hostname: "service"}); err != nil {
		t.Fatal(err)
	}

	removeHandoff(path, ours)
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("removed the service's handoff: %v", err)
	}
	removeHandoff(path, nil)
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("removed a handoff it never wrote: %v", err)
	}
}

func TestRunWritesTheHandoffOnlyAfterADeliveryAndRemovesItWhenItStops(t *testing.T) {
	path := filepath.Join(t.TempDir(), "flare-agent", "handoff.json")
	var mutex sync.Mutex
	var existed []bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mutex.Lock()
		defer mutex.Unlock()
		data, err := os.ReadFile(path)
		existed = append(existed, err == nil)
		var written handoff
		if err == nil && (json.Unmarshal(data, &written) != nil || written.Hostname != "web-1") {
			t.Errorf("handoff %s", data)
		}
		if len(existed) == 1 {
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer server.Close()
	s, _ := sampler(t, "web-1")
	agent := &Agent{Destination: Destination{URL: server.URL, Key: "k", Project: "shop", Environment: "production"},
		Sampler: s, Interval: 20 * time.Millisecond, Log: &bytes.Buffer{}, HTTP: server.Client(), HandoffPath: path}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()

	agent.Run(ctx)

	mutex.Lock()
	defer mutex.Unlock()
	if len(existed) < 3 || existed[0] || existed[1] || !existed[2] {
		t.Fatalf("handoff existed at each send: %v", existed)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("handoff left behind: %v", err)
	}
}

func TestRunSaysOnceWhenItCannotWriteTheHandoff(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(blocker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer server.Close()
	s, _ := sampler(t, "web-1")
	var log bytes.Buffer
	agent := &Agent{Destination: Destination{URL: server.URL, Key: "k", Project: "shop", Environment: "production"},
		Sampler: s, Interval: 10 * time.Millisecond, Log: &log, HTTP: server.Client(), HandoffPath: filepath.Join(blocker, "handoff.json")}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	agent.Run(ctx)
	if strings.Count(log.String(), "will report this host too") != 1 {
		t.Fatalf("log %q", log.String())
	}
}
