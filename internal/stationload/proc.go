package stationload

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// procSource reads Linux's /proc under root; the volume reading is the caller's, since statfs differs by platform.
type procSource struct {
	root   string
	volume func(path string) (Volume, error)
}

func newProcSource(root string, volume func(string) (Volume, error)) *procSource {
	return &procSource{root: root, volume: volume}
}

func (*procSource) Supported() bool { return true }

func (p *procSource) read(name string) ([]byte, error) {
	return os.ReadFile(filepath.Join(p.root, name))
}

// CPUTicks reads the aggregate line of /proc/stat. The kernel counts 64 bits; Reader diffs 32.
func (p *procSource) CPUTicks() (CPUTicks, error) {
	b, err := p.read("stat")
	if err != nil {
		return CPUTicks{}, err
	}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) < 5 || f[0] != "cpu" {
			continue
		}
		n := make([]uint64, 9)
		for i := range n {
			if i+1 < len(f) {
				if n[i], err = strconv.ParseUint(f[i+1], 10, 64); err != nil {
					return CPUTicks{}, fmt.Errorf("/proc/stat: %w", err)
				}
			}
		}
		// user nice system idle iowait irq softirq steal: waiting is idle, interrupts and stolen time are busy.
		return CPUTicks{User: uint32(n[0]), Nice: uint32(n[1]), System: uint32(n[2] + n[5] + n[6] + n[7]), Idle: uint32(n[3] + n[4])}, nil
	}
	return CPUTicks{}, errors.New("/proc/stat: no cpu line")
}

// Memory counts what MemAvailable does not cover as active, in kilobyte "pages".
func (p *procSource) Memory() (Memory, error) {
	b, err := p.read("meminfo")
	if err != nil {
		return Memory{}, err
	}
	var total, avail uint64
	var haveTotal, haveAvail bool
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		name, rest, ok := strings.Cut(sc.Text(), ":")
		f := strings.Fields(rest)
		if !ok || len(f) == 0 {
			continue
		}
		v, err := strconv.ParseUint(f[0], 10, 64)
		if err != nil {
			continue
		}
		switch name {
		case "MemTotal":
			total, haveTotal = v, true
		case "MemAvailable":
			avail, haveAvail = v, true
		}
	}
	if !haveTotal || !haveAvail {
		return Memory{}, errors.New("/proc/meminfo: no MemTotal and MemAvailable")
	}
	return Memory{VMStats: VMStats{Active: total - min(avail, total)}, PageSize: 1024, Total: total * 1024}, nil
}

// MemoryPressure is macOS's level; Linux has none that maps onto it.
func (*procSource) MemoryPressure() (int, error) { return 0, errNoPressure }

var errNoPressure = errors.New("this platform has no memory pressure level")

func (p *procSource) Volume(path string) (Volume, error) { return p.volume(path) }

// Purgeable is 0: Linux has no purgeable space to count as free.
func (*procSource) Purgeable(string) (uint64, error) { return 0, nil }

func (p *procSource) LoadAverages() ([3]float64, error) {
	var out [3]float64
	b, err := p.read("loadavg")
	if err != nil {
		return out, err
	}
	f := strings.Fields(string(b))
	if len(f) < 3 {
		return out, errors.New("/proc/loadavg: want three averages")
	}
	for i := range out {
		if out[i], err = strconv.ParseFloat(f[i], 64); err != nil {
			return out, fmt.Errorf("/proc/loadavg: %w", err)
		}
	}
	return out, nil
}

func (p *procSource) Cores() (int, error) {
	b, err := p.read("stat")
	if err != nil {
		return 0, err
	}
	n := 0
	for _, line := range strings.Split(string(b), "\n") {
		if f, _, _ := strings.Cut(line, " "); len(f) > 3 && strings.HasPrefix(f, "cpu") && f[3] >= '0' && f[3] <= '9' {
			n++
		}
	}
	if n == 0 {
		return 0, errors.New("/proc/stat: no per-cpu lines")
	}
	return n, nil
}
