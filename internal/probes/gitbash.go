package probes

import (
	"runtime"

	"github.com/jbuffin/admiral/internal/config"
)

// hostGOOS is a seam for the test.
var hostGOOS = runtime.GOOS

// gitBashEnv is what a Claude probe on Windows adds to its environment; the error is why it cannot run.
func gitBashEnv(h config.Harness) ([]string, error) {
	bash, err := h.GitBash(hostGOOS, nil)
	if err != nil || bash == "" {
		return nil, err
	}
	return []string{config.GitBashEnv + "=" + bash}, nil
}
