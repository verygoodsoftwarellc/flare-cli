package agent

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Rows sent per sample: namespace "system", service the host, target the
// resource (cpu, memory, swap, disk:/data), operation the measure, the same
// as the flare gem's. Each is count 1 with the value in sum_ms, so the
// server's sum / count is the minute's average however many samples arrive.
//
//	used_pct       percent used, in hundredths (8_550 is 85.5%)
//	total_bytes    the limit or size it's out of (memory, swap, disk)
//	millicores     CPU it may use (1_500 is 1.5 cores)
//	throttled_pct  share of quota periods the container was held back in
type Metric struct {
	Bucket     string `json:"bucket"`
	Namespace  string `json:"namespace"`
	Service    string `json:"service"`
	Target     string `json:"target"`
	Operation  string `json:"operation"`
	Count      int64  `json:"count"`
	SumMS      int64  `json:"sum_ms"`
	ErrorCount int64  `json:"error_count"`
}

// Ingest rejects a whole batch over a service past 100 characters or a
// target past 255.
const (
	maxHostname = 100
	maxTarget   = 255
)

// Hostname is what the host is called in Flare: override when given, else
// the host's own name. In a container with the host mounted at root, that's
// the host's /etc/hostname, since the container's hostname is its id.
func Hostname(override, root string) string {
	name := strings.TrimSpace(override)
	if name == "" && root != "/" {
		if data, err := os.ReadFile(filepath.Join(root, "etc/hostname")); err == nil {
			name = strings.TrimSpace(string(data))
		}
	}
	if name == "" {
		name, _ = os.Hostname()
	}
	if name == "" {
		return "unknown"
	}
	return cut(name, maxHostname)
}

type Sampler struct {
	Reader   *Reader
	Hostname string
	previous *CPU
}

// Sample reads everything once. CPU needs a reading before it, so the first
// sample has none.
func (sampler *Sampler) Sample(at time.Time) []Metric {
	bucket := at.UTC().Truncate(time.Minute).Format("2006-01-02T15:04:05Z")
	metrics := []Metric{}
	gauge := func(target, operation string, value int64) {
		metrics = append(metrics, Metric{Bucket: bucket, Namespace: "system", Service: sampler.Hostname,
			Target: cut(target, maxTarget), Operation: operation, Count: 1, SumMS: value})
	}
	usage := func(target string, usage Usage) {
		if usage.Total == 0 {
			return
		}
		gauge(target, "used_pct", int64(min(usage.Used, usage.Total)*10_000/usage.Total))
		gauge(target, "total_bytes", int64(usage.Total))
	}

	if cpu, ok := sampler.Reader.CPU(); ok {
		previous := sampler.previous
		sampler.previous = &cpu
		if previous != nil && previous.Cores == cpu.Cores && cpu.Total > previous.Total && cpu.Busy >= previous.Busy {
			// A cgroup can burst past its quota for a moment.
			gauge("cpu", "used_pct", min(int64((cpu.Busy-previous.Busy)*10_000/(cpu.Total-previous.Total)), 10_000))
			gauge("cpu", "millicores", int64(cpu.Cores*1000+0.5))
			if periods, throttled := cpu.Periods-previous.Periods, cpu.Throttled-previous.Throttled; periods > 0 && throttled >= 0 {
				gauge("cpu", "throttled_pct", min(throttled*10_000/periods, 10_000))
			}
		}
	}
	memory, swap := sampler.Reader.MemoryAndSwap()
	usage("memory", memory)
	usage("swap", swap)
	for _, disk := range sampler.Reader.Disks() {
		usage("disk:"+disk.Mount, disk.Usage)
	}
	return metrics
}

// Cut to max characters, ending in a digest of the whole so two long names
// that differ late stay two, as the gem does.
func cut(value string, max int) string {
	runes := []rune(strings.TrimSpace(value))
	if len(runes) <= max {
		return string(runes)
	}
	return string(runes[:max-9]) + "~" + digest(string(runes))
}
