//go:build !windows

package main

// Only Windows gives a program a console window.
func console() string { return "console=none" }
