// Package stationload reads this station's CPU, RAM, SSD and load figures.
package stationload

import (
	"errors"
	"net/http"
	"time"
)

// CPUTicks are the kernel's cumulative 32-bit counters, which wrap.
type CPUTicks struct{ User, System, Idle, Nice uint32 }

// VMStats are page counts.
type VMStats struct {
	Active, Inactive, Speculative, Wired, Compressor, Purgeable, External uint64
}

// Memory is the page counts with what turns them into a share of the machine.
type Memory struct {
	VMStats
	PageSize, Total uint64
}

// Volume is what statfs says about the volume holding a path, in bytes.
type Volume struct {
	FSID             uint64
	Total, Available uint64
}

// Source takes the raw readings.
type Source interface {
	Supported() bool
	CPUTicks() (CPUTicks, error)
	Memory() (Memory, error)
	MemoryPressure() (int, error)
	Volume(path string) (Volume, error)
	// Purgeable is the bytes the system could free on the volume holding path.
	Purgeable(path string) (uint64, error)
	LoadAverages() ([3]float64, error)
	Cores() (int, error)
}

// Load is the answer of GET /api/station/load; a figure that could not be read is left out.
type Load struct {
	CPUPercent     *float64  `json:"cpuPercent,omitempty"`
	RAMPercent     *float64  `json:"ramPercent,omitempty"`
	MemoryPressure *int      `json:"memoryPressure,omitempty"`
	SSDPercent     *float64  `json:"ssdPercent,omitempty"`
	Load           []float64 `json:"load,omitempty"`
	Cores          int       `json:"cores,omitempty"`
}

var errNotImplemented = errors.New("not implemented")

// Reader works out the figures from a source's readings.
type Reader struct{}

// New takes the source, the clock, and the paths whose volumes count, asked on every read.
func New(src Source, now func() time.Time, paths func() []string) *Reader { return &Reader{} }

// Read answers the figures as they are now.
func (r *Reader) Read() Load { return Load{} }

// Routes registers GET /api/station/load.
func (r *Reader) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/station/load", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"not implemented"}` + "\n"))
	})
}

// Unsupported is the source of a build that reads no load.
func Unsupported() Source { return unsupported{} }

type unsupported struct{}

func (unsupported) Supported() bool                  { return false }
func (unsupported) CPUTicks() (CPUTicks, error)      { return CPUTicks{}, errNotImplemented }
func (unsupported) Memory() (Memory, error)          { return Memory{}, errNotImplemented }
func (unsupported) MemoryPressure() (int, error)     { return 0, errNotImplemented }
func (unsupported) Volume(string) (Volume, error)    { return Volume{}, errNotImplemented }
func (unsupported) Purgeable(string) (uint64, error) { return 0, errNotImplemented }
func (unsupported) LoadAverages() ([3]float64, error) {
	return [3]float64{}, errNotImplemented
}
func (unsupported) Cores() (int, error) { return 0, errNotImplemented }

// DecodeLoadAvg reads the bytes of the vm.loadavg sysctl.
func DecodeLoadAvg(b []byte) ([3]float64, error) { return [3]float64{}, errNotImplemented }

// DecodeVMStatistics reads the bytes of xnu's struct vm_statistics64.
func DecodeVMStatistics(b []byte) (VMStats, error) { return VMStats{}, errNotImplemented }
