//go:build e2e

package main

import (
	"sync/atomic"

	"github.com/jbuffin/admiral/internal/stationload"
)

// No test reads the real host.
func stationLoadSource() stationload.Source { return &fixedLoad{} }

type fixedLoad struct{ reads atomic.Uint32 }

func (*fixedLoad) Supported() bool { return true }

// A quarter busy between any two reads.
func (f *fixedLoad) CPUTicks() (stationload.CPUTicks, error) {
	n := f.reads.Add(1)
	return stationload.CPUTicks{User: 25 * n, Idle: 75 * n}, nil
}

func (*fixedLoad) Memory() (stationload.Memory, error) {
	return stationload.Memory{VMStats: stationload.VMStats{Active: 50}, PageSize: 1, Total: 100}, nil
}

func (*fixedLoad) MemoryPressure() (int, error) { return 1, nil }

func (*fixedLoad) Volume(string) (stationload.Volume, error) {
	return stationload.Volume{FSID: 1, Total: 100, Available: 60}, nil
}

func (*fixedLoad) Purgeable(string) (uint64, error)  { return 0, nil }
func (*fixedLoad) LoadAverages() ([3]float64, error) { return [3]float64{1, 1, 1}, nil }
func (*fixedLoad) Cores() (int, error)               { return 8, nil }
