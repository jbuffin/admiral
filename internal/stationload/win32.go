package stationload

import (
	"errors"
	"sync"
)

// win32Calls are the Win32 readings, passed in so the rules on them are tested on every platform.
type win32Calls struct {
	// systemTimes is GetSystemTimes: 100 ns units summed over all cores, with idle time inside kernel time.
	systemTimes  func() (idle, kernel, user uint64, err error)
	memoryStatus func() (total, available uint64, err error)
	// lowMemory says whether the low-memory resource notification is signaled.
	lowMemory    func() (bool, error)
	diskSpace    func(path string) (total, available uint64, err error)
	volumeSerial func(path string) (uint32, error)
	cores        func() (int, error)
}

type win32Source struct {
	calls win32Calls

	mu sync.Mutex
	// busyKernel is the most kernel time less idle time read so far.
	busyKernel uint64
}

func newWin32Source(calls win32Calls) Source { return &win32Source{calls: calls} }

func (*win32Source) Supported() bool { return true }

func (w *win32Source) CPUTicks() (CPUTicks, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	idle, kernel, user, err := w.calls.systemTimes()
	if err != nil {
		return CPUTicks{}, err
	}
	// Idle can outrun kernel time, and Reader's unsigned difference reads any step back as fully busy.
	if kernel > idle {
		w.busyKernel = max(w.busyKernel, kernel-idle)
	}
	// In 100 ns units, 32 bits wrap within seconds on a many-core PC; in milliseconds they last days.
	ms := func(t uint64) uint32 { return uint32(t / 10_000) }
	return CPUTicks{User: ms(user), System: ms(w.busyKernel), Idle: ms(idle)}, nil
}

// Memory counts what is not available as active, in byte "pages".
func (w *win32Source) Memory() (Memory, error) {
	total, available, err := w.calls.memoryStatus()
	if err != nil {
		return Memory{}, err
	}
	return Memory{VMStats: VMStats{Active: total - min(available, total)}, PageSize: 1, Total: total}, nil
}

var errNoLowMemory = errors.New("Windows signals no low memory")

// MemoryPressure answers only on the signal, since any level sent would replace the page's own colors.
func (w *win32Source) MemoryPressure() (int, error) {
	low, err := w.calls.lowMemory()
	if err != nil {
		return 0, err
	}
	if !low {
		return 0, errNoLowMemory
	}
	return 4, nil
}

func (w *win32Source) Volume(path string) (Volume, error) {
	// The reader's fallback, which on Windows is whichever drive is current.
	if path == "/" {
		return Volume{}, errors.New("Windows has no root volume")
	}
	serial, err := w.calls.volumeSerial(path)
	if err != nil {
		return Volume{}, err
	}
	total, available, err := w.calls.diskSpace(path)
	if err != nil {
		return Volume{}, err
	}
	return Volume{FSID: uint64(serial), Total: total, Available: available}, nil
}

func (*win32Source) Purgeable(string) (uint64, error) { return 0, nil }

func (*win32Source) LoadAverages() ([3]float64, error) {
	return [3]float64{}, errors.New("Windows has no load averages")
}

func (w *win32Source) Cores() (int, error) { return w.calls.cores() }
