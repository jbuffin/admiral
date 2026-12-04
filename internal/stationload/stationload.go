// Package stationload reads this station's CPU, RAM, SSD and load figures.
package stationload

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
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

// Capability is the name `/api/version` lists where this build reads load.
const Capability = "station-load"

// Load is the answer of GET /api/station/load; a figure that could not be read is left out.
type Load struct {
	CPUPercent     *float64  `json:"cpuPercent,omitempty"`
	RAMPercent     *float64  `json:"ramPercent,omitempty"`
	MemoryPressure *int      `json:"memoryPressure,omitempty"`
	SSDPercent     *float64  `json:"ssdPercent,omitempty"`
	Load           []float64 `json:"load,omitempty"`
	Cores          int       `json:"cores,omitempty"`
}

const (
	// A shorter diff is noise; the sample is kept longer so several pollers share a steady window.
	minWindow    = 2 * time.Second
	renewAfter   = 5 * time.Second
	staleAfter   = time.Minute
	purgeableFor = time.Minute
)

// Reader works out the figures from a source's readings.
type Reader struct {
	src   Source
	now   func() time.Time
	paths func() []string

	mu        sync.Mutex
	sample    CPUTicks
	sampledAt time.Time
	cpu       *float64
	// By volume, since the estimate is slow.
	purgeable map[uint64]estimate
}

type estimate struct {
	bytes uint64
	at    time.Time
}

// New takes the source, the clock, and the paths whose volumes count, asked on every read.
func New(src Source, now func() time.Time, paths func() []string) *Reader {
	return &Reader{src: src, now: now, paths: paths, purgeable: map[uint64]estimate{}}
}

// Read answers the figures as they are now.
func (r *Reader) Read() Load {
	paths := r.paths()
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	l := Load{CPUPercent: r.readCPU(now), RAMPercent: r.readRAM(), SSDPercent: r.readSSD(now, paths)}
	if level, err := r.src.MemoryPressure(); err == nil {
		l.MemoryPressure = &level
	}
	if avg, err := r.src.LoadAverages(); err == nil {
		l.Load = avg[:]
	}
	if n, err := r.src.Cores(); err == nil {
		l.Cores = n
	}
	return l
}

func (r *Reader) readCPU(now time.Time) *float64 {
	t, err := r.src.CPUTicks()
	if err != nil {
		return nil
	}
	age := now.Sub(r.sampledAt)
	if r.sampledAt.IsZero() || age > staleAfter {
		r.sample, r.sampledAt, r.cpu = t, now, nil
		return nil
	}
	if age < minWindow {
		return r.cpu
	}
	// Each difference is taken in 32 bits, so a wrapped counter still counts right.
	busy := uint64(t.User-r.sample.User) + uint64(t.System-r.sample.System)
	total := busy + uint64(t.Idle-r.sample.Idle) + uint64(t.Nice-r.sample.Nice)
	if age >= renewAfter {
		r.sample, r.sampledAt = t, now
	}
	if total == 0 {
		return nil
	}
	p := 100 * float64(busy) / float64(total)
	r.cpu = &p
	return r.cpu
}

func (r *Reader) readRAM() *float64 {
	m, err := r.src.Memory()
	if err != nil || m.Total == 0 {
		return nil
	}
	pages := float64(m.Active+m.Inactive+m.Speculative+m.Wired+m.Compressor) - float64(m.Purgeable+m.External)
	p := 100 * max(pages, 0) * float64(m.PageSize) / float64(m.Total)
	return &p
}

// readSSD answers the fullest volume holding any of the paths, else the root's.
func (r *Reader) readSSD(now time.Time, paths []string) *float64 {
	fullest := r.fullest(now, paths)
	if fullest == nil {
		fullest = r.fullest(now, []string{"/"})
	}
	return fullest
}

func (r *Reader) fullest(now time.Time, paths []string) *float64 {
	var fullest *float64
	seen := map[uint64]bool{}
	for _, path := range paths {
		v, err := r.src.Volume(path)
		if err != nil || v.Total == 0 || seen[v.FSID] {
			continue
		}
		seen[v.FSID] = true
		used := v.Total - min(v.Available, v.Total)
		if free := r.estimate(now, v.FSID, path); free <= used {
			used -= free
		}
		if p := 100 * float64(used) / float64(v.Total); fullest == nil || p > *fullest {
			fullest = &p
		}
	}
	return fullest
}

// estimate is 0 when the system gives none, which leaves statfs alone.
func (r *Reader) estimate(now time.Time, fsid uint64, path string) uint64 {
	if e, ok := r.purgeable[fsid]; ok && now.Sub(e.at) < purgeableFor {
		return e.bytes
	}
	n, err := r.src.Purgeable(path)
	if err != nil {
		n = 0
	}
	r.purgeable[fsid] = estimate{n, now}
	return n
}

// Routes registers GET /api/station/load.
func (r *Reader) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/station/load", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		if !r.src.Supported() {
			w.WriteHeader(http.StatusNotImplemented)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "this build reads no load"})
			return
		}
		_ = json.NewEncoder(w).Encode(r.Read())
	})
}

// Unsupported is the source of a build that reads no load.
func Unsupported() Source { return unsupported{} }

var errUnsupported = errors.New("this build reads no load")

type unsupported struct{}

func (unsupported) Supported() bool                  { return false }
func (unsupported) CPUTicks() (CPUTicks, error)      { return CPUTicks{}, errUnsupported }
func (unsupported) Memory() (Memory, error)          { return Memory{}, errUnsupported }
func (unsupported) MemoryPressure() (int, error)     { return 0, errUnsupported }
func (unsupported) Volume(string) (Volume, error)    { return Volume{}, errUnsupported }
func (unsupported) Purgeable(string) (uint64, error) { return 0, errUnsupported }
func (unsupported) LoadAverages() ([3]float64, error) {
	return [3]float64{}, errUnsupported
}
func (unsupported) Cores() (int, error) { return 0, errUnsupported }

// DecodeLoadAvg reads the bytes of the vm.loadavg sysctl: three uint32 averages, padding, an int64 scale.
func DecodeLoadAvg(b []byte) ([3]float64, error) {
	var out [3]float64
	if len(b) != 24 {
		return out, fmt.Errorf("vm.loadavg: %d bytes, want 24", len(b))
	}
	scale := binary.LittleEndian.Uint64(b[16:])
	if scale == 0 {
		return out, errors.New("vm.loadavg: zero scale")
	}
	for i := range out {
		out[i] = float64(binary.LittleEndian.Uint32(b[4*i:])) / float64(scale)
	}
	return out, nil
}

// vmStatisticsSize is xnu's struct vm_statistics64 up to total_uncompressed_pages_in_compressor.
const vmStatisticsSize = 152

// DecodeVMStatistics reads the bytes of xnu's struct vm_statistics64.
func DecodeVMStatistics(b []byte) (VMStats, error) {
	if len(b) < vmStatisticsSize {
		return VMStats{}, fmt.Errorf("vm_statistics64: %d bytes, want at least %d", len(b), vmStatisticsSize)
	}
	at := func(offset int) uint64 { return uint64(binary.LittleEndian.Uint32(b[offset:])) }
	return VMStats{Active: at(4), Inactive: at(8), Wired: at(12), Purgeable: at(88), Speculative: at(92), Compressor: at(128), External: at(136)}, nil
}
