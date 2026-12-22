// The computer name read from the real Windows API.
package station_test

import (
	"os"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/station"
)

func TestAWindowsPCReadsItsComputerName(t *testing.T) {
	host, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	if got, err := station.SystemLookup().ComputerName(); err != nil || !strings.EqualFold(got, host) {
		t.Errorf("ComputerName() = %q, %v, want %q", got, err, host)
	}
}
