package main

import (
	"errors"

	"golang.org/x/sys/windows/registry"

	"github.com/jbuffin/admiral/internal/config"
)

const (
	devModeKey   = `SOFTWARE\Microsoft\Windows\CurrentVersion\AppModelUnlock`
	devModeValue = "AllowDevelopmentWithoutDevLicense"
)

func developerModeCheck() config.DeveloperMode { return developerMode }

// developerMode only ever reads the setting; a machine that never turned it on has no key or value.
func developerMode() (bool, error) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, devModeKey, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer k.Close()
	v, _, err := k.GetIntegerValue(devModeValue)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	return v == 1, err
}
