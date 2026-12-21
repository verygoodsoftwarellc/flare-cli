package agent

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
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
	if s, _ := sampler(t, ""); s.Sample(time.Now())[0].Service != "unknown" {
		t.Fatal("blank hostname")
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
	if headers.Get("Authorization") != "Bearer secret" || headers.Get("Content-Encoding") != "gzip" || headers.Get("X-Schema-Version") != "V1" || !strings.HasPrefix(headers.Get("User-Agent"), "flare-cli/") {
		t.Fatalf("headers %v", headers)
	}
	if got["project"] != "shop" || got["environment"] != "production" || got["schema_version"] != "V1" || got["request_id"] != headers.Get("X-Request-Id") {
		t.Fatalf("payload %v", got)
	}
	metric := got["metrics"].([]any)[0].(map[string]any)
	if metric["sum_ms"] != float64(4200) || metric["error_count"] != float64(0) {
		t.Fatalf("metric %v", metric)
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

	if err := agent.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if calls < 2 || !strings.Contains(log.String(), "500") || !strings.Contains(log.String(), "Reporting web-1 to shop / production") {
		t.Fatalf("calls %d log %q", calls, log.String())
	}
}

func TestInstallFilesKeepTheKeyOutOfTheUnit(t *testing.T) {
	unit := Unit("/usr/local/bin/flare-cli")
	env := EnvFile(map[string]string{"FLARE_KEY": "secret", "FLARE_PROJECT": "shop", "FLARE_HOSTNAME": ""})

	if strings.Contains(unit, "secret") || !strings.Contains(unit, "ExecStart=/usr/local/bin/flare-cli agent run") || !strings.Contains(unit, "EnvironmentFile="+EnvPath) || !strings.Contains(unit, "DynamicUser=yes") {
		t.Fatalf("unit %s", unit)
	}
	if env != "FLARE_KEY=secret\nFLARE_PROJECT=shop\n" {
		t.Fatalf("env %q", env)
	}
}
