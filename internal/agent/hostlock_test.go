//go:build linux || darwin

package agent

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestHostLockNameMatchesTheGems(t *testing.T) {
	// Digest::SHA256.hexdigest(["key", "shop/production"].join("\0"))[0, 16]
	got := HostLockName(Destination{Key: "key", Project: "shop", Environment: "production"})
	if got != "flare-system-metrics-095f71955363f6db.lock" {
		t.Fatalf("got %q", got)
	}
}

// heldByAgent is what the gem asks: can it share the lock right now?
func heldByAgent(path string) bool {
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	return syscall.Flock(int(file.Fd()), syscall.LOCK_SH|syscall.LOCK_NB) != nil
}

func TestRunHoldsTheHostLockOnceFreeAndDropsItWhenItStops(t *testing.T) {
	path := filepath.Join(t.TempDir(), "flare-agent", "host.lock")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	app, err := os.OpenFile(path, os.O_RDONLY|os.O_CREATE, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(app.Fd()), syscall.LOCK_SH); err != nil {
		t.Fatal(err)
	}

	var heldAt []bool
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		heldAt = append(heldAt, heldByAgent(path))
		app.Close()
	}))
	defer server.Close()
	s, _ := sampler(t, "web-1")
	agent := &Agent{Destination: Destination{URL: server.URL, Key: "k", Project: "shop", Environment: "production"},
		Sampler: s, Interval: 20 * time.Millisecond, Log: &discard{}, HTTP: server.Client(), LockPath: path}
	ctx, cancel := context.WithTimeout(context.Background(), 70*time.Millisecond)
	defer cancel()

	agent.Run(ctx)
	if len(heldAt) < 2 || heldAt[0] || !heldAt[len(heldAt)-1] {
		t.Fatalf("held at each send: %v", heldAt)
	}
	if heldByAgent(path) {
		t.Fatal("still held after Run returned")
	}
}

type discard struct{}

func (*discard) Write(p []byte) (int, error) { return len(p), nil }
