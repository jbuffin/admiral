package stationload

import (
	"os"
	"path/filepath"
	"testing"
)

func fixtureProc(t *testing.T, files map[string]string) *procSource {
	t.Helper()
	root := t.TempDir()
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return newProcSource(root, func(string) (Volume, error) { return Volume{FSID: 1, Total: 1000, Available: 250}, nil })
}

const procStat = `cpu  100 20 50 800 30 4 6 10 0 0
cpu0 50 10 25 400 15 2 3 5 0 0
cpu1 50 10 25 400 15 2 3 5 0 0
intr 1
`

func TestProcCPUTicksCountIOWaitAsIdleAndIRQAndStealAsSystem(t *testing.T) {
	got, err := fixtureProc(t, map[string]string{"stat": procStat}).CPUTicks()
	if err != nil {
		t.Fatal(err)
	}
	if want := (CPUTicks{User: 100, System: 50 + 4 + 6 + 10, Idle: 800 + 30, Nice: 20}); got != want {
		t.Errorf("ticks = %+v, want %+v", got, want)
	}
}

func TestProcCoresCountsTheCPULines(t *testing.T) {
	if n, err := fixtureProc(t, map[string]string{"stat": procStat}).Cores(); err != nil || n != 2 {
		t.Errorf("cores = %d, %v, want 2", n, err)
	}
}

func TestProcMemoryIsWhatMemAvailableDoesNotCover(t *testing.T) {
	src := fixtureProc(t, map[string]string{"meminfo": "MemTotal:       16000 kB\nMemFree:         1000 kB\nMemAvailable:    4000 kB\n"})
	m, err := src.Memory()
	if err != nil {
		t.Fatal(err)
	}
	r := New(&memOnly{m}, nil, nil)
	if got := r.readRAM(); got == nil || *got != 75 {
		t.Errorf("RAM = %v, want 75 (12000 of 16000 kB in use)", got)
	}
}

func TestProcLoadAveragesReadTheFirstThreeFields(t *testing.T) {
	got, err := fixtureProc(t, map[string]string{"loadavg": "0.52 1.25 2.00 1/200 12345\n"}).LoadAverages()
	if err != nil || got != [3]float64{0.52, 1.25, 2} {
		t.Errorf("load = %v, %v", got, err)
	}
}

func TestProcSourceIsSupportedAndGivesNoMemoryPressure(t *testing.T) {
	src := fixtureProc(t, nil)
	if !src.Supported() {
		t.Error("a /proc source must be supported")
	}
	if _, err := src.MemoryPressure(); err == nil {
		t.Error("memory pressure is a macOS level; Linux must leave it out")
	}
}

func TestProcMissingFilesLeaveOutTheirFigures(t *testing.T) {
	src := fixtureProc(t, nil)
	if _, err := src.CPUTicks(); err == nil {
		t.Error("no /proc/stat must be an error")
	}
	if _, err := src.Memory(); err == nil {
		t.Error("no /proc/meminfo must be an error")
	}
}

type memOnly struct{ m Memory }

func (*memOnly) Supported() bool                  { return true }
func (*memOnly) CPUTicks() (CPUTicks, error)      { return CPUTicks{}, errUnsupported }
func (s *memOnly) Memory() (Memory, error)        { return s.m, nil }
func (*memOnly) MemoryPressure() (int, error)     { return 0, errUnsupported }
func (*memOnly) Volume(string) (Volume, error)    { return Volume{}, errUnsupported }
func (*memOnly) Purgeable(string) (uint64, error) { return 0, errUnsupported }
func (*memOnly) LoadAverages() ([3]float64, error) {
	return [3]float64{}, errUnsupported
}
func (*memOnly) Cores() (int, error) { return 0, errUnsupported }
