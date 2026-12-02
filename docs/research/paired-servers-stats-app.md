# How the Stats app computes CPU, RAM pressure and SSD %

> Research for [Map: ships run on any paired Admiral server](https://github.com/jbuffin/admiral/issues/1077), ticket [#1089](https://github.com/jbuffin/admiral/issues/1089), 2026-12-02. Follows [How an Admiral server reads its own CPU, RAM, disk and load](https://github.com/jbuffin/admiral/blob/research/paired-servers-load/docs/research/paired-servers-load.md) (#1087).

The engineer wants the launch orders server picker to show load the way the Stats menu bar app does: CPU %, RAM % coloured by memory pressure, and SSD %. This note reads Stats' source to say exactly how it gets each figure, then how Admiral reads the same figure in Go with `CGO_ENABLED=0`.

## Sources

- **Stats** is [github.com/exelban/stats](https://github.com/exelban/stats) (Serhiy Mytrovtsiy, MIT; the bundle ids are `eu.exelban.*`, as in `Kit/module/reader.swift`). Read at commit [`f871acf`](https://github.com/exelban/stats/tree/f871acf2f49f1565e6d97a91b3f24811527da64b) (main, 2026-12-01). Links below are permalinks at that commit; `S/` stands for `https://github.com/exelban/stats/blob/f871acf2f49f1565e6d97a91b3f24811527da64b/`.
- **xnu** (the macOS kernel) at [`f6217f8`](https://github.com/apple-oss-distributions/xnu/tree/f6217f891ac0bb64f3d375211650a4c1ff8ca1ea) for the sysctls; `X/` stands for `https://github.com/apple-oss-distributions/xnu/blob/f6217f891ac0bb64f3d375211650a4c1ff8ca1ea/`.
- **The macOS SDK headers** (Command Line Tools SDK): `mach/host_info.h`, `mach/machine.h`, and CarbonCore's `DiskSpaceRecovery.h`.
- A throwaway `CGO_ENABLED=0` Go probe (end of note) that reproduces each figure on an Apple-silicon Mac.

## CPU %

**What Stats does.** `LoadReader.read()` ([S/Modules/CPU/readers.swift#L98-L125](https://github.com/exelban/stats/blob/f871acf2f49f1565e6d97a91b3f24811527da64b/Modules/CPU/readers.swift#L98-L125)) calls `host_statistics(mach_host_self(), HOST_CPU_LOAD_INFO, …)` ([L163-L179](https://github.com/exelban/stats/blob/f871acf2f49f1565e6d97a91b3f24811527da64b/Modules/CPU/readers.swift#L163-L179)), which returns four cumulative tick counters indexed by `CPU_STATE_USER`, `SYSTEM`, `IDLE`, `NICE` (0–3, SDK `mach/machine.h`; flavor 3 in `mach/host_info.h`). It diffs them against the previous read and computes:

- `system = Δsys / Δ(user+sys+idle+nice)`, `user = Δuser / Δtotal`
- **`totalUsage = system + user`** ([L125](https://github.com/exelban/stats/blob/f871acf2f49f1565e6d97a91b3f24811527da64b/Modules/CPU/readers.swift#L125)). Nice ticks are in the denominator but **not** counted as busy.

So the menu-bar number is **whole-machine user + system**, not per-core. The mini widget shows `value.totalUsage` ([S/Modules/CPU/main.swift#L204-L209](https://github.com/exelban/stats/blob/f871acf2f49f1565e6d97a91b3f24811527da64b/Modules/CPU/main.swift#L204-L209)), drawn as a whole percent: `Int(value.rounded(toPlaces: 2) * 100)` ([S/Kit/Widgets/Mini.swift#L144](https://github.com/exelban/stats/blob/f871acf2f49f1565e6d97a91b3f24811527da64b/Kit/Widgets/Mini.swift#L144)).

Per-core figures come from a second call in the same read, `host_processor_info(…, PROCESSOR_CPU_LOAD_INFO, …)` ([L45-L65](https://github.com/exelban/stats/blob/f871acf2f49f1565e6d97a91b3f24811527da64b/Modules/CPU/readers.swift#L45-L65)), where busy there **does** include nice; they feed the per-core bars, and E-core / P-core averages, not the headline number.

Details worth copying or avoiding:

- The window is one update interval (default **1 s**, see below): each read diffs against the read before.
- `previousInfo` starts zeroed ([L22](https://github.com/exelban/stats/blob/f871acf2f49f1565e6d97a91b3f24811527da64b/Modules/CPU/readers.swift#L22)), so the very first reading is the average since boot. Admiral should not copy that.
- The popup's load average is a separate reader that runs `/usr/bin/uptime` every 15 s and parses its output ([L588-L618](https://github.com/exelban/stats/blob/f871acf2f49f1565e6d97a91b3f24811527da64b/Modules/CPU/readers.swift#L588-L618)). Admiral's `vm.loadavg` sysctl from #1087 gives the same numbers without a fork.

**Admiral in Go, no cgo.** Load `/usr/lib/libSystem.B.dylib` with [purego](https://github.com/ebitengine/purego), register `mach_host_self` and `host_statistics`, and read `[4]uint32` with flavor 3, count 4. Busy % = `Δ(user+system) / Δ(user+system+idle+nice)`. This is what #1087 recommended, with one change: **leave nice out of the numerator** to match Stats (nice is almost always near zero on a Mac, so the two agree in practice). The probe builds with `CGO_ENABLED=0` and works.

## RAM % and its pressure colour

**Which pages Stats counts as used.** `UsageReader.read()` ([S/Modules/RAM/readers.swift#L37-L106](https://github.com/exelban/stats/blob/f871acf2f49f1565e6d97a91b3f24811527da64b/Modules/RAM/readers.swift#L37-L106)) calls `host_statistics64(mach_host_self(), HOST_VM_INFO64, …)` (flavor 4) and computes, in pages × `vm_page_size`:

```
used = active + inactive + speculative + wired + compressor_page_count − purgeable − external
```

([L48-L58](https://github.com/exelban/stats/blob/f871acf2f49f1565e6d97a91b3f24811527da64b/Modules/RAM/readers.swift#L48-L58)). Total is `host_info(HOST_BASIC_INFO).max_mem` ([L18-L35](https://github.com/exelban/stats/blob/f871acf2f49f1565e6d97a91b3f24811527da64b/Modules/RAM/readers.swift#L18-L35)). The shown percentage is `(total − free) / total`, which with `free = total − used` is just **used / total** ([S/Modules/RAM/main.swift#L34-L36](https://github.com/exelban/stats/blob/f871acf2f49f1565e6d97a91b3f24811527da64b/Modules/RAM/main.swift#L34-L36)). It also reports `app = used − wired − compressed` ([readers L94](https://github.com/exelban/stats/blob/f871acf2f49f1565e6d97a91b3f24811527da64b/Modules/RAM/readers.swift#L94)).

Active + inactive + speculative are the pageable pages, which split into anonymous (`internal`) and file-backed (`external`). So Stats' formula is **App (anonymous − purgeable) + Wired + Compressed**: the same breakdown as Activity Monitor's "Memory Used" that #1087 recommended. The one real difference is **Compressed**: Stats uses `compressor_page_count`, "# of pages used by the compressed pager to hold all the compressed data" ([X/osfmk/mach/vm_statistics.h#L170](https://github.com/apple-oss-distributions/xnu/blob/f6217f891ac0bb64f3d375211650a4c1ff8ca1ea/osfmk/mach/vm_statistics.h#L170); `vm_stat`'s "Pages occupied by compressor"), while #1087 used the `vm.compressor_bytes_used` sysctl. On the probe Mac they differed by about 10 % of the compressed figure, and the totals by about 2 points (77.7 % Stats-style vs 75.5 % sysctl-only).

**How Stats gets memory pressure.** Two sysctls, read by name in the same reader ([L61-L78](https://github.com/exelban/stats/blob/f871acf2f49f1565e6d97a91b3f24811527da64b/Modules/RAM/readers.swift#L61-L78)):

- `kern.memorystatus_vm_pressure_level` → the **level**. The kernel returns the kevent dispatch level ([X/bsd/kern/kern_memorystatus_notify.c#L1775-L1805](https://github.com/apple-oss-distributions/xnu/blob/f6217f891ac0bb64f3d375211650a4c1ff8ca1ea/bsd/kern/kern_memorystatus_notify.c#L1776-L1806), handler [L1884-L1898](https://github.com/apple-oss-distributions/xnu/blob/f6217f891ac0bb64f3d375211650a4c1ff8ca1ea/bsd/kern/kern_memorystatus_notify.c#L1884-L1898)): `NOTE_MEMORYSTATUS_PRESSURE_NORMAL` 1, `WARN` 2 (internal Warning or Urgent), `CRITICAL` 4 ([X/bsd/sys/event_private.h#L301-L303](https://github.com/apple-oss-distributions/xnu/blob/f6217f891ac0bb64f3d375211650a4c1ff8ca1ea/bsd/sys/event_private.h#L301-L303)). On release kernels the sysctl is `CTLFLAG_MASKED` ([L1909-L1910](https://github.com/apple-oss-distributions/xnu/blob/f6217f891ac0bb64f3d375211650a4c1ff8ca1ea/bsd/kern/kern_memorystatus_notify.c#L1909-L1910)): hidden from `sysctl -a` but readable by name, and on macOS without a privilege check (the check is `#if !XNU_TARGET_OS_OSX`).
- `kern.memorystatus_level` → a **percentage**, shown as `100 − level` ([X/bsd/kern/kern_memorystatus.c#L875](https://github.com/apple-oss-distributions/xnu/blob/f6217f891ac0bb64f3d375211650a4c1ff8ca1ea/bsd/kern/kern_memorystatus.c#L875); `memory_pressure(1)` prints the same value as "System-wide memory free percentage"). Stats only shows it in the text widget (`$pressure.percentage`); it does not drive the colour.

**Which levels map to which colours.** Stats maps level 2 → `.warning`, 4 → `.critical`, anything else → `.normal` ([L65-L70](https://github.com/exelban/stats/blob/f871acf2f49f1565e6d97a91b3f24811527da64b/Modules/RAM/readers.swift#L65-L70)), and `RAMPressure.pressureColor()` paints them ([S/Kit/types.swift#L440-L453](https://github.com/exelban/stats/blob/f871acf2f49f1565e6d97a91b3f24811527da64b/Kit/types.swift#L440-L453)):

| Kernel level | Stats state | Colour |
|---|---|---|
| 1 (normal) | normal | `systemGreen` |
| 2 (warn) | warning | `systemOrange` |
| 4 (critical) | critical | `systemRed` |

That is the same three-state signal Activity Monitor's Memory Pressure graph uses. The mini widget applies it only when its colour setting is "Based on pressure" ([S/Kit/Widgets/Mini.swift#L130-L135](https://github.com/exelban/stats/blob/f871acf2f49f1565e6d97a91b3f24811527da64b/Kit/Widgets/Mini.swift#L130-L135)); the default is monochrome ([L16](https://github.com/exelban/stats/blob/f871acf2f49f1565e6d97a91b3f24811527da64b/Kit/Widgets/Mini.swift#L16)), so the engineer picked it. Pressure colouring is RAM-only: CPU and Disk list `pressure` under "Unsupported colors" (`Modules/CPU/config.plist`, `Modules/Disk/config.plist`).

**Admiral in Go, no cgo.**

- Since CPU % already needs purego, call `host_statistics64` with flavor 4 through the same handle and decode `struct vm_statistics64` ([X/osfmk/mach/vm_statistics.h#L142-L177](https://github.com/apple-oss-distributions/xnu/blob/f6217f891ac0bb64f3d375211650a4c1ff8ca1ea/osfmk/mach/vm_statistics.h#L142-L177)) into a Go struct with the same field order (count = offset of `swapped_count` / 4, as Stats does). Apply Stats' formula and divide by `hw.memsize`. This matches Stats exactly.
- Without purego, #1087's sysctls (`vm.page_pageable_internal_count`, `vm.page_purgeable_count`, `vm.page_wired_count`, `vm.compressor_bytes_used`) give the same breakdown within a couple of points. There is no `vm.page_active_count` or `vm.page_inactive_count` sysctl, and none for `compressor_page_count`.
- Pressure level: `unix.SysctlUint32("kern.memorystatus_vm_pressure_level")` (read 1 on the probe Mac). Colour green / orange / red for 1 / 2 / 4. #1087 suggested colouring by `100 − kern.memorystatus_level`; use the **level** instead to match Stats and Activity Monitor, and keep the percentage only as a tooltip if wanted.

## SSD %

**Which volume.** `CapacityReader` lists mounted volumes with `FileManager.mountedVolumeURLs(…, .skipHiddenVolumes)`, keeps `/` and `/Volumes/*`, and drops Recovery and (by default) removable media ([S/Modules/Disk/readers.swift#L53-L117](https://github.com/exelban/stats/blob/f871acf2f49f1565e6d97a91b3f24811527da64b/Modules/Disk/readers.swift#L53-L117), [L335-L411](https://github.com/exelban/stats/blob/f871acf2f49f1565e6d97a91b3f24811527da64b/Modules/Disk/readers.swift#L335-L411)). The menu bar shows the disk named in settings, else the **root volume** `/` ([S/Modules/Disk/main.swift#L293-L314](https://github.com/exelban/stats/blob/f871acf2f49f1565e6d97a91b3f24811527da64b/Modules/Disk/main.swift#L293-L314)). The mini widget is titled "SSD" (`Modules/Disk/config.plist`).

**How it measures it.** `diskSpaceInBytes` ([L119-L143](https://github.com/exelban/stats/blob/f871acf2f49f1565e6d97a91b3f24811527da64b/Modules/Disk/readers.swift#L119-L143)) calls `statfs(path)`: `total = f_blocks × f_bsize`, `available = f_bavail × f_bsize`. On APFS, `statfs("/")` reports the **whole container** (container size, container free), as #1087 found. Then, for APFS only, it adds purgeable space:

- `CSDiskSpaceGetRecoveryEstimate(url)`, a public CoreServices (CarbonCore) function: "a quick, conservative estimate of the number of recoverable bytes on the specified volume … only intended for display in the user interface" (SDK `CoreServices.framework/…/CarbonCore.framework/Headers/DiskSpaceRecovery.h`, macOS 10.7+).
- Cached per path for 60 s ([L131-L139](https://github.com/exelban/stats/blob/f871acf2f49f1565e6d97a91b3f24811527da64b/Modules/Disk/readers.swift#L131-L139)) and ignored if larger than used.
- `free = available + purgeable`; percent used = `(total − free) / total` ([S/Modules/Disk/main.swift#L68-L79](https://github.com/exelban/stats/blob/f871acf2f49f1565e6d97a91b3f24811527da64b/Modules/Disk/main.swift#L68-L79)).

So **Stats counts purgeable space as free**, close to what Finder shows. If `statfs` fails it falls back to Foundation's `volumeAvailableCapacityForImportantUsage` ([L145-L165](https://github.com/exelban/stats/blob/f871acf2f49f1565e6d97a91b3f24811527da64b/Modules/Disk/readers.swift#L145-L165)).

**Admiral in Go, no cgo.**

- `unix.Statfs("/", &st)` (or on `$ADMIRAL_HOME`, which is on the same container on a normal Mac) for total and available, as #1087 said.
- Add purgeable with purego: `Dlopen` CoreFoundation and CoreServices, build the URL with `CFURLCreateFromFileSystemRepresentation(nil, "/", 1, true)`, call `CSDiskSpaceGetRecoveryEstimate(url)` (returns `uint64` bytes), `CFRelease` the URL. Cache it for 60 s, like Stats. On the probe Mac this moved the figure from 87.7 % (statfs only) to 82.4 % (Stats-style), a 5-point gap. That gap is why #1087's statfs-only figure won't match the engineer's menu bar.
- Without purego, use statfs alone and accept that it reads a few points fuller than Stats.

## Default refresh interval

Every Stats reader defaults to **1 s** (`defaultInterval = 1`, [S/Kit/module/reader.swift#L57](https://github.com/exelban/stats/blob/f871acf2f49f1565e6d97a91b3f24811527da64b/Kit/module/reader.swift#L57)), overridden per module by the stored `<Module>_updateInterval` ([L109-L113](https://github.com/exelban/stats/blob/f871acf2f49f1565e6d97a91b3f24811527da64b/Kit/module/reader.swift#L109-L113)); the choices are 1, 2, 3, 5, 10, 15, 30 or 60 s ([S/Kit/types.swift#L180-L189](https://github.com/exelban/stats/blob/f871acf2f49f1565e6d97a91b3f24811527da64b/Kit/types.swift#L180-L189)). The CPU and RAM settings panes also default to 1 s. The Disk settings pane shows 10 s as its default (`updateIntervalValue = 10`, `Modules/Disk/settings.swift` L38), but nothing stores that until the user changes it, so the capacity reader also ticks every 1 s by default; the purgeable estimate inside it refreshes at most every 60 s. Battery is the only reader with a different code default (5 s). The load average reader is fixed at 15 s.

## Where Stats differs from #1087, and what Admiral should do

| Figure | #1087 said | Stats does | Admiral, to match Stats (no cgo) |
|---|---|---|---|
| CPU % | `host_statistics` via purego; busy = user+sys+nice; ~5 s window | same call; busy = **user + system** (nice excluded); 1 s window; first read is since boot | purego `host_statistics(HOST_CPU_LOAD_INFO)`; busy = user+system; keep #1087's ~5 s on-request window (steadier for a picker); never show a since-boot first read |
| RAM % | sysctls: internal − purgeable + wired + `compressor_bytes_used` | `host_statistics64`: active+inactive+spec+wired+**compressor pages** − purgeable − external | purego `host_statistics64(HOST_VM_INFO64)` with Stats' formula; sysctls as fallback (within ~2 points) |
| RAM colour | by `100 − kern.memorystatus_level` | by **`kern.memorystatus_vm_pressure_level`**: 1 green, 2 orange, 4 red | `unix.SysctlUint32("kern.memorystatus_vm_pressure_level")`, same three colours |
| Disk % | `statfs` only; purgeable counted as used | `statfs("/")` + `CSDiskSpaceGetRecoveryEstimate` (purgeable counted as **free**), cached 60 s | statfs + purego CoreServices call, cached 60 s |
| Load | `vm.loadavg` sysctl | forks `/usr/bin/uptime` every 15 s | keep `vm.loadavg` |
| Refresh | on request, ~5 s while the picker is open | ticker, 1 s | keep on-request; the window is a choice, not a match |

One purego handle covers all three. The probe shows the whole set runs with `CGO_ENABLED=0`. Purego is the single new dependency #1087 already weighed for CPU %; it adds no cost to RAM or disk once it's there.

## Probe

A `CGO_ENABLED=0` Go program (Go 1.26, `github.com/ebitengine/purego` v0.11.3, `golang.org/x/sys`) that loads libSystem, CoreFoundation and CoreServices with purego and reproduces each Stats figure. Output on an Apple-silicon Mac:

```
cpu user+sys=20.3% (with nice 20.3%)
ram used=77.7% pressure_level=1 pressure%=41
ram sysctl-approx=75.5%
disk statfs-only=87.7% stats-style(with purgeable)=82.4% purgeable=5.3% of container
elapsed excl sleep 89.5ms
```

The 89 ms includes three `Dlopen`s and the first `CSDiskSpaceGetRecoveryEstimate` call; the Mach calls and sysctls themselves take microseconds (#1087).
