package stationload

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

func newWin32Source(win32Calls) Source { return unsupported{} }
