package stationload

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The calls x/sys has no wrapper for.
var (
	kernel32                         = windows.NewLazySystemDLL("kernel32.dll")
	getSystemTimes                   = kernel32.NewProc("GetSystemTimes")
	globalMemoryStatusEx             = kernel32.NewProc("GlobalMemoryStatusEx")
	createMemoryResourceNotification = kernel32.NewProc("CreateMemoryResourceNotification")
	queryMemoryResourceNotification  = kernel32.NewProc("QueryMemoryResourceNotification")
)

// Host is this machine's source, read through Win32.
func Host() Source {
	return newWin32Source(win32Calls{
		systemTimes: systemTimes, memoryStatus: memoryStatus, lowMemory: lowMemory,
		diskSpace: diskSpace, volumeSerial: volumeSerial, cores: cores,
	})
}

func systemTimes() (idle, kernel, user uint64, err error) {
	var i, k, u windows.Filetime
	if ok, _, callErr := getSystemTimes.Call(uintptr(unsafe.Pointer(&i)), uintptr(unsafe.Pointer(&k)), uintptr(unsafe.Pointer(&u))); ok == 0 {
		return 0, 0, 0, fmt.Errorf("GetSystemTimes: %w", callErr)
	}
	// Not Filetime.Nanoseconds, which counts from 1970: these are durations.
	units := func(f windows.Filetime) uint64 { return uint64(f.HighDateTime)<<32 | uint64(f.LowDateTime) }
	return units(i), units(k), units(u), nil
}

// memoryStatusEx is Win32's MEMORYSTATUSEX.
type memoryStatusEx struct {
	length, memoryLoad                                                                                   uint32
	totalPhys, availPhys, totalPageFile, availPageFile, totalVirtual, availVirtual, availExtendedVirtual uint64
}

func memoryStatus() (total, available uint64, err error) {
	m := memoryStatusEx{length: uint32(unsafe.Sizeof(memoryStatusEx{}))}
	if ok, _, callErr := globalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&m))); ok == 0 {
		return 0, 0, fmt.Errorf("GlobalMemoryStatusEx: %w", callErr)
	}
	return m.totalPhys, m.availPhys, nil
}

// Made once and kept: every call opens another handle.
var lowMemoryNotification = sync.OnceValues(func() (uintptr, error) {
	const lowMemoryResourceNotification = 0
	h, _, callErr := createMemoryResourceNotification.Call(lowMemoryResourceNotification)
	if h == 0 {
		return 0, fmt.Errorf("CreateMemoryResourceNotification: %w", callErr)
	}
	return h, nil
})

func lowMemory() (bool, error) {
	h, err := lowMemoryNotification()
	if err != nil {
		return false, err
	}
	var state int32
	if ok, _, callErr := queryMemoryResourceNotification.Call(h, uintptr(unsafe.Pointer(&state))); ok == 0 {
		return false, fmt.Errorf("QueryMemoryResourceNotification: %w", callErr)
	}
	return state != 0, nil
}

func diskSpace(path string) (total, available uint64, err error) {
	// A UNC folder is refused without the trailing backslash, and a local one takes it too.
	if !strings.HasSuffix(path, `\`) {
		path += `\`
	}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, 0, err
	}
	// The bytes available to this user, which a quota makes fewer than the volume's free ones.
	if err := windows.GetDiskFreeSpaceEx(p, &available, &total, nil); err != nil {
		return 0, 0, fmt.Errorf("GetDiskFreeSpaceEx: %w", err)
	}
	return total, available, nil
}

// volumeSerial asks the root of the volume holding path, the only place GetVolumeInformation answers.
func volumeSerial(path string) (uint32, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	root := make([]uint16, windows.MAX_LONG_PATH)
	if err := windows.GetVolumePathName(p, &root[0], uint32(len(root))); err != nil {
		return 0, fmt.Errorf("GetVolumePathName: %w", err)
	}
	var serial uint32
	if err := windows.GetVolumeInformation(&root[0], nil, 0, &serial, nil, nil, nil, 0); err != nil {
		return 0, fmt.Errorf("GetVolumeInformation: %w", err)
	}
	return serial, nil
}

func cores() (int, error) {
	// Not runtime.NumCPU, which counts only the processors Admiral may run on.
	n := windows.GetActiveProcessorCount(windows.ALL_PROCESSOR_GROUPS)
	if n == 0 {
		return 0, errors.New("GetActiveProcessorCount answered none")
	}
	return int(n), nil
}
