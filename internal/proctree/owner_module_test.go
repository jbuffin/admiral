package proctree

import (
	"encoding/binary"
	"net/netip"
	"slices"
	"testing"
)

// The rows as Microsoft lays them out for 64-bit processes: MIB_TCPROW_OWNER_MODULE is 160 bytes,
// MIB_TCP6ROW_OWNER_MODULE 192, and both tables pad their count to 8 bytes.
func TestAnOwnerModuleTableSaysWhoHoldsAConnectionAndSinceWhen(t *testing.T) {
	le, be := binary.LittleEndian, binary.BigEndian
	table := func(size int, rows ...[]byte) []byte {
		b := make([]byte, 8)
		le.PutUint32(b, uint32(len(rows)))
		for _, r := range rows {
			if len(r) != size {
				t.Fatalf("row of %d bytes, want %d", len(r), size)
			}
			b = append(b, r...)
		}
		return b
	}
	v4 := func(local, remote string, pid uint32, since uint64) []byte {
		l, r, b := netip.MustParseAddrPort(local), netip.MustParseAddrPort(remote), make([]byte, 160)
		copy(b[4:], l.Addr().AsSlice())
		be.PutUint16(b[8:], l.Port())
		copy(b[12:], r.Addr().AsSlice())
		be.PutUint16(b[16:], r.Port())
		le.PutUint32(b[20:], pid)
		le.PutUint64(b[24:], since)
		return b
	}
	v6 := func(local, remote string, pid uint32, since uint64) []byte {
		l, r, b := netip.MustParseAddrPort(local), netip.MustParseAddrPort(remote), make([]byte, 192)
		copy(b, l.Addr().AsSlice())
		be.PutUint16(b[20:], l.Port())
		copy(b[24:], r.Addr().AsSlice())
		be.PutUint16(b[44:], r.Port())
		le.PutUint32(b[52:], pid)
		le.PutUint64(b[56:], since)
		return b
	}
	row := func(local, remote string, pid int, since uint64) TCPRow {
		return TCPRow{Local: netip.MustParseAddrPort(local), Remote: netip.MustParseAddrPort(remote), PID: pid, Connected: since}
	}

	got := ownerModuleRows(
		table(160, v4("127.0.0.1:50000", "127.0.0.1:7420", 11, 134000000000000001), v4("127.0.0.1:50001", "127.0.0.1:7420", 12, 134000000000000002)),
		table(192, v6("[::1]:50002", "[::1]:7420", 13, 134000000000000003), v6("[::1]:50003", "[::1]:7420", 14, 134000000000000004)),
	)
	want := []TCPRow{
		row("127.0.0.1:50000", "127.0.0.1:7420", 11, 134000000000000001),
		row("127.0.0.1:50001", "127.0.0.1:7420", 12, 134000000000000002),
		row("[::1]:50002", "[::1]:7420", 13, 134000000000000003),
		row("[::1]:50003", "[::1]:7420", 14, 134000000000000004),
	}
	if !slices.Equal(got, want) {
		t.Errorf("rows\n%v\nwant\n%v", got, want)
	}
}

// A process id is reused once its process exits, so a process made after the connection is not the one that made it.
func TestOnlyAProcessAsOldAsTheConnectionCouldHaveMadeIt(t *testing.T) {
	for _, c := range []struct {
		name            string
		made, connected uint64
		could, known    bool
	}{
		{"made before it", 100, 200, true, true},
		{"made with it", 200, 200, true, true},
		{"made after it", 201, 200, false, true},
		{"no creation time for the process", 0, 200, false, false},
		{"no creation time for the connection", 100, 0, false, false},
	} {
		if could, known := couldHaveConnected(c.made, c.connected); could != c.could || known != c.known {
			t.Errorf("%s: could %v, known %v, want %v, %v", c.name, could, known, c.could, c.known)
		}
	}
}
