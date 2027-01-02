# Load readings recorded from a Mac

`recording.json` holds the readings of one Apple M4 Max on macOS 27.0.1, and `../recorded_test.go` runs the decoders and formulas on them. It holds counters and sizes only.

## Record again

From the repository root, on a Mac (about 3 minutes):

```sh
go run internal/stationload/testdata/record.go > internal/stationload/testdata/recording.json
```

It writes the raw readings to the file and prints the `vm_stat` and `sysctl` figures taken around them to stderr. Then rework the figures below from what it printed and put them in the test. Never take an expected figure from our code.

The recorder pauses before each take. Back-to-back takes gave a raw answer further from `vm_stat`, probably because the kernel answers a caller that asks often from a cache.

## This recording

`vm_stat` printed the same counts before and after the raw `host_statistics64` read (16384-byte pages):

| Line | Pages |
| --- | --- |
| Pages active | 895128 |
| Pages inactive | 930554 |
| Pages speculative | 2577 |
| Pages wired down | 354197 |
| Pages purgeable | 7498 |
| File-backed pages | 531951 |
| Anonymous pages | 1296308 |
| Pages occupied by compressor | 775762 |

`sysctl` printed:

```text
vm.loadavg: { 10.88 11.92 10.77 }
hw.memsize: 51539607552
hw.ncpu: 16
hw.pagesize: 16384
kern.memorystatus_vm_pressure_level: 1
```

## Expected figures

**RAM** is counted from other `vm_stat` lines than the code adds up: anonymous − purgeable + wired down + occupied by compressor.

- 1296308 − 7498 + 354197 + 775762 = 2418769 pages
- `hw.memsize` is 51539607552 ÷ 16384 = 3145728 pages
- 100 × 2418769 ÷ 3145728 = **76.890596%**

`vm_stat` matched on both sides, yet the raw answer differs by up to 66 pages. One of the two was probably answered from a kernel cache, so matching output doesn't prove they describe the same moment. From this gap, the test allows 200 pages a field and 0.01 points on RAM.

**CPU** is 100 × (user + system) ÷ (user + system + idle + nice), on the differences between two samples 10 s apart:

| | user | system | idle | nice |
| --- | --- | --- | --- | --- |
| first | 296381371 | 192934505 | 966145407 | 0 |
| second | 296386677 | 192937128 | 966153384 | 0 |
| difference | 5306 | 2623 | 7977 | 0 |

100 × (5306 + 2623) ÷ (5306 + 2623 + 7977 + 0) = 100 × 7929 ÷ 15906 = **49.849114%**. These are the recorded counters themselves, so the test allows no more than rounding. Nice stays 0, so this recording can't tell whether nice counts as busy; `stationload_test.go` covers that.

**Load** is `sysctl`'s three figures, which it prints to two decimals, so the test allows 0.005. The recorder reads the raw value between two `sysctl` runs that printed the same.
