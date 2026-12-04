// The load figures worked out from a fake source on a fake clock.
package stationload_test

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/stationload"
)

var errRead = errors.New("fake read failed")

type fakeSource struct {
	ticks    stationload.CPUTicks
	memory   stationload.Memory
	pressure int
	volumes  map[string]stationload.Volume
	// purgeable is by path; reads counts the estimates by volume.
	purgeable map[string]uint64
	reads     map[uint64]int
	load      [3]float64
	cores     int
	failing   map[string]bool
}

func (f *fakeSource) fail(what string) error {
	if f.failing[what] {
		return errRead
	}
	return nil
}

func (f *fakeSource) Supported() bool { return true }
func (f *fakeSource) CPUTicks() (stationload.CPUTicks, error) {
	return f.ticks, f.fail("cpu")
}
func (f *fakeSource) Memory() (stationload.Memory, error) { return f.memory, f.fail("memory") }
func (f *fakeSource) MemoryPressure() (int, error)        { return f.pressure, f.fail("pressure") }
func (f *fakeSource) Volume(path string) (stationload.Volume, error) {
	v, ok := f.volumes[path]
	if !ok {
		return stationload.Volume{}, errRead
	}
	return v, nil
}
func (f *fakeSource) Purgeable(path string) (uint64, error) {
	f.reads[f.volumes[path].FSID]++
	return f.purgeable[path], nil
}
func (f *fakeSource) LoadAverages() ([3]float64, error) { return f.load, f.fail("load") }
func (f *fakeSource) Cores() (int, error)               { return f.cores, f.fail("cores") }

type rig struct {
	src    *fakeSource
	now    time.Time
	start  time.Time
	paths  []string
	reader *stationload.Reader
}

// newRig reads RAM as 80%, SSD as 80%, and the load of a 16 core machine.
func newRig() *rig {
	start := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	g := &rig{now: start, start: start, paths: []string{"/home/admiral"}, src: &fakeSource{
		ticks: stationload.CPUTicks{User: 1000, System: 1000, Idle: 7000, Nice: 1000},
		memory: stationload.Memory{PageSize: 16384, Total: 1000 * 16384, VMStats: stationload.VMStats{
			Active: 300, Inactive: 200, Speculative: 100, Wired: 250, Compressor: 150, Purgeable: 50, External: 150}},
		pressure:  1,
		volumes:   map[string]stationload.Volume{"/home/admiral": {FSID: 1, Total: 1000, Available: 100}},
		purgeable: map[string]uint64{"/home/admiral": 100},
		reads:     map[uint64]int{},
		load:      [3]float64{6.5, 5.25, 5},
		cores:     16,
		failing:   map[string]bool{},
	}}
	g.reader = stationload.New(g.src, func() time.Time { return g.now }, func() []string { return g.paths })
	return g
}

func (g *rig) at(seconds int) stationload.Load {
	g.now = g.start.Add(time.Duration(seconds) * time.Second)
	return g.reader.Read()
}

func (g *rig) tick(user, system, idle, nice uint32) {
	g.src.ticks.User += user
	g.src.ticks.System += system
	g.src.ticks.Idle += idle
	g.src.ticks.Nice += nice
}

func wantPercent(t *testing.T, what string, got *float64, want float64) {
	t.Helper()
	if got == nil {
		t.Errorf("%s: none, want %v", what, want)
		return
	}
	if math.Abs(*got-want) > 0.001 {
		t.Errorf("%s: %v, want %v", what, *got, want)
	}
}

func wantNone(t *testing.T, what string, got *float64) {
	t.Helper()
	if got != nil {
		t.Errorf("%s: %v, want none", what, *got)
	}
}

func TestACPUFigureNeedsTwoSamplesAndCountsUserAndSystem(t *testing.T) {
	g := newRig()
	first := g.at(0)
	wantNone(t, "cold CPU", first.CPUPercent)
	wantPercent(t, "RAM on a cold read", first.RAMPercent, 80)
	// 150 busy of 1000 ticks; counting nice as busy would give 20.
	g.tick(100, 50, 800, 50)
	wantPercent(t, "CPU after 2 s", g.at(2).CPUPercent, 15)
}

func TestCPUTicksMayWrap(t *testing.T) {
	g := newRig()
	g.src.ticks.Idle = math.MaxUint32 - 99
	g.at(0)
	g.tick(100, 100, 800, 0)
	wantPercent(t, "CPU across a wrapped counter", g.at(2).CPUPercent, 20)
}

func TestSeveralPollersDiffOverASteadyWindow(t *testing.T) {
	g := newRig()
	wantNone(t, "at 0 s", g.at(0).CPUPercent)
	wantNone(t, "at 1 s", g.at(1).CPUPercent)
	g.tick(100, 0, 900, 0)
	wantPercent(t, "at 3 s, against the 0 s sample", g.at(3).CPUPercent, 10)
	g.tick(500, 0, 500, 0)
	// Against the 0 s sample, 600 of 2000; against the 3 s read it would be 50.
	wantPercent(t, "at 6 s, still against the 0 s sample", g.at(6).CPUPercent, 30)
	g.tick(900, 0, 100, 0)
	wantPercent(t, "at 7 s, 1 s after the sample was replaced", g.at(7).CPUPercent, 30)
	// Against the 6 s sample alone.
	wantPercent(t, "at 8 s, against the 6 s sample", g.at(8).CPUPercent, 90)
}

func TestASampleOlderThanAMinuteCountsAsNone(t *testing.T) {
	g := newRig()
	g.at(0)
	g.tick(100, 0, 900, 0)
	wantPercent(t, "at 2 s", g.at(2).CPUPercent, 10)
	g.tick(500, 0, 500, 0)
	wantNone(t, "61 s after the stored sample", g.at(61).CPUPercent)
	wantNone(t, "1 s after the cold read, not the figure from before the gap", g.at(62).CPUPercent)
	g.tick(200, 0, 800, 0)
	wantPercent(t, "2 s after the cold read", g.at(63).CPUPercent, 20)
}

func TestRAMIsStatsFormulaWithThePressureLevelAsRead(t *testing.T) {
	for _, level := range []int{1, 2, 4, 3} {
		g := newRig()
		g.src.pressure = level
		got := g.at(0)
		// 300+200+100+250+150-50-150 = 800 of 1000 pages.
		wantPercent(t, "RAM", got.RAMPercent, 80)
		if got.MemoryPressure == nil || *got.MemoryPressure != level {
			t.Errorf("pressure %v, want %d as read", got.MemoryPressure, level)
		}
	}
}

func TestSSDCountsPurgeableAsFreeUnlessTheEstimateExceedsWhatIsUsed(t *testing.T) {
	for _, c := range []struct {
		name                 string
		available, purgeable uint64
		want                 float64
	}{
		{"purgeable counted free", 100, 100, 80},
		{"estimate larger than used", 900, 200, 10},
	} {
		t.Run(c.name, func(t *testing.T) {
			g := newRig()
			g.src.volumes["/home/admiral"] = stationload.Volume{FSID: 1, Total: 1000, Available: c.available}
			g.src.purgeable["/home/admiral"] = c.purgeable
			wantPercent(t, "SSD", g.at(0).SSDPercent, c.want)
		})
	}
}

func TestThePurgeableEstimateIsReadOnceAMinutePerVolume(t *testing.T) {
	g := newRig()
	g.paths = []string{"/home/admiral", "/home/clones", "/other"}
	g.src.volumes["/home/clones"] = g.src.volumes["/home/admiral"]
	g.src.volumes["/other"] = stationload.Volume{FSID: 2, Total: 1000, Available: 500}
	g.at(0)
	g.src.purgeable["/home/admiral"] = 300
	g.src.purgeable["/home/clones"] = 300
	wantPercent(t, "SSD within the minute", g.at(59).SSDPercent, 80)
	if g.src.reads[1] != 1 || g.src.reads[2] != 1 {
		t.Errorf("estimates read %v within a minute, want one per volume", g.src.reads)
	}
	wantPercent(t, "SSD after the minute", g.at(61).SSDPercent, 60)
	if g.src.reads[1] != 2 || g.src.reads[2] != 2 {
		t.Errorf("estimates read %v after a minute, want two per volume", g.src.reads)
	}
}

func TestSSDIsTheFullestVolumeOfAdmiralsPaths(t *testing.T) {
	g := newRig()
	g.paths = []string{"/home/admiral", "/disk/clones", "/missing"}
	g.src.volumes["/disk/clones"] = stationload.Volume{FSID: 2, Total: 1000, Available: 50}
	// Fuller than either, so counting the root while a path can be read would show.
	g.src.volumes["/"] = stationload.Volume{FSID: 3, Total: 1000, Available: 10}
	wantPercent(t, "the fullest of two volumes", g.at(0).SSDPercent, 95)
	// Paths are asked afresh, since fleets change while Admiral runs.
	g.paths = []string{"/home/admiral"}
	wantPercent(t, "after the clone root left", g.at(1).SSDPercent, 80)
	g.paths = []string{"/missing"}
	wantPercent(t, "the root when no path can be read", g.at(2).SSDPercent, 99)
}

func TestLoadIsTheThreeAveragesAsReadWithTheCores(t *testing.T) {
	got := newRig().at(0)
	if !slices.Equal(got.Load, []float64{6.5, 5.25, 5}) || got.Cores != 16 {
		t.Errorf("load %v on %d cores, want [6.5 5.25 5] on 16", got.Load, got.Cores)
	}
}

func TestAFailedReadingLeavesOutOnlyItsOwnFigure(t *testing.T) {
	all := []string{"cpuPercent", "ramPercent", "memoryPressure", "ssdPercent", "load", "cores"}
	for what, gone := range map[string]string{
		"cpu": "cpuPercent", "memory": "ramPercent", "pressure": "memoryPressure",
		"volume": "ssdPercent", "load": "load", "cores": "cores",
	} {
		t.Run(what, func(t *testing.T) {
			g := newRig()
			g.at(0)
			g.tick(100, 0, 900, 0)
			if what == "volume" {
				g.src.volumes = nil
			}
			g.src.failing[what] = true
			b, err := json.Marshal(g.at(2))
			if err != nil {
				t.Fatal(err)
			}
			var got map[string]any
			if err := json.Unmarshal(b, &got); err != nil {
				t.Fatal(err)
			}
			for _, key := range all {
				if _, has := got[key]; has == (key == gone) {
					t.Errorf("%s: present %t in %s", key, has, b)
				}
			}
		})
	}
}

func serve(r *stationload.Reader) *httptest.ResponseRecorder {
	mux := http.NewServeMux()
	r.Routes(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/station/load", nil))
	return rec
}

func answer(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("%d %q is not a JSON object", rec.Code, rec.Body)
	}
	return got
}

func TestTheRouteAnswersTheFigures(t *testing.T) {
	g := newRig()
	cold := serve(g.reader)
	if cold.Code != 200 || cold.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("cold: %d %q %s", cold.Code, cold.Header().Get("Content-Type"), cold.Body)
	}
	if _, has := answer(t, cold)["cpuPercent"]; has {
		t.Errorf("cold answer has cpuPercent: %s", cold.Body)
	}
	g.tick(100, 50, 800, 50)
	g.now = g.now.Add(5 * time.Second)
	rec := serve(g.reader)
	want := `{"cores":16,"cpuPercent":15,"load":[6.5,5.25,5],"memoryPressure":1,"ramPercent":80,"ssdPercent":80}`
	got, _ := json.Marshal(answer(t, rec))
	if rec.Code != 200 || string(got) != want {
		t.Errorf("%d %s, want 200 %s", rec.Code, got, want)
	}
}

func TestTheRouteAnswers501OnABuildThatReadsNoLoad(t *testing.T) {
	r := stationload.New(stationload.Unsupported(), time.Now, func() []string { return nil })
	rec := serve(r)
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("%d %s, want 501", rec.Code, rec.Body)
	}
	if reason, _ := answer(t, rec)["error"].(string); reason == "" {
		t.Errorf("501 without a reason: %s", rec.Body)
	}
}

// struct loadavg on arm64: three uint32 averages, four bytes of padding, an int64 scale.
func TestDecodeLoadAvg(t *testing.T) {
	b := make([]byte, 24)
	binary.LittleEndian.PutUint32(b[0:], 13312)
	binary.LittleEndian.PutUint32(b[4:], 10752)
	binary.LittleEndian.PutUint32(b[8:], 10240)
	binary.LittleEndian.PutUint32(b[12:], 0xdeadbeef)
	binary.LittleEndian.PutUint64(b[16:], 2048)
	got, err := stationload.DecodeLoadAvg(b)
	if err != nil || got != [3]float64{6.5, 5.25, 5} {
		t.Errorf("%v, %v; want [6.5 5.25 5]", got, err)
	}
	if _, err := stationload.DecodeLoadAvg(b[:16]); err == nil {
		t.Error("a short answer decoded")
	}
	binary.LittleEndian.PutUint64(b[16:], 0)
	if _, err := stationload.DecodeLoadAvg(b); err == nil {
		t.Error("a zero scale decoded")
	}
}

// Offsets follow struct vm_statistics64 in xnu's osfmk/mach/vm_statistics.h at f6217f8.
func TestDecodeVMStatistics(t *testing.T) {
	b := make([]byte, 160)
	// Every field gets its own value, so reading a neighbour shows.
	for i := 0; i < len(b); i += 4 {
		binary.LittleEndian.PutUint32(b[i:], uint32(90000+i))
	}
	for offset, v := range map[int]uint32{4: 300, 8: 200, 12: 250, 88: 50, 92: 100, 128: 150, 136: 160} {
		binary.LittleEndian.PutUint32(b[offset:], v)
	}
	want := stationload.VMStats{Active: 300, Inactive: 200, Speculative: 100, Wired: 250, Compressor: 150, Purgeable: 50, External: 160}
	// 152 bytes is the struct without swapped_count, the count Stats asks for.
	for _, n := range []int{160, 152} {
		if got, err := stationload.DecodeVMStatistics(b[:n]); err != nil || got != want {
			t.Errorf("%d bytes: %+v, %v; want %+v", n, got, err, want)
		}
	}
	if _, err := stationload.DecodeVMStatistics(b[:96]); err == nil {
		t.Error("an answer that stops before the compressor pages decoded")
	}
}
