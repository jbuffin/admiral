//go:build linux

package stationload

import "testing"

// The real /proc, so a Host that fell back to Unsupported would turn the station-load capability off unseen.
func TestTheLinuxHostReadsCoresAndLoadFromTheRealProc(t *testing.T) {
	h := Host()
	if !h.Supported() {
		t.Fatal("Host().Supported() = false on Linux")
	}
	if cores, err := h.Cores(); err != nil || cores < 1 {
		t.Errorf("Cores() = %d, %v, want at least one core", cores, err)
	}
	if avg, err := h.LoadAverages(); err != nil || avg[0] < 0 {
		t.Errorf("LoadAverages() = %v, %v, want a load", avg, err)
	}
	if _, err := h.CPUTicks(); err != nil {
		t.Errorf("CPUTicks() = %v", err)
	}
	if m, err := h.Memory(); err != nil || m.Total == 0 {
		t.Errorf("Memory() = %+v, %v, want a total", m, err)
	}
}
