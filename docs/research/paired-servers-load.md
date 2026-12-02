# How an Admiral server reads its own CPU, RAM, disk and load

> Research for [Map: ships run on any paired Admiral server](https://github.com/jbuffin/admiral/issues/1077), ticket [#1087](https://github.com/jbuffin/admiral/issues/1087), 2026-12-02.

The launch orders server picker wants each server's current CPU %, RAM %, disk % and the `uptime` load averages. This note says where each figure comes from on macOS, what it costs, and how to serve it. Probes were run on an Apple-silicon Mac (macOS 27, Go 1.26); figures below are examples, not targets.

## Admiral's build constraint

- The release binary is built with `CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build …` (`Makefile`, `release` target, line 100). The Release workflow calls `make release` (`.github/workflows/release.yml`, line 100). So nothing here may need cgo.
- `golang.org/x/sys v0.47.0` is already a direct dependency (`go.mod`). gopsutil is not.
- Idle `admiral` is about 16 MB RSS and polls only what it must (`docs/agents/codebase/idle-memory-and-setup.md`). A new figure should cost nothing while nobody is looking.

## Load averages

- macOS offers **1, 5 and 15 minute** averages only. `getloadavg(3)`: "The system imposes a maximum of 3 samples, representing averages over the last 1, 5, and 15 minutes". `uptime(1)` prints the same three. There is no 30-minute average; the engineer's "1, 15, 30" should read 1, 5, 15.
- Read it with `unix.SysctlRaw("vm.loadavg")` (`golang.org/x/sys/unix/syscall_bsd.go`, `SysctlRaw`). The 24 bytes on arm64 are `struct loadavg { fixpt_t ldavg[3]; long fscale; }`: three `uint32` at offsets 0, 4, 8, then an `int64` scale at offset 16. Divide each by the scale (2048 on the probe Mac). gopsutil does exactly this (`load/load_darwin.go`, borrowed from Prometheus node_exporter). Probe: `38.67 34.42 28.33`, matching `sysctl vm.loadavg`. Cost: one syscall, microseconds, no cgo (the whole probe below ran in 138 µs).
- The value counts runnable threads, not a percentage, so it means nothing without the core count. Read `hw.ncpu` (`unix.SysctlUint32`); 16 on the probe Mac. Show the raw three numbers (what `uptime` shows and what the engineer asked for) with the core count beside them, for example `load 38.7 / 34.4 / 28.3 · 16 cores`, and colour against `load1 / ncpu`. On Apple silicon `hw.ncpu` counts performance and efficiency cores alike, so "load equals cores" is a rough line, not a hard one.

## CPU %

- macOS has no sysctl for CPU ticks: `sysctl kern.cp_time` answers `unknown oid` on the probe Mac (it is a FreeBSD name). The figure comes from the Mach call `host_statistics(mach_host_self(), HOST_CPU_LOAD_INFO, …)`, which returns cumulative user, system, idle and nice ticks since boot (`mach/host_info.h`, `mach/machine.h` `CPU_STATE_*`). Per-core ticks come from `host_processor_info(…, PROCESSOR_CPU_LOAD_INFO, …)`.
- `golang.org/x/sys/unix` does not wrap either Mach call (no `host_statistics` or `host_processor_info` anywhere in its darwin files at v0.47.0).
- gopsutil v4 (v4.26.11) reaches them **without cgo** by loading `/usr/lib/libSystem.B.dylib` with `github.com/ebitengine/purego` (`internal/common/common_darwin.go`: `purego.Dlopen`, `SystemLib.HostStatistics`; `cpu/cpu_darwin.go`: `allCPUTimes` reads `HOST_CPU_LOAD_INFO`). The cost is the dependency: gopsutil's `go.mod` pulls purego, `tklauser/go-sysconf`, `tklauser/numcpus`, and `yusufpapurcu/wmi` and `go-ole` for Windows. Admiral could instead call `host_statistics` through purego directly (one `Dlopen`, one `RegisterLibFunc`), which is about 30 lines and one dependency.
- The ticks are cumulative, so a percentage needs two samples: `busy = Δ(user+system+nice) / Δ(user+system+nice+idle)`. gopsutil's `cpu.Percent(interval, false)` sleeps `interval` between two reads, or with `interval == 0` diffs against the previous call. A 1-second window is jumpy; Activity Monitor's default refresh is 5 seconds (View › Update Frequency: Very often 1 s, Often 2 s, Normally 5 s). A delta over **about 5 seconds** gives a steady number. The Mach call itself costs microseconds; the cost is keeping the previous sample.
- Without a new dependency, the only cgo-free CPU signals are the load average and shelling out (`top -l 2 -n 0 -s 1` prints a "CPU usage" line but takes over a second and forks a process each time). Neither is a real CPU %.

## RAM %

- The figure the engineer expects is Activity Monitor's **Memory Used**, which Apple defines as App Memory + Wired Memory + Compressed (Activity Monitor User Guide, "View memory usage in Activity Monitor on Mac", support.apple.com/guide/activity-monitor/actmntr1004). "Free" is the wrong figure: macOS keeps free pages low on purpose and fills the rest with file cache (`vm_stat(1)`: free, active, inactive, speculative, wired, file-backed and anonymous pages).
- Every part is a plain sysctl, readable with `x/sys/unix` and no cgo (names from xnu's `bsd/vm/vm_unix.c`, confirmed with `sysctl -a` on the probe Mac):
  - App Memory ≈ `vm.page_pageable_internal_count` − `vm.page_purgeable_count` (anonymous pages that can't simply be dropped). This mapping is not documented by Apple; it matches `vm_stat`'s "Anonymous pages" less "Pages purgeable" and is how most third-party monitors reproduce the number. Treat it as close, not exact.
  - Wired: `vm.page_wired_count`.
  - Compressed: `vm.compressor_bytes_used` (bytes, not pages).
  - Total: `hw.memsize`; page size `hw.pagesize` (16384 on Apple silicon).
  - Sizes differ: `vm.page_purgeable_count` is 8 bytes and the other page counts are 4, so `unix.SysctlUint32` fails with ENOMEM on it. Read with `SysctlRaw` and decode by length.
  - Probe: (App + Wired) × page size + Compressed = **67.4 %** of `hw.memsize`.
- gopsutil's `mem.VirtualMemory().UsedPercent` is different: `(total − free − inactive) / total` from `host_statistics(HOST_VM_INFO)` (`mem/mem_darwin.go`). It counts file cache in active pages and ignores the compressor, so it neither matches Activity Monitor nor needs gopsutil to compute.
- **Memory pressure** is the better health signal. `kern.memorystatus_level` is xnu's percentage of memory available; `memory_pressure(1)` prints the same value as "System-wide memory free percentage" (both read 61 at the same moment on the probe Mac). `vm.memory_pressure` is 0 when there is none. Pressure (100 − level) tells you whether a new ship will push the machine into swap; Memory Used alone can be 90 % on a healthy Mac. Swap in use is `vm.swapusage` (a 32-byte struct; gopsutil `SwapMemory` decodes it).

## Disk %

- Use `unix.Statfs(path, &st)` on **`$ADMIRAL_HOME` and each fleet's clone root**, not on `/`. On the probe Mac, `$HOME` resolves to `/System/Volumes/Data`, `f_fstypename = apfs`. Used % = `1 − f_bavail / f_blocks` (`statfs(2)`: `f_blocks` total, `f_bfree` free, `f_bavail` free to a non-superuser).
- On APFS the volumes of one container share its free space, and `statfs` reports the **container**: `f_blocks` is the container size and `f_bavail` its unallocated space. The probe gave 87.4 %, the same as `diskutil apfs list`'s "Capacity In Use By Volumes … (87.4% used)" for that container, while `df -h` shows the Data volume's own "Used" smaller than Size − Avail because the System, Preboot, VM and other volumes take the rest. So the statfs figure is the meaningful one: it is how close the disk is to full for anything Admiral writes.
- Two volumes hold different paths only if a fleet clones onto another disk. Group paths by `f_fsid` and show one figure per distinct volume (for most servers, one).
- **Purgeable space and snapshots.** `statfs` does not count purgeable space (caches, iCloud-evictable files, local Time Machine snapshots) as available. Finder and System Settings do: they show `volumeAvailableCapacityForImportantUsage`, which "includes space that the system can make available by purging" (Apple, Foundation `URLResourceValues`, and the article "Checking Volume Storage Capacity"). That API is Foundation, so it needs cgo or purego to Objective-C. The upshot: Admiral's figure can read a few points fuller than Finder. It is the conservative number (space free right now) and fine for a picker; label it "disk" and don't promise it matches Finder.

## A Windows host later

None of this needs cgo on Windows either; Go calls DLLs through `syscall`/`x/sys/windows` directly.

- Disk: `windows.GetDiskFreeSpaceEx` is in `x/sys/windows` (`zsyscall_windows.go`).
- CPU: `GetSystemTimes` (kernel32) gives idle, kernel and user times to diff the same way. It is not wrapped in `x/sys/windows`; load it with `windows.NewLazySystemDLL("kernel32.dll").NewProc("GetSystemTimes")`.
- RAM: `GlobalMemoryStatusEx` (kernel32) returns `dwMemoryLoad`, Windows' own used percentage (what Task Manager shows). Also not wrapped; same `NewProc` route.
- Load average: **Windows has none.** gopsutil fakes one (`load/load_windows.go`) by sampling the PDH counter `\System\Processor Queue Length` every 5 s in a goroutine and folding it into exponential 1/5/15-minute averages, and documents that it reads 0 for the first intervals. For the picker, hide load on Windows rather than show a synthetic one.

So a small `internal/hostload` package with a `_darwin.go` and a `_windows.go` file covers both without gopsutil. See also [Map: Admiral runs natively on Windows](https://github.com/jbuffin/admiral/issues/872).

## Sampling and serving

- Load, RAM and disk are instantaneous reads costing microseconds; read them **on request**, no ticker. Only CPU % needs history.
- For CPU, keep the last `HOST_CPU_LOAD_INFO` sample and its time in memory. On a request, take a new sample and diff against the stored one if it is at least ~2 s old; replace the stored one only when it is ≥ 5 s old, so frequent polls still diff over a steady window. On the first request after start (or after a long gap, where the delta would be an hours-long average), take two samples ~500 ms apart, or show load instead of CPU until the next poll. No background goroutine, so idle cost stays zero.
- Serve it as **its own small route**, for example `GET /api/server/load` (and `/api/v1/…` per `docs/api.md`'s alias convention), returning `{cpu_percent, mem_used_percent, mem_pressure_percent, disk: [{path, used_percent}], load: [l1, l5, l15], cores}`. The picker fetches it from each paired server when launch orders opens and every ~5 s while it stays open. Folding it into `GET /api/ships` would make every dashboard poll pay for it; pushing it on a socket would need a ticker on every server whether anyone looks or not.
- With paired servers, each server answers for itself; the client fetches each one directly, the way it will fetch each server's ships (see the T3 research in #1086).

## Recommendation: which figures to show

In the picker, per server, one compact line:

1. **CPU %** over the last ~5 s (needs purego or gopsutil on macOS; purego alone is the lighter choice).
2. **Memory used %** as Activity Monitor's App + Wired + Compressed, with **memory pressure** driving the warning colour rather than the used %.
3. **Disk used %** from `statfs` on the volume holding `$ADMIRAL_HOME` and the clone roots (one figure unless they differ).
4. **Load 1 / 5 / 15** raw, with the core count, coloured by `load1 / cores`. Hidden on Windows.

If adding a dependency is ruled out, ship 2–4 now (all `x/sys/unix` sysctls and `statfs`, no cgo) and let load stand in for CPU until CPU % lands.

## Probe used

A throwaway `CGO_ENABLED=0` Go program using only `golang.org/x/sys/unix`: `SysctlRaw("vm.loadavg")`, `SysctlRaw` on `vm.page_pageable_internal_count`, `vm.page_purgeable_count`, `vm.page_wired_count`, `kern.memorystatus_level`, `SysctlUint64("vm.compressor_bytes_used")`, `SysctlUint64("hw.memsize")`, and `Statfs($HOME)`. Output:

```
loadavg len=24 38.67 34.42 28.33 scale=2048
ncpu=16 used(app+wired+compressed)=67.4% memorystatus_level=58
statfs type=apfs mnt=/System/Volumes/Data used%(1-avail/blocks)=87.4
elapsed 138.167µs
```
