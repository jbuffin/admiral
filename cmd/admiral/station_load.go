//go:build !e2e

package main

import "github.com/jbuffin/admiral/internal/stationload"

func stationLoadSource() stationload.Source { return stationload.Host() }
