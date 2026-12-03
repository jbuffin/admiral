//go:build e2e

package main

import (
	"os"
	"strings"
)

// ADMIRAL_STATION_TEST_PEERS (<dns name>=<base URL>,…) stands in for MagicDNS. A release is built without this file.
func stationPeerURL() func(string) string {
	peers := map[string]string{}
	for _, pair := range strings.Split(os.Getenv("ADMIRAL_STATION_TEST_PEERS"), ",") {
		if dns, url, ok := strings.Cut(pair, "="); ok {
			peers[dns] = url
		}
	}
	return func(dns string) string {
		if url, ok := peers[dns]; ok {
			return url
		}
		return "https://" + dns
	}
}
