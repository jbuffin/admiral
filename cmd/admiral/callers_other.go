//go:build !windows

package main

import "net/http"

// checkLocalCallers does nothing: off Windows a local request needs nothing.
func checkLocalCallers(*http.Server) {}
