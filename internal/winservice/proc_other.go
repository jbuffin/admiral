//go:build !windows

package winservice

import (
	"errors"
	"time"
)

var errNotWindows = errors.New("only Windows has this")

// System is the real process table, which only Windows uses.
type System struct{}

func (System) Supervisors(string, time.Duration) ([]Proc, error) { return nil, errNotWindows }
func (System) Servers(string, time.Duration) ([]Proc, error)     { return nil, errNotWindows }

func CurrentSID() (string, error) { return "", errNotWindows }

func Elevated() bool { return false }

func SchtasksPath() string { return "schtasks.exe" }
