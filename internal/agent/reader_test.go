package agent

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const gib = uint64(1) << 30

type fixture struct {
	t    *testing.T
	root string
	now  float64
}

func newFixture(t *testing.T) *fixture {
	return &fixture{t: t, root: t.TempDir()}
}

func (f *fixture) write(path, content string) {
	full := filepath.Join(f.root, path)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) reader() *Reader {
	reader := NewReader(f.root, nil)
	reader.Now = func() float64 { return f.now }
	return reader
}

func (f *fixture) hostCPUs(count int) {
	content := "cpu  100 0 100 800 0 0 0 0 0 0\n"
	for i := 0; i < count; i++ {
		content += "cpu0 10 0 10 80 0 0 0 0 0 0\n"
	}
	f.write("proc/stat", content)
}

func TestHostCPULeavesGuestOutAndCountsIowaitAsIdle(t *testing.T) {
	f := newFixture(t)
	f.write("proc/stat", "cpu  100 10 50 800 40 0 0 5 30 0\ncpu0 1 1 1 1 1 0 0 0 0 0\ncpu1 1 1 1 1 1 0 0 0 0 0\n")

	cpu, ok := f.reader().CPU()

	if !ok || cpu.Total != 1005 || cpu.Busy != 165 || cpu.Cores != 2 {
		t.Fatalf("got %+v %v", cpu, ok)
	}
}

func TestHostMemoryUsesMemAvailable(t *testing.T) {
	f := newFixture(t)
	f.write("proc/meminfo", "MemTotal: 16777216 kB\nMemFree: 1048576 kB\nMemAvailable: 12582912 kB\nSwapTotal: 2097152 kB\nSwapFree: 1048576 kB\n")

	memory, swap := f.reader().MemoryAndSwap()

	if memory.Total != 16*gib || memory.Used != 4*gib {
		t.Fatalf("memory %+v", memory)
	}
	if swap.Total != 2*gib || swap.Used != gib {
		t.Fatalf("swap %+v", swap)
	}
}

func TestCgroupV2MemoryIsTheWorkingSetAgainstTheLimit(t *testing.T) {
	f := newFixture(t)
	f.write("proc/meminfo", "MemTotal: 67108864 kB\nMemAvailable: 62914560 kB\nSwapTotal: 0 kB\n")
	f.write("sys/fs/cgroup/cgroup.controllers", "cpu memory")
	f.write("sys/fs/cgroup/memory.max", "2147483648")
	f.write("sys/fs/cgroup/memory.current", "1610612736")
	f.write("sys/fs/cgroup/memory.stat", "anon 1\ninactive_file 536870912\n")

	memory, swap := f.reader().MemoryAndSwap()

	if memory.Total != 2*gib || memory.Used != gib || swap.Total != 0 {
		t.Fatalf("got %+v swap %+v", memory, swap)
	}
}

func TestCgroupMemoryMaxOrAboveTheHostIsTheHost(t *testing.T) {
	for _, limit := range []string{"max", "9223372036854771712", "137438953472"} {
		f := newFixture(t)
		f.write("proc/meminfo", "MemTotal: 67108864 kB\nMemAvailable: 62914560 kB\n")
		f.write("sys/fs/cgroup/cgroup.controllers", "cpu memory")
		f.write("sys/fs/cgroup/memory.max", limit)
		f.write("sys/fs/cgroup/memory.current", "1073741824")

		memory, _ := f.reader().MemoryAndSwap()

		if memory.Total != 64*gib {
			t.Fatalf("limit %s: got %+v", limit, memory)
		}
	}
}

func TestCgroupV1MemoryLimitLikeHeroku(t *testing.T) {
	f := newFixture(t)
	f.write("proc/meminfo", "MemTotal: 67108864 kB\nMemAvailable: 62914560 kB\n")
	f.write("sys/fs/cgroup/memory/memory.limit_in_bytes", "536870912")
	f.write("sys/fs/cgroup/memory/memory.usage_in_bytes", "419430400")
	f.write("sys/fs/cgroup/memory/memory.stat", "cache 1\ntotal_inactive_file 104857600\n")

	memory, _ := f.reader().MemoryAndSwap()

	if memory.Total != 512<<20 || memory.Used != 300<<20 {
		t.Fatalf("got %+v", memory)
	}
}

func TestCgroupV2CPUQuotaAndTighterCpuset(t *testing.T) {
	f := newFixture(t)
	f.hostCPUs(8)
	f.write("sys/fs/cgroup/cgroup.controllers", "cpu")
	f.write("sys/fs/cgroup/cpu.max", "150000 100000")
	f.write("sys/fs/cgroup/cpu.stat", "usage_usec 3000000\nnr_periods 50\nnr_throttled 5\n")
	f.now = 10_000_000

	cpu, ok := f.reader().CPU()
	if !ok || cpu.Cores != 1.5 || cpu.Busy != 3_000_000 || cpu.Total != 15_000_000 || cpu.Periods != 50 || cpu.Throttled != 5 {
		t.Fatalf("got %+v", cpu)
	}

	f.write("sys/fs/cgroup/cpu.max", "400000 100000")
	f.write("sys/fs/cgroup/cpuset.cpus.effective", "0-1")
	if cpu, _ := f.reader().CPU(); cpu.Cores != 2 {
		t.Fatalf("cpuset should win: %+v", cpu)
	}
}

func TestCgroupV1QuotaOfMinusOneIsTheHost(t *testing.T) {
	f := newFixture(t)
	f.hostCPUs(2)
	f.write("sys/fs/cgroup/cpu,cpuacct/cpu.cfs_quota_us", "-1")
	f.write("sys/fs/cgroup/cpu,cpuacct/cpu.cfs_period_us", "100000")
	f.write("sys/fs/cgroup/cpu,cpuacct/cpuacct.usage", "5000000000")

	if cpu, _ := f.reader().CPU(); cpu.Cores != 2 || cpu.Total != 1000 {
		t.Fatalf("got %+v", cpu)
	}
}

func TestNothingReadableIsNothing(t *testing.T) {
	reader := newFixture(t).reader()

	if _, ok := reader.CPU(); ok {
		t.Fatal("cpu")
	}
	if memory, swap := reader.MemoryAndSwap(); memory.Total != 0 || swap.Total != 0 {
		t.Fatal("memory or swap")
	}
}

func TestDisksUnderRootLabeledByPath(t *testing.T) {
	f := newFixture(t)
	reader := f.reader()
	reader.DiskPaths = []string{"/", "/data"}
	asked := make(chan string, 2)
	reader.statfs = func(path string) (Usage, error) {
		asked <- path
		return Usage{Used: 1, Total: 4}, nil
	}

	disks := reader.Disks()

	if len(disks) != 2 || disks[1].Mount != "/data" || disks[1].Total != 4 {
		t.Fatalf("got %+v", disks)
	}
	if paths := []string{<-asked, <-asked}; !slices.Contains(paths, filepath.Join(f.root, "/data")) {
		t.Fatalf("asked %v", paths)
	}
}

func TestAHungDiskIsSkippedAndTheOthersStillRead(t *testing.T) {
	f := newFixture(t)
	reader := f.reader()
	reader.DiskPaths = []string{"/nfs", "/"}
	block := make(chan struct{})
	defer close(block)
	calls := map[string]int{}
	var lock sync.Mutex
	reader.statfs = func(path string) (Usage, error) {
		lock.Lock()
		calls[path]++
		lock.Unlock()
		if path == filepath.Join(f.root, "/nfs") {
			<-block
		}
		return Usage{Used: 1, Total: 2}, nil
	}

	first := reader.Disks()
	second := reader.Disks()
	lock.Lock()
	defer lock.Unlock()

	if len(first) != 1 || first[0].Mount != "/" || len(second) != 1 || calls[filepath.Join(f.root, "/nfs")] != 1 || calls[filepath.Join(f.root, "/")] != 2 {
		t.Fatalf("first %+v second %+v calls %v", first, second, calls)
	}
}

func TestTwoHungDisksDontHangTheSample(t *testing.T) {
	reader := newFixture(t).reader()
	reader.DiskPaths = []string{"/a", "/b", "/"}
	block := make(chan struct{})
	defer close(block)
	reader.statfs = func(path string) (Usage, error) {
		if strings.HasSuffix(path, "/a") || strings.HasSuffix(path, "/b") {
			<-block
		}
		return Usage{Used: 1, Total: 2}, nil
	}
	done := make(chan []Disk, 1)
	go func() { done <- reader.Disks() }()

	select {
	case disks := <-done:
		if len(disks) != 1 || disks[0].Mount != "/" {
			t.Fatalf("the healthy disk should still report: %+v", disks)
		}
	case <-time.After(diskTimeout + time.Second):
		t.Fatal("hung")
	}
}

func TestCgroupSwapMaxZeroIsNoSwap(t *testing.T) {
	f := newFixture(t)
	f.write("proc/meminfo", "MemTotal: 67108864 kB\nMemAvailable: 62914560 kB\nSwapTotal: 8388608 kB\nSwapFree: 8388608 kB\n")
	f.write("sys/fs/cgroup/cgroup.controllers", "memory")
	f.write("sys/fs/cgroup/memory.max", "1073741824")
	f.write("sys/fs/cgroup/memory.current", "1")
	f.write("sys/fs/cgroup/memory.swap.current", "0")
	f.write("sys/fs/cgroup/memory.swap.max", "0")

	if _, swap := f.reader().MemoryAndSwap(); swap.Total != 0 {
		t.Fatalf("got %+v", swap)
	}
}
