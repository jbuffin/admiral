//go:build !windows

package main

import "github.com/jbuffin/admiral/internal/config"

// developerModeCheck is nil: only Windows gates a symlink behind a setting.
func developerModeCheck() config.DeveloperMode { return nil }
