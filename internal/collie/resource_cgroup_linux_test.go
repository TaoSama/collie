package collie

import (
	"os"
	"path/filepath"
	"testing"
)

func writeCgroupFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, content := range files {
		full := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

const cgroupTestHostMemInfo = "MemTotal:       67108864 kB\nMemFree:         2048000 kB\nMemAvailable:   10485760 kB\n" +
	"Buffers:         1048576 kB\nCached:          4194304 kB\nSwapTotal:       4194304 kB\nSwapFree:        4194304 kB\n"

const cgroupV2MountInfo = "100 1 0:30 / /sys/fs/cgroup rw,nosuid,nodev,noexec - cgroup2 cgroup2 rw\n"

const cgroupV1MountInfo = "110 1 0:31 / /sys/fs/cgroup/memory rw - cgroup cgroup rw,memory\n" +
	"111 1 0:32 / /sys/fs/cgroup/cpu,cpuacct rw - cgroup cgroup rw,cpu,cpuacct\n"

func TestParseCgroupSelf(t *testing.T) {
	raw := "12:freezer:/\n" +
		"11:memory:/docker/abc\n" +
		"6:cpu,cpuacct:/docker/abc\n" +
		"0::/kubepods/pod/x\n"
	c := parseCgroupSelf(raw)
	if c.v2Path != "/kubepods/pod/x" || c.memoryPath != "/docker/abc" || c.cpuPath != "/docker/abc" {
		t.Fatalf("parsed self = %+v", c)
	}

	v2Only := parseCgroupSelf("0::/\n")
	if v2Only.v2Path != "/" || v2Only.memoryPath != "" || v2Only.cpuPath != "" {
		t.Fatalf("v2-only self = %+v", v2Only)
	}

	mixedCtrl := parseCgroupSelf("9:memory,pids:/slice/container\n")
	if mixedCtrl.memoryPath != "/slice/container" {
		t.Fatalf("mixed controller line = %+v", mixedCtrl)
	}
}

func TestCgroupParseMountInfoEntries(t *testing.T) {
	raw := "22 1 8:1 / / rw - ext4 /dev/sda1 rw\n" +
		"30 29 0:26 / /sys/fs/cgroup rw,shared:10 - cgroup cgroup rw,memory\n" +
		"40 1 0:40 /lxcfs/proc/loadavg /proc/loadavg rw - fuse.lxcfs lxcfs rw\n"
	mounts := parseMountInfoEntries(raw)
	if len(mounts) != 3 {
		t.Fatalf("got %d mounts: %+v", len(mounts), mounts)
	}
	if mounts[1].MountPoint != "/sys/fs/cgroup" || mounts[1].FSType != "cgroup" || !mountHasOpt(mounts[1], "memory") {
		t.Fatalf("cgroup mount parsed wrong: %+v", mounts[1])
	}
	if !hasLoadavgMount(mounts) {
		t.Fatal("expected /proc/loadavg mount")
	}
}

func TestCgroupV2LimitedContainerView(t *testing.T) {
	root := t.TempDir()
	const quota = 8 * guardGiB
	const current = 6 * guardGiB
	files := map[string]string{
		"meminfo":         cgroupTestHostMemInfo,
		"loadavg":         "50.00 40.00 30.00 1/999 1\n",
		"pressure/memory": "some avg10=99.0 full avg10=99.0\n",
		"cpuinfo":         "processor\t: 0\n\nprocessor\t: 1\n",
		"self/cgroup":     "0::/kubepods/podabc/containerxyz\n",
		"self/mountinfo":  cgroupV2MountInfo,
		"sys/fs/cgroup/kubepods/podabc/containerxyz/memory.max":      "8589934592\n",
		"sys/fs/cgroup/kubepods/podabc/containerxyz/memory.current":  "6442450944\n",
		"sys/fs/cgroup/kubepods/podabc/containerxyz/memory.stat":     "inactive_file 1073741824\nactive_file 1073741824\nfile 5368709120\n",
		"sys/fs/cgroup/kubepods/podabc/containerxyz/memory.pressure": "some avg10=11.50 avg60=1.00 total=100\nfull avg10=7.25 avg60=0.50 total=50\n",
		"sys/fs/cgroup/kubepods/podabc/containerxyz/cpu.max":         "200000 100000\n",
	}
	writeCgroupFiles(t, root, files)

	v := readLinuxContainerView(root, root, 32)
	if !v.memLimited || v.memTotal != quota || v.memAvailable != 4*guardGiB {
		t.Fatalf("v2 mem view = %+v, want total=%d avail=%d", v, quota, 4*guardGiB)
	}
	if !v.psiCgroup || v.psiSome != 11.5 || v.psiFull != 7.25 {
		t.Fatalf("v2 psi view = %+v", v)
	}
	if !v.hideLoad {
		t.Fatal("cpu quota without lxcfs must hide host loadavg")
	}

	sample, ok := readHostResourcesAt("linux", root, 32, nil)
	if !ok {
		t.Fatal("readHostResourcesAt failed")
	}
	if sample.TotalBytes != quota || sample.AvailableBytes != 4*guardGiB {
		t.Fatalf("container sample mem = %d/%d, want %d/%d", sample.AvailableBytes, sample.TotalBytes, 4*guardGiB, quota)
	}
	if sample.SwapTotalBytes != 4*guardGiB || sample.SwapFreeBytes != 4*guardGiB {
		t.Fatalf("swap must keep host source: %+v", sample)
	}
	if sample.PSIFullAvg10 != 7.25 || sample.PSISomeAvg10 != 11.5 {
		t.Fatalf("PSI must come from cgroup: %+v", sample)
	}
	if sample.HasLoad || sample.Load1 != 0 {
		t.Fatalf("loadavg must be suppressed: %+v", sample)
	}
}

func TestCgroupV1LimitedContainerViewAndNoPSI(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"meminfo":         cgroupTestHostMemInfo,
		"loadavg":         "12.0 11.0 10.0 1/999 1\n",
		"pressure/memory": "some avg10=88 full avg10=88\n",
		"self/cgroup":     "11:memory:/docker/abc123\n6:cpu,cpuacct:/docker/abc123\n",
		"self/mountinfo":  cgroupV1MountInfo,
		"sys/fs/cgroup/memory/docker/abc123/memory.limit_in_bytes": "8589934592\n",
		"sys/fs/cgroup/memory/docker/abc123/memory.usage_in_bytes": "6442450944\n",
		"sys/fs/cgroup/memory/docker/abc123/memory.stat": "total_inactive_file 1073741824\n" +
			"total_active_file 1073741824\ncache 5368709120\nshmem 0\nunevictable 0\n",
		"sys/fs/cgroup/cpu,cpuacct/docker/abc123/cpu.cfs_quota_us":  "200000\n",
		"sys/fs/cgroup/cpu,cpuacct/docker/abc123/cpu.cfs_period_us": "100000\n",
	}
	writeCgroupFiles(t, root, files)

	v := readLinuxContainerView(root, root, 32)
	if !v.memLimited || v.memTotal != 8*guardGiB || v.memAvailable != 4*guardGiB {
		t.Fatalf("v1 mem view = %+v", v)
	}
	if !v.psiZero || v.psiCgroup {
		t.Fatalf("v1 must zero PSI, view=%+v", v)
	}
	if !v.hideLoad {
		t.Fatal("v1 cpu quota must hide loadavg")
	}

	sample, ok := readHostResourcesAt("linux", root, 32, nil)
	if !ok {
		t.Fatal("readHostResourcesAt failed")
	}
	if sample.TotalBytes != 8*guardGiB || sample.AvailableBytes != 4*guardGiB {
		t.Fatalf("v1 sample mem = %d/%d", sample.AvailableBytes, sample.TotalBytes)
	}
	if sample.PSIFullAvg10 != 0 || sample.PSISomeAvg10 != 0 {
		t.Fatalf("v1 PSI must be zeroed, got %+v", sample)
	}
	if sample.HasLoad {
		t.Fatalf("load must be suppressed, got %+v", sample)
	}
}

func TestCgroupV1UnlimitedSentinelStaysHostView(t *testing.T) {
	for _, sentinel := range []string{"9223372036854771712", "9223372036854775807"} {
		root := t.TempDir()
		files := map[string]string{
			"meminfo":         cgroupTestHostMemInfo,
			"loadavg":         "3.5 2.5 1.5 1/999 1\n",
			"pressure/memory": "some avg10=1.0 avg60=0 total=0\nfull avg10=2.0 avg60=0 total=0\n",
			"self/cgroup":     "11:memory:/docker/hostslice\n",
			"self/mountinfo":  cgroupV1MountInfo,
			"sys/fs/cgroup/memory/docker/hostslice/memory.limit_in_bytes": sentinel + "\n",
			"sys/fs/cgroup/memory/docker/hostslice/memory.usage_in_bytes": "1073741824\n",
			"sys/fs/cgroup/memory/docker/hostslice/memory.stat":           "cache 100\n",
		}
		writeCgroupFiles(t, root, files)

		v := readLinuxContainerView(root, root, 32)
		if v.memLimited || v.psiZero || v.psiCgroup || v.hideLoad {
			t.Fatalf("sentinel %s must be unlimited/host view: %+v", sentinel, v)
		}
		sample, ok := readHostResourcesAt("linux", root, 32, nil)
		if !ok {
			t.Fatal("readHostResourcesAt failed")
		}
		if sample.TotalBytes != 64*guardGiB || sample.AvailableBytes != 10*guardGiB {
			t.Fatalf("unlimited cgroup must keep host meminfo: %+v", sample)
		}
		if sample.PSIFullAvg10 != 2.0 || !sample.HasLoad || sample.Load1 != 3.5 {
			t.Fatalf("unlimited cgroup must keep host PSI/load: %+v", sample)
		}
	}
}

func TestCgroupV2MaxUnlimitedStaysHostView(t *testing.T) {
	root := t.TempDir()
	writeCgroupFiles(t, root, map[string]string{
		"meminfo":                      cgroupTestHostMemInfo,
		"loadavg":                      "1.2 1.1 1.0 1/999 1\n",
		"self/cgroup":                  "0::/\n",
		"self/mountinfo":               cgroupV2MountInfo,
		"sys/fs/cgroup/memory.max":     "max\n",
		"sys/fs/cgroup/memory.current": "1073741824\n",
		"sys/fs/cgroup/memory.stat":    "file 100\n",
		"sys/fs/cgroup/cpu.max":        "max 100000\n",
	})
	v := readLinuxContainerView(root, root, 32)
	if v.memLimited || v.hideLoad {
		t.Fatalf("max cgroup must not be limited: %+v", v)
	}
}

func TestCgroupReclaimableFallbacks(t *testing.T) {
	v2 := func(stat string) uint64 { return parseCgroupV2Reclaimable(stat) }
	if got := v2("inactive_file 300\nactive_file 200\nfile 999\n"); got != 500 {
		t.Fatalf("v2 inactive+active = %d, want 500", got)
	}
	if got := v2("file 777\n"); got != 777 {
		t.Fatalf("v2 file fallback = %d, want 777", got)
	}
	if got := v2("anon 1\n"); got != 0 {
		t.Fatalf("v2 no file fields = %d, want 0", got)
	}
	if got := v2("active_file 400\n"); got != 400 {
		t.Fatalf("v2 active only = %d, want 400", got)
	}

	v1 := func(stat string) uint64 { return parseCgroupV1Reclaimable(stat) }
	if got := v1("total_inactive_file 300\ntotal_active_file 200\ncache 999\n"); got != 500 {
		t.Fatalf("v1 totals = %d, want 500", got)
	}
	if got := v1("cache 500\nshmem 100\nunevictable 50\n"); got != 350 {
		t.Fatalf("v1 cache-shmem-unevictable = %d, want 350", got)
	}
	if got := v1("cache 100\nshmem 80\nunevictable 30\n"); got != 0 {
		t.Fatalf("v1 clamped reclaimable = %d, want 0", got)
	}
}

func TestCgroupBindMountRootFallback(t *testing.T) {
	root := t.TempDir()
	// self/cgroup points at /kubepods/x, but the runtime bind-mounts the
	// container cgroup straight onto the cgroup2 mount root: the relative
	// directory does not exist, files live at the mount root.
	writeCgroupFiles(t, root, map[string]string{
		"meminfo":                      cgroupTestHostMemInfo,
		"self/cgroup":                  "0::/kubepods/x\n",
		"self/mountinfo":               cgroupV2MountInfo,
		"sys/fs/cgroup/memory.max":     "4294967296\n",
		"sys/fs/cgroup/memory.current": "2147483648\n",
		"sys/fs/cgroup/memory.stat":    "inactive_file 536870912\nactive_file 536870912\n",
	})
	primary := filepath.Join(root, "sys/fs/cgroup/kubepods/x")
	if _, err := os.Stat(primary); !os.IsNotExist(err) {
		t.Fatalf("fixture assumption: primary dir should be absent, err=%v", err)
	}
	dir := resolveCgroupDir(root, "/sys/fs/cgroup", "/kubepods/x")
	if dir != filepath.Join(root, "sys/fs/cgroup") {
		t.Fatalf("resolveCgroupDir = %q, want mount root", dir)
	}
	v := readLinuxContainerView(root, root, 32)
	if !v.memLimited || v.memTotal != 4*guardGiB || v.memAvailable != 3*guardGiB {
		t.Fatalf("bind-mount fallback view = %+v", v)
	}
}

func TestCgroupLoadavgSuppressionLXCFSAndBareHost(t *testing.T) {
	// CPU limited, no loadavg mount -> suppressed.
	limited := t.TempDir()
	writeCgroupFiles(t, limited, map[string]string{
		"meminfo":               cgroupTestHostMemInfo,
		"self/cgroup":           "0::/\n",
		"self/mountinfo":        cgroupV2MountInfo,
		"sys/fs/cgroup/cpu.max": "100000 100000\n",
	})
	if v := readLinuxContainerView(limited, limited, 32); !v.hideLoad {
		t.Fatal("limited without lxcfs should hide load")
	}

	// Same limit plus an lxcfs /proc/loadavg mount -> keep load.
	lxcfs := t.TempDir()
	writeCgroupFiles(t, lxcfs, map[string]string{
		"meminfo":     cgroupTestHostMemInfo,
		"self/cgroup": "0::/\n",
		"self/mountinfo": cgroupV2MountInfo +
			"200 1 0:40 /lxcfs/proc/loadavg /proc/loadavg rw - fuse.lxcfs lxcfs rw\n",
		"sys/fs/cgroup/cpu.max": "100000 100000\n",
	})
	if v := readLinuxContainerView(lxcfs, lxcfs, 32); v.hideLoad {
		t.Fatal("lxcfs loadavg mount must keep load")
	}

	// No cgroup files at all -> bare host, load kept.
	bare := t.TempDir()
	writeCgroupFiles(t, bare, map[string]string{"meminfo": cgroupTestHostMemInfo})
	if v := readLinuxContainerView(bare, bare, 32); v.hideLoad || v.memLimited {
		t.Fatalf("bare host view must be zero: %+v", v)
	}
}

func TestCgroupCPUConstraintFromCPUInfoFallback(t *testing.T) {
	raw := "processor\t: 0\nphysical id\t: 0\ncore id\t\t: 0\n\n" +
		"processor\t: 1\nphysical id\t: 0\ncore id\t\t: 0\n\n" +
		"processor\t: 2\nphysical id\t: 1\ncore id\t\t: 1\n\n"
	if cores := parseCPUInfoPhysicalCores(raw); cores != 2 {
		t.Fatalf("physical cores = %d, want 2", cores)
	}
	if got := parseCPUInfoPhysicalCores("processor\t: 0\nprocessor\t: 1\n"); got != 2 {
		t.Fatalf("processor fallback = %d, want 2", got)
	}

	root := t.TempDir()
	writeCgroupFiles(t, root, map[string]string{
		"meminfo":               cgroupTestHostMemInfo,
		"self/cgroup":           "0::/\n",
		"self/mountinfo":        cgroupV2MountInfo,
		"sys/fs/cgroup/cpu.max": "max 100000\n",
		"cpuinfo":               raw,
	})
	// numCPU=1 while cpuinfo exposes 2 physical cores -> constrained.
	if v := readLinuxContainerView(root, root, 1); !v.hideLoad {
		t.Fatal("cpuinfo physical cores above reported numCPU must constrain load")
	}
}

func TestCgroupMemoryViewPureMath(t *testing.T) {
	// 8G quota, 6G current, 2G reclaimable -> 4G working set, 4G available.
	total, avail := cgroupMemoryView(8*guardGiB, 6*guardGiB, 2*guardGiB, true)
	if total != 8*guardGiB || avail != 4*guardGiB {
		t.Fatalf("view = %d/%d", total, avail)
	}
	// Reclaimable exceeds usage -> working set clamped to zero.
	total, avail = cgroupMemoryView(8*guardGiB, 1*guardGiB, 5*guardGiB, true)
	if total != 8*guardGiB || avail != 8*guardGiB {
		t.Fatalf("clamped view = %d/%d", total, avail)
	}
	// Unlimited quota must not produce a view.
	if total, avail := cgroupMemoryView(8*guardGiB, 1, 0, false); total != 0 || avail != 0 {
		t.Fatalf("unlimited view = %d/%d, want 0/0", total, avail)
	}
}

func TestCgroupCPUOnlyConstrainedStillAttributesPSI(t *testing.T) {
	// Memory is unlimited (max) but CPU is capped: PSI is still container-scoped
	// on v2 and zeroed on v1, and loadavg is suppressed.
	v2 := t.TempDir()
	writeCgroupFiles(t, v2, map[string]string{
		"meminfo":                       cgroupTestHostMemInfo,
		"self/cgroup":                   "0::/\n",
		"self/mountinfo":                cgroupV2MountInfo,
		"sys/fs/cgroup/memory.max":      "max\n",
		"sys/fs/cgroup/memory.pressure": "some avg10=3.0 avg60=0 total=0\nfull avg10=4.0 avg60=0 total=0\n",
		"sys/fs/cgroup/cpu.max":         "100000 100000\n",
	})
	v := readLinuxContainerView(v2, v2, 32)
	if v.memLimited || !v.psiCgroup || v.psiFull != 4.0 || !v.hideLoad {
		t.Fatalf("v2 cpu-only view = %+v", v)
	}

	v1 := t.TempDir()
	writeCgroupFiles(t, v1, map[string]string{
		"meminfo":        cgroupTestHostMemInfo,
		"self/cgroup":    "11:memory:/\n6:cpu,cpuacct:/\n",
		"self/mountinfo": cgroupV1MountInfo,
		"sys/fs/cgroup/memory/memory.limit_in_bytes":  "9223372036854771712\n",
		"sys/fs/cgroup/cpu,cpuacct/cpu.cfs_quota_us":  "100000\n",
		"sys/fs/cgroup/cpu,cpuacct/cpu.cfs_period_us": "100000\n",
	})
	v = readLinuxContainerView(v1, v1, 32)
	if v.memLimited || !v.psiZero || !v.hideLoad {
		t.Fatalf("v1 cpu-only view = %+v", v)
	}
}

func TestSysmonLinuxProbeAppliesCgroupView(t *testing.T) {
	root := t.TempDir()
	writeCgroupFiles(t, root, map[string]string{
		"proc/meminfo":                        "MemTotal:       16000000 kB\nMemAvailable:   12000000 kB\n",
		"proc/loadavg":                        "1.50 1.00 0.50 1/100 42\n",
		"proc/stat":                           "cpu  100 0 100 700 100 0 0 0 0 0\n",
		"proc/self/cgroup":                    "0::/docker\n",
		"proc/self/mountinfo":                 cgroupV2MountInfo,
		"sys/fs/cgroup/docker/memory.max":     "4294967296\n",
		"sys/fs/cgroup/docker/memory.current": "3221225472\n",
		"sys/fs/cgroup/docker/memory.stat":    "inactive_file 536870912\nactive_file 536870912\n",
		"sys/fs/cgroup/docker/cpu.max":        "100000 100000\n",
	})
	p := &linuxProbe{root: root}
	s := sysSample{T: 100}
	p.sample(&s)
	if s.MemTotal != 4*guardGiB {
		t.Fatalf("device curve total = %d, want quota 4GiB", s.MemTotal)
	}
	// current 3G - reclaimable 1G = 2G working set.
	if s.MemUsed != 2*guardGiB {
		t.Fatalf("device curve used = %d, want working set 2GiB", s.MemUsed)
	}
	if s.Load != nil {
		t.Fatalf("load must be suppressed on device curve, got %v", *s.Load)
	}
}
