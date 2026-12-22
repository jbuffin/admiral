// The figures of a Windows PC worked out from faked Win32 readings.
package stationload

import (
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

const (
	gib = uint64(1) << 30
	// GetSystemTimes counts in units of 100 ns.
	second = uint64(10_000_000)

	homeDir   = `C:\Users\x\.admiral`
	cloneRoot = `D:\work`
)

var errWin32 = errors.New("fake Win32 call failed")

type fakePC struct {
	idle, kernel, user uint64
	total, available   uint64
	low                bool
	lowErr             error
	// disks is by path: total, available and the volume's serial number.
	disks map[string][3]uint64
	paths []string
	now   time.Time
}

// newPC has 20 GiB of RAM with 5 free, a half full home volume, and counters from a long uptime.
func newPC() *fakePC {
	return &fakePC{
		idle: 9_000_000 * second, kernel: 9_500_000 * second, user: 700_000 * second,
		total: 20 * gib, available: 5 * gib,
		disks: map[string][3]uint64{homeDir: {1000, 500, 0x1111}},
		paths: []string{homeDir},
		now:   time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC),
	}
}

func (f *fakePC) disk(path string) ([3]uint64, error) {
	d, ok := f.disks[path]
	if !ok {
		return d, errWin32
	}
	return d, nil
}

func (f *fakePC) reader() *Reader {
	src := newWin32Source(win32Calls{
		systemTimes:  func() (uint64, uint64, uint64, error) { return f.idle, f.kernel, f.user, nil },
		memoryStatus: func() (uint64, uint64, error) { return f.total, f.available, nil },
		lowMemory:    func() (bool, error) { return f.low, f.lowErr },
		diskSpace: func(path string) (uint64, uint64, error) {
			d, err := f.disk(path)
			return d[0], d[1], err
		},
		volumeSerial: func(path string) (uint32, error) {
			d, err := f.disk(path)
			return uint32(d[2]), err
		},
		cores: func() (int, error) { return 16, nil },
	})
	return New(src, func() time.Time { return f.now }, func() []string { return f.paths })
}

// run moves the clock and the counters; busy kernel time comes on top of idle, as Windows counts it.
func (f *fakePC) run(window time.Duration, idle, busyKernel, user uint64) {
	f.now = f.now.Add(window)
	f.idle += idle
	f.kernel += idle + busyKernel
	f.user += user
}

func wire(t *testing.T, l Load) map[string]any {
	t.Helper()
	b, err := json.Marshal(l)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	return got
}

func wantFigure(t *testing.T, sent map[string]any, key string, want float64) {
	t.Helper()
	if got, ok := sent[key].(float64); !ok || math.Abs(got-want) > 0.01 {
		t.Errorf("%s = %v, want %v", key, sent[key], want)
	}
}

func TestAWindowsPCsCPUIsItsKernelAndUserTimeLessIdle(t *testing.T) {
	for _, c := range []struct {
		what                   string
		window                 time.Duration
		idle, busyKernel, user uint64
		want                   float64
	}{
		// 16 cores for 2 s are 32 core-seconds.
		{"a short window", 2 * time.Second, 24 * second, 2 * second, 6 * second, 25},
		// 800 core-seconds, more than 32 bits of 100 ns units hold.
		{"a long window on many cores", 50 * time.Second, 640 * second, 60 * second, 100 * second, 20},
	} {
		t.Run(c.what, func(t *testing.T) {
			pc := newPC()
			r := pc.reader()
			r.Read()
			pc.run(c.window, c.idle, c.busyKernel, c.user)
			wantFigure(t, wire(t, r.Read()), "cpuPercent", c.want)
		})
	}
}

// Nothing makes Windows move its idle and kernel counters in step.
func TestAWindowsPCWhoseIdleTimeOutrunsItsKernelTimeIsIdleNotBusy(t *testing.T) {
	const millisecond = second / 1000
	for _, c := range []struct {
		what string
		step func(*fakePC)
	}{
		{"idle grows more than kernel between two reads", func(pc *fakePC) {
			pc.idle += 80 * second
			pc.kernel += 80*second - 2*millisecond
		}},
		{"one read has less kernel time than idle time", func(pc *fakePC) {
			pc.idle += 24 * second
			pc.kernel = pc.idle - second
		}},
	} {
		t.Run(c.what, func(t *testing.T) {
			pc := newPC()
			r := pc.reader()
			r.Read()
			busy := pc.kernel - pc.idle
			pc.now = pc.now.Add(5 * time.Second)
			c.step(pc)
			wantFigure(t, wire(t, r.Read()), "cpuPercent", 0)
			// A counter that was far off is right again by the next read.
			if pc.kernel < pc.idle {
				pc.kernel = pc.idle + busy
			}
			pc.run(5*time.Second, 24*second, 2*second, 6*second)
			wantFigure(t, wire(t, r.Read()), "cpuPercent", 25)
		})
	}
}

func TestAWindowsPCSendsAMemoryPressureOnlyOnTheLowMemorySignal(t *testing.T) {
	for _, c := range []struct {
		what      string
		available uint64
		low       bool
		lowErr    error
		ram       float64
		pressure  any
	}{
		// With no pressure sent, the page colors the share itself.
		{"nearly full, no signal", 1 * gib, false, nil, 95, nil},
		{"signaled with room to spare", 15 * gib, true, nil, 25, float64(4)},
		{"the signal cannot be read", 1 * gib, false, errWin32, 95, nil},
	} {
		t.Run(c.what, func(t *testing.T) {
			pc := newPC()
			pc.available, pc.low, pc.lowErr = c.available, c.low, c.lowErr
			sent := wire(t, pc.reader().Read())
			wantFigure(t, sent, "ramPercent", c.ram)
			if got := sent["memoryPressure"]; got != c.pressure {
				t.Errorf("memoryPressure = %v, want %v", got, c.pressure)
			}
		})
	}
}

func TestAWindowsPCsSSDIsTheFullestVolumeOfAdmiralsPaths(t *testing.T) {
	pc := newPC()
	pc.paths = []string{homeDir, cloneRoot}
	pc.disks[cloneRoot] = [3]uint64{1000, 50, 0x2222}
	wantFigure(t, wire(t, pc.reader().Read()), "ssdPercent", 95)
}

// "/" is only the current drive's root on Windows, which need not hold anything of Admiral's.
func TestAWindowsPCWhoseVolumesCannotBeReadSendsNoSSDFigure(t *testing.T) {
	pc := newPC()
	pc.paths = []string{cloneRoot}
	pc.disks = map[string][3]uint64{"/": {1000, 10, 0x3333}}
	sent := wire(t, pc.reader().Read())
	wantFigure(t, sent, "ramPercent", 75)
	if got, has := sent["ssdPercent"]; has {
		t.Errorf("ssdPercent = %v, want none", got)
	}
}

func TestAWindowsPCAnswersItsCoresAndNoLoadAverages(t *testing.T) {
	mux := http.NewServeMux()
	newPC().reader().Routes(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/station/load", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s, want 200", rec.Code, rec.Body)
	}
	var sent map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &sent); err != nil {
		t.Fatal(err)
	}
	wantFigure(t, sent, "cores", 16)
	if got, has := sent["load"]; has {
		t.Errorf("load = %v, want none", got)
	}
}
