package agent

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func sampler(t *testing.T, hostname string) (*Sampler, *fixture) {
	f := newFixture(t)
	f.write("proc/meminfo", "MemTotal: 1048576 kB\nMemAvailable: 262144 kB\n")
	return &Sampler{Reader: f.reader(), Hostname: hostname}, f
}

func find(metrics []Metric, target, operation string) (Metric, bool) {
	for _, metric := range metrics {
		if metric.Target == target && metric.Operation == operation {
			return metric, true
		}
	}
	return Metric{}, false
}

func TestSampleCPUNeedsTwoReadingsAndIsCapped(t *testing.T) {
	s, f := sampler(t, "web-1")
	f.write("proc/stat", "cpu  100 0 100 800 0 0 0 0 0 0\ncpu0 1\ncpu1 1\n")
	first := s.Sample(time.Date(2026, 12, 21, 12, 34, 56, 0, time.UTC))
	if _, ok := find(first, "cpu", "used_pct"); ok {
		t.Fatal("first sample has no CPU")
	}
	if memory, _ := find(first, "memory", "used_pct"); memory.SumMS != 7500 || memory.Bucket != "2026-12-21T12:34:00Z" || memory.Namespace != "system" || memory.Service != "web-1" {
		t.Fatalf("memory %+v", memory)
	}

	f.write("proc/stat", "cpu  400 0 100 1500 0 0 0 0 0 0\ncpu0 1\ncpu1 1\n")
	second := s.Sample(time.Now())
	if cpu, _ := find(second, "cpu", "used_pct"); cpu.SumMS != 3000 {
		t.Fatalf("cpu %+v", cpu)
	}
	if cores, _ := find(second, "cpu", "millicores"); cores.SumMS != 2000 {
		t.Fatalf("cores %+v", cores)
	}
}

func TestLongNamesAreCutAndStayApart(t *testing.T) {
	a := cut(strings.Repeat("m", 300)+"a", maxTarget)
	b := cut(strings.Repeat("m", 300)+"b", maxTarget)
	if len(a) != maxTarget || a == b {
		t.Fatalf("got %d %q %q", len(a), a[len(a)-9:], b[len(b)-9:])
	}
	if name := Hostname("  ", t.TempDir()); name == "" {
		t.Fatal("blank hostname")
	}
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "etc"), 0o755)
	os.WriteFile(filepath.Join(root, "etc/hostname"), []byte("db-1\n"), 0o644)
	if name := Hostname("", root); name != "db-1" {
		t.Fatalf("host's name under root: %q", name)
	}
	if name := Hostname("box-7", root); name != "box-7" {
		t.Fatalf("override: %q", name)
	}
}

func TestSendPostsTheGemsPayload(t *testing.T) {
	var got map[string]any
	var headers http.Header
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		headers = r.Header
		reader, _ := gzip.NewReader(r.Body)
		body, _ := io.ReadAll(reader)
		json.Unmarshal(body, &got)
		if r.URL.Path != "/api/metrics" {
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	agent := &Agent{Destination: Destination{URL: server.URL + "/", Key: "secret", Project: "shop", Environment: "production"}, HTTP: server.Client()}

	err := agent.Send(context.Background(), []Metric{{Bucket: "2026-12-21T12:34:00Z", Namespace: "system", Service: "db-1", Target: "memory", Operation: "used_pct", Count: 1, SumMS: 4200}})

	if err != nil {
		t.Fatal(err)
	}
	if headers.Get("Authorization") != "Bearer secret" || headers.Get("Content-Encoding") != "gzip" || !strings.HasPrefix(headers.Get("User-Agent"), "flare-cli/") {
		t.Fatalf("headers %v", headers)
	}
	if got["project"] != "shop" || got["environment"] != "production" {
		t.Fatalf("payload %v", got)
	}
	metric := got["metrics"].([]any)[0].(map[string]any)
	if metric["sum_ms"] != float64(4200) || metric["error_count"] != float64(0) {
		t.Fatalf("metric %v", metric)
	}
}

func TestSendNeverFollowsARedirect(t *testing.T) {
	elsewhere := false
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { elsewhere = true }))
	defer other.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/api/metrics", http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	agent := &Agent{Destination: Destination{URL: server.URL, Key: "k", Project: "shop", Environment: "production"}, HTTP: NewHTTPClient()}

	if err := agent.Send(context.Background(), []Metric{{Target: "memory"}}); err == nil || elsewhere {
		t.Fatalf("err %v, followed %v", err, elsewhere)
	}
}

func TestSendSaysWhenTheKeyIsWrong(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"title":"Unauthorized"}`))
	}))
	defer server.Close()
	agent := &Agent{Destination: Destination{URL: server.URL, Key: "nope", Project: "shop", Environment: "production"}, HTTP: server.Client()}

	err := agent.Send(context.Background(), []Metric{{Target: "memory"}})

	if err == nil || !strings.Contains(err.Error(), "check FLARE_KEY") {
		t.Fatalf("got %v", err)
	}
}

func TestRunKeepsGoingPastAFailedSendAndStopsWithItsContext(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		if calls == 1 {
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer server.Close()
	s, _ := sampler(t, "web-1")
	var log bytes.Buffer
	agent := &Agent{Destination: Destination{URL: server.URL, Key: "k", Project: "shop", Environment: "production"},
		Sampler: s, Interval: 20 * time.Millisecond, Log: &log, HTTP: server.Client()}
	ctx, cancel := context.WithTimeout(context.Background(), 70*time.Millisecond)
	defer cancel()

	agent.Run(ctx)
	if calls < 2 || !strings.Contains(log.String(), "500") || !strings.Contains(log.String(), "Reporting web-1 to shop / production") {
		t.Fatalf("calls %d log %q", calls, log.String())
	}
}

func TestInstallWritesAnOwnerOnlyEnvFileAndStartsTheService(t *testing.T) {
	dir := t.TempDir()
	var ran []string
	installer := &Installer{UnitPath: filepath.Join(dir, "flare-agent.service"), EnvPath: filepath.Join(dir, "flare", "agent.env"),
		Systemctl: func(_ context.Context, args ...string) error { ran = append(ran, strings.Join(args, " ")); return nil }}

	binary := "/usr/local/bin/flare cli"
	err := installer.Install(context.Background(), binary, map[string]string{"FLARE_KEY": "secret", "FLARE_PROJECT": "shop", "FLARE_DISKS": "/,/data", "FLARE_HOSTNAME": ""})
	if err != nil {
		t.Fatal(err)
	}

	env, _ := os.ReadFile(installer.EnvPath)
	info, _ := os.Stat(installer.EnvPath)
	unit, _ := os.ReadFile(installer.UnitPath)
	if string(env) != "FLARE_DISKS=/,/data\nFLARE_KEY=secret\nFLARE_PROJECT=shop\n" || info.Mode().Perm() != 0o600 {
		t.Fatalf("env %q mode %v", env, info.Mode().Perm())
	}
	if strings.Contains(string(unit), "secret") || !strings.Contains(string(unit), "ExecStart=\""+binary+"\" agent run") || !strings.Contains(string(unit), "Type=exec") || !strings.Contains(string(unit), "EnvironmentFile="+installer.EnvPath) {
		t.Fatalf("unit %s", unit)
	}
	if strings.Join(ran, "; ") != "daemon-reload; enable flare-agent; restart flare-agent" {
		t.Fatalf("ran %v", ran)
	}
}

func TestInstallRefusesASettingThatWouldBreakTheEnvFile(t *testing.T) {
	installer := &Installer{UnitPath: filepath.Join(t.TempDir(), "u"), EnvPath: filepath.Join(t.TempDir(), "e"),
		Systemctl: func(context.Context, ...string) error { return nil }}

	binary := "/usr/local/bin/flare-cli"
	for _, bad := range []string{"web\nFLARE_URL=http://evil", `C:\data`, ` "quoted"`} {
		if err := installer.Install(context.Background(), binary, map[string]string{"FLARE_HOSTNAME": bad}); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	if err := installer.Install(context.Background(), binary, map[string]string{"FLARE_DISKS": "/mnt/team's-data"}); err != nil {
		t.Fatalf("a quote inside a value is fine: %v", err)
	}

}

func TestServiceCanReachChecksEveryDirectoryUpTheTree(t *testing.T) {
	if err := ServiceCanReach("/bin/sh"); err != nil {
		t.Fatalf("/bin/sh: %v", err)
	}
	if err := ServiceCanReach("/tmp/flare-cli"); err == nil {
		t.Fatal("/tmp is private to the service")
	}
	private := filepath.Join(t.TempDir(), "home")
	os.MkdirAll(private, 0o700)
	hidden := filepath.Join(private, "flare-cli")
	os.WriteFile(hidden, []byte("#!/bin/sh\n"), 0o755)
	if err := ServiceCanReach(hidden); err == nil || !strings.Contains(err.Error(), "/usr/local/bin") {
		t.Fatalf("binary in a private directory: %v", err)
	}
	installer := &Installer{UnitPath: filepath.Join(t.TempDir(), "u"), EnvPath: filepath.Join(t.TempDir(), "e"), CanReach: ServiceCanReach,
		Systemctl: func(context.Context, ...string) error { t.Fatal("touched the service"); return nil }}
	if err := installer.Install(context.Background(), hidden, nil); err == nil {
		t.Fatal("installed an unreachable binary")
	}
	if _, err := os.Stat(installer.UnitPath); !os.IsNotExist(err) {
		t.Fatal("replaced the unit before refusing")
	}
}

func TestSendKeepsAURLsPathAndQuery(t *testing.T) {
	seen := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { seen <- r.URL.RequestURI() }))
	defer server.Close()
	agent := &Agent{Destination: Destination{URL: server.URL + "/tenant%2Fname//flare/?region=us", Key: "k", Project: "shop", Environment: "production"}, HTTP: server.Client()}

	if err := agent.Send(context.Background(), []Metric{{Target: "memory"}}); err != nil {
		t.Fatal(err)
	}
	var got string
	select {
	case got = <-seen:
	default:
		t.Fatal("no request")
	}
	if got != "/tenant%2Fname//flare/api/metrics?region=us" {
		t.Fatalf("got %q", got)
	}
}

func TestRunSaysWhenThereIsNothingToSend(t *testing.T) {
	var log bytes.Buffer
	agent := &Agent{Destination: Destination{URL: "http://127.0.0.1:1", Key: "k", Project: "shop", Environment: "production"},
		Sampler: &Sampler{Reader: newFixture(t).reader(), Hostname: "db-1"}, Interval: 10 * time.Millisecond, Log: &log, HTTP: NewHTTPClient()}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	agent.Run(ctx)

	if strings.Count(log.String(), "nothing to send") != 1 {
		t.Fatalf("log %q", log.String())
	}
}
