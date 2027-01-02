// The decoders and formulas on readings recorded from a Mac, against figures worked out in testdata/README.md.
package stationload_test

import (
	"encoding/hex"
	"encoding/json"
	"math"
	"os"
	"testing"

	"github.com/jbuffin/admiral/internal/stationload"
)

type recording struct {
	CPUTicks      [2][4]uint32 `json:"cpuTicks"`
	SampleSeconds int          `json:"sampleSeconds"`
	VMStatistics  string       `json:"vmStatistics64"`
	LoadAvg       string       `json:"vmLoadavg"`
	MemSize       uint64       `json:"hwMemsize"`
	NCPU          int          `json:"hwNcpu"`
	PageSize      uint64       `json:"pageSize"`
	Pressure      int          `json:"memorystatusVMPressureLevel"`
}

func readRecording(t *testing.T) recording {
	t.Helper()
	b, err := os.ReadFile("testdata/recording.json")
	if err != nil {
		t.Fatal(err)
	}
	var r recording
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	return r
}

func unhex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestRecordedVMStatisticsDecodeToWhatVMStatPrinted(t *testing.T) {
	got, err := stationload.DecodeVMStatistics(unhex(t, readRecording(t).VMStatistics))
	if err != nil {
		t.Fatal(err)
	}
	// vm_stat and the raw read can describe slightly different moments, even when vm_stat matches on both sides.
	for _, c := range []struct {
		line      string
		got, want uint64
	}{
		{"Pages active", got.Active, 895128},
		{"Pages inactive", got.Inactive, 930554},
		{"Pages speculative", got.Speculative, 2577},
		{"Pages wired down", got.Wired, 354197},
		{"Pages occupied by compressor", got.Compressor, 775762},
		{"Pages purgeable", got.Purgeable, 7498},
		{"File-backed pages", got.External, 531951},
	} {
		if math.Abs(float64(c.got)-float64(c.want)) > 200 {
			t.Errorf("%s: decoded %d, vm_stat printed %d", c.line, c.got, c.want)
		}
	}
}

func TestRecordedReadingsGiveTheFiguresWorkedOutFromTheSystemTools(t *testing.T) {
	r := readRecording(t)
	stats, err := stationload.DecodeVMStatistics(unhex(t, r.VMStatistics))
	if err != nil {
		t.Fatal(err)
	}
	load, err := stationload.DecodeLoadAvg(unhex(t, r.LoadAvg))
	if err != nil {
		t.Fatal(err)
	}
	ticks := func(v [4]uint32) stationload.CPUTicks {
		return stationload.CPUTicks{User: v[0], System: v[1], Idle: v[2], Nice: v[3]}
	}
	g := newRig()
	g.src.ticks = ticks(r.CPUTicks[0])
	g.src.memory = stationload.Memory{VMStats: stats, PageSize: r.PageSize, Total: r.MemSize}
	g.src.load, g.src.cores, g.src.pressure = load, r.NCPU, r.Pressure

	g.at(0)
	g.src.ticks = ticks(r.CPUTicks[1])
	got := g.at(r.SampleSeconds)

	wantPercent(t, "CPU", got.CPUPercent, 49.849114)
	// 0.01 points is about 300 pages, over the gap seen between vm_stat and the raw read.
	if got.RAMPercent == nil {
		t.Error("RAM: none")
	} else if math.Abs(*got.RAMPercent-76.890596) > 0.01 {
		t.Errorf("RAM: %v, want 76.890596", *got.RAMPercent)
	}
	// sysctl prints two decimals.
	for i, want := range []float64{10.88, 11.92, 10.77} {
		if len(got.Load) != 3 || math.Abs(got.Load[i]-want) > 0.005 {
			t.Fatalf("load %v, want [10.88 11.92 10.77]", got.Load)
		}
	}
	if got.Cores != 16 || got.MemoryPressure == nil || *got.MemoryPressure != 1 {
		t.Errorf("%d cores, pressure %v; want 16 cores at level 1", got.Cores, got.MemoryPressure)
	}
}
