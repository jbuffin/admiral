//go:build !e2e

package main

// A release reaches another station only at its own DNS name.
func stationPeerURL() func(string) string { return nil }
