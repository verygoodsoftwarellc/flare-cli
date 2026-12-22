// Package agent reports what a host or container is using (CPU, memory,
// swap, disks) to Flare once a minute, the way the flare gem does from inside
// a Ruby app, for boxes without one: a database server, a whole Kamal host.
package agent

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Cumulative CPU time. One reading means nothing alone; Sampler compares two.
// Periods and Throttled are a cgroup quota's, zero without one.
type CPU struct {
	Busy, Total        float64
	Cores              float64
	Periods, Throttled int64
}

// Used out of Total bytes; a zero Total is nothing read.
type Usage struct {
	Used, Total uint64
}

type Disk struct {
	Mount string
	Usage
}

// cgroup v1 says "no limit" with the largest page-aligned int64.
const unlimited = uint64(1) << 62

// Reader reads procfs and cgroup files under Root ("/" for real; tests point
// it at a fixture tree). Under a CPU or memory limit (a container) numbers are
// against that limit, since that's where it gets throttled or OOM-killed;
// otherwise they're the whole host's. Anything it can't read is left out.
type Reader struct {
	Root      string
	DiskPaths []string
	Now       func() float64 // monotonic microseconds; tests set their own
	statfs    func(path string) (Usage, error)
	v2        bool
	hostCores float64
	hung      map[string]bool
}

func NewReader(root string, diskPaths []string) *Reader {
	start := time.Now()
	reader := &Reader{Root: root, DiskPaths: diskPaths, statfs: statfs, hung: map[string]bool{},
		Now: func() float64 { return float64(time.Since(start).Microseconds()) }}
	reader.v2 = reader.exists("sys/fs/cgroup/cgroup.controllers")
	return reader
}

// CPU is the cgroup's usage under a quota or a cpuset smaller than the host,
// otherwise the host's from /proc/stat.
func (reader *Reader) CPU() (CPU, bool) {
	if cpu, ok := reader.cgroupCPU(); ok {
		return cpu, true
	}
	return reader.hostCPU()
}

// MemoryAndSwap reads /proc/meminfo once. Swap's Total is zero without any,
// which is most containers.
func (reader *Reader) MemoryAndSwap() (memory, swap Usage) {
	meminfo := reader.meminfo()
	if memory, ok := reader.cgroupMemory(meminfo["MemTotal"]); ok {
		swap, _ := reader.cgroupSwap(meminfo["SwapTotal"])
		return memory, swap
	}
	if total := meminfo["MemTotal"]; total > 0 {
		available, ok := meminfo["MemAvailable"]
		if !ok {
			// Before Linux 3.14: cache the kernel can drop counts as free.
			available = meminfo["MemFree"] + meminfo["Buffers"] + meminfo["Cached"]
		}
		memory = Usage{Used: sub(total, available), Total: total}
	}
	swap = Usage{Used: sub(meminfo["SwapTotal"], meminfo["SwapFree"]), Total: meminfo["SwapTotal"]}
	return memory, swap
}

func (reader *Reader) cgroupCPU() (CPU, bool) {
	var usage float64
	var cores float64
	var stat map[string]int64
	if reader.v2 {
		stat = reader.stat("sys/fs/cgroup/cpu.stat", " ")
		value, ok := stat["usage_usec"]
		if !ok {
			return CPU{}, false
		}
		usage = float64(value)
		cores = reader.v2CPULimit()
	} else {
		stat = reader.stat(reader.v1File("cpu", "cpu.stat"), " ")
		value, ok := reader.readInt(reader.v1File("cpuacct", "cpuacct.usage"))
		if !ok {
			return CPU{}, false
		}
		usage = float64(value) / 1000
		cores = reader.v1CPULimit()
	}
	if cores <= 0 || cores >= reader.cores() {
		return CPU{}, false
	}
	return CPU{Busy: usage, Total: reader.Now() * cores, Cores: cores,
		Periods: stat["nr_periods"], Throttled: stat["nr_throttled"]}, true
}

// The tighter of the quota and the cpuset: a 4-core quota on a 2-core cpuset
// only ever gets 2.
func (reader *Reader) v2CPULimit() float64 {
	quota := 0.0
	if fields := strings.Fields(reader.read("sys/fs/cgroup/cpu.max")); len(fields) == 2 && fields[0] != "max" {
		q, _ := strconv.ParseFloat(fields[0], 64)
		p, _ := strconv.ParseFloat(fields[1], 64)
		if q > 0 && p > 0 {
			quota = q / p
		}
	}
	return tighter(quota, cpusetCores(reader.read("sys/fs/cgroup/cpuset.cpus.effective")))
}

// cfs_quota_us is -1 without a quota.
func (reader *Reader) v1CPULimit() float64 {
	quota := 0.0
	q, qok := reader.readInt(reader.v1File("cpu", "cpu.cfs_quota_us"))
	p, pok := reader.readInt(reader.v1File("cpu", "cpu.cfs_period_us"))
	if qok && pok && q > 0 && p > 0 {
		quota = float64(q) / float64(p)
	}
	cpuset := reader.read(reader.v1File("cpuset", "cpuset.effective_cpus"))
	if cpuset == "" {
		cpuset = reader.read(reader.v1File("cpuset", "cpuset.cpus"))
	}
	return tighter(quota, cpusetCores(cpuset))
}

// The smaller of two limits, either of which may be 0 for none.
func tighter(a, b float64) float64 {
	if a <= 0 || b <= 0 {
		return max(a, b)
	}
	return min(a, b)
}

// "0-3,8" is 5 cores.
func cpusetCores(list string) float64 {
	if list == "" {
		return 0
	}
	cores := 0
	for _, part := range strings.Split(list, ",") {
		first, last, isRange := strings.Cut(part, "-")
		if !isRange {
			cores++
			continue
		}
		a, _ := strconv.Atoi(first)
		b, _ := strconv.Atoi(last)
		cores += b - a + 1
	}
	return float64(cores)
}

// Jiffies from /proc/stat's first line. guest and guest_nice are already in
// user and nice, so they're left out. iowait is idle (the CPU was free to run
// something else); steal is busy (the hypervisor gave it to someone else).
func (reader *Reader) hostCPU() (CPU, bool) {
	line, _, _ := strings.Cut(reader.read("proc/stat"), "\n")
	if !strings.HasPrefix(line, "cpu ") {
		return CPU{}, false
	}
	fields := strings.Fields(line)[1:]
	if len(fields) > 8 {
		fields = fields[:8]
	}
	var values [8]float64
	total := 0.0
	for i, field := range fields {
		values[i], _ = strconv.ParseFloat(field, 64)
		total += values[i]
	}
	return CPU{Busy: total - values[3] - values[4], Total: total, Cores: reader.cores()}, true
}

func (reader *Reader) cores() float64 {
	if reader.hostCores == 0 {
		count := 0
		for _, line := range strings.Split(reader.read("proc/stat"), "\n") {
			if strings.HasPrefix(line, "cpu") && len(line) > 3 && line[3] >= '0' && line[3] <= '9' {
				count++
			}
		}
		if count == 0 {
			count = runtime.NumCPU()
		}
		reader.hostCores = float64(count)
	}
	return reader.hostCores
}

// Usage minus inactive file cache: the working set Kubernetes and docker
// stats show. Cache the kernel can drop isn't what gets a container
// OOM-killed. A limit at or above the host's memory isn't a limit.
func (reader *Reader) cgroupMemory(hostTotal uint64) (Usage, bool) {
	limitFile, currentFile, statFile, inactiveKey := "sys/fs/cgroup/memory.max", "sys/fs/cgroup/memory.current", "sys/fs/cgroup/memory.stat", "inactive_file"
	if !reader.v2 {
		limitFile, currentFile, statFile, inactiveKey = reader.v1File("memory", "memory.limit_in_bytes"), reader.v1File("memory", "memory.usage_in_bytes"), reader.v1File("memory", "memory.stat"), "total_inactive_file"
	}
	limit, ok := reader.readInt(limitFile)
	if !ok || limit <= 0 || uint64(limit) >= unlimited || (hostTotal > 0 && uint64(limit) >= hostTotal) {
		return Usage{}, false
	}
	current, ok := reader.readInt(currentFile)
	if !ok {
		return Usage{}, false
	}
	inactive := reader.stat(statFile, " ")[inactiveKey]
	return Usage{Used: sub(uint64(current), uint64(inactive)), Total: uint64(limit)}, true
}

func (reader *Reader) cgroupSwap(hostTotal uint64) (Usage, bool) {
	var used, limit int64
	var hasUsed, hasLimit bool
	if reader.v2 {
		used, hasUsed = reader.readInt("sys/fs/cgroup/memory.swap.current")
		limit, hasLimit = reader.readInt("sys/fs/cgroup/memory.swap.max")
	} else {
		memsw, okSw := reader.readInt(reader.v1File("memory", "memory.memsw.usage_in_bytes"))
		usage, okUsage := reader.readInt(reader.v1File("memory", "memory.usage_in_bytes"))
		used, hasUsed = memsw-usage, okSw && okUsage
		swLimit, okSwLimit := reader.readInt(reader.v1File("memory", "memory.memsw.limit_in_bytes"))
		memLimit, okMemLimit := reader.readInt(reader.v1File("memory", "memory.limit_in_bytes"))
		if okSwLimit && okMemLimit && uint64(swLimit) < unlimited {
			limit, hasLimit = swLimit-memLimit, true
		}
	}
	total := hostTotal
	if hasLimit && (limit > 0 || reader.v2 && limit == 0) && (total == 0 || uint64(limit) < total) {
		// v2's swap.max 0 turns swap off; v1's memsw limit equal to the
		// memory limit still lets global reclaim swap, so it isn't zero.
		total = uint64(limit)
	}
	if !hasUsed || total == 0 {
		return Usage{}, false
	}
	if used < 0 {
		used = 0
	}
	return Usage{Used: uint64(used), Total: total}, true
}

// /proc/meminfo in bytes ("MemTotal:  16384 kB").
func (reader *Reader) meminfo() map[string]uint64 {
	values := map[string]uint64{}
	for name, kb := range reader.stat("proc/meminfo", ":") {
		values[name] = uint64(kb) * 1024
	}
	return values
}

// The top of the cgroup mount: inside a container that's the container's own
// group, and on a plain host the whole machine.
func (reader *Reader) v1File(controller, name string) string {
	mounts := []string{controller}
	if controller == "cpu" || controller == "cpuacct" {
		mounts = append(mounts, "cpu,cpuacct", "cpuacct,cpu")
	}
	for _, mount := range mounts {
		path := "sys/fs/cgroup/" + mount + "/" + name
		if reader.exists(path) {
			return path
		}
	}
	return ""
}

// "name value" lines (cpu.stat, memory.stat, meminfo) as numbers.
func (reader *Reader) stat(path, separator string) map[string]int64 {
	values := map[string]int64{}
	for _, line := range strings.Split(reader.read(path), "\n") {
		name, value, ok := strings.Cut(line, separator)
		if !ok {
			continue
		}
		fields := strings.Fields(value)
		if len(fields) == 0 {
			continue
		}
		if number, err := strconv.ParseInt(fields[0], 10, 64); err == nil {
			values[strings.TrimSpace(name)] = number
		}
	}
	return values
}

func (reader *Reader) read(path string) string {
	if path == "" {
		return ""
	}
	data, err := os.ReadFile(filepath.Join(reader.Root, path))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func (reader *Reader) readInt(path string) (int64, bool) {
	value, err := strconv.ParseInt(reader.read(path), 10, 64)
	return value, err == nil
}

func (reader *Reader) exists(path string) bool {
	_, err := os.Stat(filepath.Join(reader.Root, path))
	return err == nil
}

func sub(a, b uint64) uint64 {
	if b > a {
		return 0
	}
	return a - b
}
