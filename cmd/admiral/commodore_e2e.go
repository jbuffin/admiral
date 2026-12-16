//go:build e2e

package main

import "os"

// commodoreSeam points the latest-version check at a test server, and leaves it off without one.
func commodoreSeam() (baseURL string, on bool) {
	baseURL = os.Getenv("ADMIRAL_COMMODORE_TEST_URL")
	return baseURL, baseURL != ""
}
