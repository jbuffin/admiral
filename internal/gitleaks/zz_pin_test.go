package gitleaks_test

import (
	"os"
	"testing"

	"github.com/jbuffin/admiral/internal/computer"
)

func TestMain(m *testing.M) {
	computer.SetGOOS("darwin")
	os.Exit(m.Run())
}
