//go:build ignore

// Records the load readings of the Mac it runs on; README.md says how to run it.
package main

import (
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/unix"
)

const (
	takes         = 60
	sampleSeconds = 10
)

var vmLines = []string{
	"Pages active", "Pages inactive", "Pages speculative", "Pages wired down",
	"Pages purgeable", "File-backed pages", "Anonymous pages", "Pages occupied by compressor",
}

type recording struct {
	CPUTicks      [2][4]uint32 `json:"cpuTicks"`
	SampleSeconds int          `json:"sampleSeconds"`
	VMStatistics  string       `json:"vmStatistics64"`
	LoadAvg       string       `json:"vmLoadavg"`
	MemSize       uint64       `json:"hwMemsize"`
	NCPU          uint32       `json:"hwNcpu"`
	PageSize      int          `json:"pageSize"`
	Pressure      uint32       `json:"memorystatusVMPressureLevel"`
}

func output(name string, args ...string) string {
	b, err := exec.Command(name, args...).Output()
	if err != nil {
		panic(err)
	}
	return string(b)
}

func vmStat() map[string]float64 {
	out := output("/usr/bin/vm_stat")
	m := map[string]float64{}
	for _, name := range vmLines {
		match := regexp.MustCompile(`(?m)^` + name + `:\s+(\d+)\.$`).FindStringSubmatch(out)
		if match == nil {
			panic("vm_stat has no " + name)
		}
		m[name], _ = strconv.ParseFloat(match[1], 64)
	}
	return m
}

func main() {
	system, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		panic(err)
	}
	var hostSelf func() uint32
	var hostStatistics, hostStatistics64 func(uint32, int32, unsafe.Pointer, *uint32) int32
	purego.RegisterLibFunc(&hostSelf, system, "mach_host_self")
	purego.RegisterLibFunc(&hostStatistics, system, "host_statistics")
	purego.RegisterLibFunc(&hostStatistics64, system, "host_statistics64")
	host := hostSelf()

	ticks := func() (t [4]uint32) {
		count := uint32(len(t))
		if kr := hostStatistics(host, 3, unsafe.Pointer(&t), &count); kr != 0 || count != 4 {
			panic(fmt.Sprint("host_statistics ", kr, count))
		}
		return t
	}

	r := recording{SampleSeconds: sampleSeconds, PageSize: unix.Getpagesize()}
	r.CPUTicks[0] = ticks()
	time.Sleep(sampleSeconds * time.Second)
	r.CPUTicks[1] = ticks()

	// The take is chosen by how little vm_stat moved around it, never by how it compares with our formula.
	best := math.Inf(1)
	var before, after map[string]float64
	for range takes {
		// Back-to-back takes gave counts further from vm_stat, so takes are spaced.
		time.Sleep(2 * time.Second)
		a := vmStat()
		var raw [38]uint32
		count := uint32(len(raw))
		if kr := hostStatistics64(host, 4, unsafe.Pointer(&raw), &count); kr != 0 || count != 38 {
			panic(fmt.Sprint("host_statistics64 ", kr, count))
		}
		b := vmStat()
		drift := 0.0
		for _, name := range vmLines {
			drift = max(drift, math.Abs(a[name]-b[name]))
		}
		if drift < best {
			best, before, after = drift, a, b
			var bytes []byte
			for _, v := range raw {
				bytes = binary.LittleEndian.AppendUint32(bytes, v)
			}
			r.VMStatistics = hex.EncodeToString(bytes)
		}
	}

	var printed string
	for {
		first := output("/usr/sbin/sysctl", "vm.loadavg")
		raw, err := unix.SysctlRaw("vm.loadavg")
		if err != nil {
			panic(err)
		}
		if printed = output("/usr/sbin/sysctl", "vm.loadavg"); printed == first {
			r.LoadAvg = hex.EncodeToString(raw)
			break
		}
	}

	if r.MemSize, err = unix.SysctlUint64("hw.memsize"); err != nil {
		panic(err)
	}
	if r.NCPU, err = unix.SysctlUint32("hw.ncpu"); err != nil {
		panic(err)
	}
	if r.Pressure, err = unix.SysctlUint32("kern.memorystatus_vm_pressure_level"); err != nil {
		panic(err)
	}

	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(r); err != nil {
		panic(err)
	}

	fmt.Fprintln(os.Stderr, "vm_stat line: before the raw read / after it")
	for _, name := range vmLines {
		fmt.Fprintf(os.Stderr, "  %s: %.0f / %.0f\n", name, before[name], after[name])
	}
	fmt.Fprint(os.Stderr, strings.TrimSpace(printed)+"\n")
	fmt.Fprint(os.Stderr, output("/usr/sbin/sysctl", "hw.memsize", "hw.ncpu", "hw.pagesize", "kern.memorystatus_vm_pressure_level"))
}
