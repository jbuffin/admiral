package stationload

import (
	"encoding/binary"
	"errors"
	"fmt"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/unix"
)

// Flavors and the CPU count from xnu's mach/host_info.h.
const (
	hostCPULoadInfo      = 3
	hostCPULoadInfoCount = 4
	hostVMInfo64         = 4
)

type mac struct{}

// Host is this machine's source.
func Host() Source { return mac{} }

func (mac) Supported() bool { return true }

type machCalls struct {
	host             uint32
	hostStatistics   func(host uint32, flavor int32, info unsafe.Pointer, count *uint32) int32
	hostStatistics64 func(host uint32, flavor int32, info unsafe.Pointer, count *uint32) int32
}

type diskCalls struct {
	urlFromPath      func(alloc uintptr, path *byte, length int, isDirectory bool) uintptr
	recoveryEstimate func(url uintptr) uint64
	release          func(ref uintptr)
}

// RegisterLibFunc panics on a missing symbol; that is a missing figure, not a crash.
func recoverMissing(err *error) {
	if p := recover(); p != nil {
		*err = fmt.Errorf("system libraries: %v", p)
	}
}

func open(path string) uintptr {
	h, err := purego.Dlopen(path, purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		panic(err)
	}
	return h
}

// Loaded without cgo, and once: mach_host_self takes a port right on every call.
var loadMach = sync.OnceValues(func() (c machCalls, err error) {
	defer recoverMissing(&err)
	system := open("/usr/lib/libSystem.B.dylib")
	var hostSelf func() uint32
	purego.RegisterLibFunc(&hostSelf, system, "mach_host_self")
	purego.RegisterLibFunc(&c.hostStatistics, system, "host_statistics")
	purego.RegisterLibFunc(&c.hostStatistics64, system, "host_statistics64")
	c.host = hostSelf()
	return c, nil
})

// Apart from loadMach, so a missing disk symbol costs only the purgeable estimate.
var loadDisk = sync.OnceValues(func() (c diskCalls, err error) {
	defer recoverMissing(&err)
	foundation := open("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation")
	services := open("/System/Library/Frameworks/CoreServices.framework/CoreServices")
	purego.RegisterLibFunc(&c.urlFromPath, foundation, "CFURLCreateFromFileSystemRepresentation")
	purego.RegisterLibFunc(&c.release, foundation, "CFRelease")
	purego.RegisterLibFunc(&c.recoveryEstimate, services, "CSDiskSpaceGetRecoveryEstimate")
	return c, nil
})

func (mac) CPUTicks() (CPUTicks, error) {
	l, err := loadMach()
	if err != nil {
		return CPUTicks{}, err
	}
	var ticks [hostCPULoadInfoCount]uint32
	count := uint32(hostCPULoadInfoCount)
	if kr := l.hostStatistics(l.host, hostCPULoadInfo, unsafe.Pointer(&ticks), &count); kr != 0 || count != hostCPULoadInfoCount {
		return CPUTicks{}, fmt.Errorf("host_statistics: kern_return %d, count %d", kr, count)
	}
	return CPUTicks{User: ticks[0], System: ticks[1], Idle: ticks[2], Nice: ticks[3]}, nil
}

func (mac) Memory() (Memory, error) {
	l, err := loadMach()
	if err != nil {
		return Memory{}, err
	}
	var raw [vmStatisticsSize / 4]uint32
	count := uint32(len(raw))
	if kr := l.hostStatistics64(l.host, hostVMInfo64, unsafe.Pointer(&raw), &count); kr != 0 || int(count) > len(raw) {
		return Memory{}, fmt.Errorf("host_statistics64: kern_return %d, count %d", kr, count)
	}
	b := make([]byte, 0, vmStatisticsSize)
	for _, v := range raw[:count] {
		b = binary.LittleEndian.AppendUint32(b, v)
	}
	stats, err := DecodeVMStatistics(b)
	if err != nil {
		return Memory{}, err
	}
	total, err := unix.SysctlUint64("hw.memsize")
	if err != nil {
		return Memory{}, fmt.Errorf("hw.memsize: %w", err)
	}
	return Memory{VMStats: stats, PageSize: uint64(unix.Getpagesize()), Total: total}, nil
}

func (mac) MemoryPressure() (int, error) {
	n, err := unix.SysctlUint32("kern.memorystatus_vm_pressure_level")
	return int(n), err
}

func (mac) Volume(path string) (Volume, error) {
	var s unix.Statfs_t
	if err := unix.Statfs(path, &s); err != nil {
		return Volume{}, err
	}
	size := uint64(s.Bsize)
	return Volume{
		FSID:  uint64(uint32(s.Fsid.Val[0])) | uint64(uint32(s.Fsid.Val[1]))<<32,
		Total: s.Blocks * size, Available: s.Bavail * size,
	}, nil
}

func (mac) Purgeable(path string) (uint64, error) {
	l, err := loadDisk()
	if err != nil {
		return 0, err
	}
	p, err := unix.ByteSliceFromString(path)
	if err != nil {
		return 0, err
	}
	url := l.urlFromPath(0, &p[0], len(p)-1, true)
	if url == 0 {
		return 0, errors.New("no file URL for the path")
	}
	defer l.release(url)
	return l.recoveryEstimate(url), nil
}

func (mac) LoadAverages() ([3]float64, error) {
	b, err := unix.SysctlRaw("vm.loadavg")
	if err != nil {
		return [3]float64{}, err
	}
	return DecodeLoadAvg(b)
}

func (mac) Cores() (int, error) {
	n, err := unix.SysctlUint32("hw.ncpu")
	return int(n), err
}
