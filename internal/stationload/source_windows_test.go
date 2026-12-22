// The figures read from the real Windows API.
package stationload

import "testing"

// A Host that fell back to Unsupported would turn the station-load capability off unseen.
func TestTheWindowsHostReadsItsFiguresFromWin32(t *testing.T) {
	h := Host()
	if !h.Supported() {
		t.Fatal("Host().Supported() = false on Windows")
	}
	if cores, err := h.Cores(); err != nil || cores < 1 {
		t.Errorf("Cores() = %d, %v, want at least one core", cores, err)
	}
	if ticks, err := h.CPUTicks(); err != nil || ticks == (CPUTicks{}) {
		t.Errorf("CPUTicks() = %+v, %v, want counters", ticks, err)
	}
	if m, err := h.Memory(); err != nil || m.Total == 0 {
		t.Errorf("Memory() = %+v, %v, want a total", m, err)
	}
	// MemoryPressure errs without a signal too, so a broken binding shows only here.
	if _, err := lowMemory(); err != nil {
		t.Errorf("lowMemory() = %v, want the notification read", err)
	}
	if v, err := h.Volume(t.TempDir()); err != nil || v.Total == 0 || v.FSID == 0 {
		t.Errorf("Volume() = %+v, %v, want a total and the volume's serial number", v, err)
	}
	if avg, err := h.LoadAverages(); err == nil {
		t.Errorf("LoadAverages() = %v, want none on Windows", avg)
	}
}
