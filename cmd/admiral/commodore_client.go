//go:build !e2e

package main

// commodoreSeam is GitHub and on; only the e2e build reads a test server.
func commodoreSeam() (baseURL string, on bool) { return "", true }
