package proctree

import (
	"encoding/binary"
	"errors"
	"net/netip"
	"unsafe"

	"golang.org/x/sys/windows"
)

var getExtendedTCPTable = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetExtendedTcpTable")

// The TCP_TABLE_CLASS values that carry the owning process.
const (
	tableListeners   = 3
	tableConnections = 4
)

// ConnectionOwner is AcceptedOwner over the machine's own TCP table and processes.
func ConnectionOwner(port int, client netip.AddrPort, pane PaneProcess) Owner {
	// A dual-stack server's end of an IPv4 connection is in the IPv6 table.
	rows, err := tcpTable(tableConnections)
	if err != nil {
		return OwnerUnknown
	}
	return AcceptedOwner(rows, port, client, pane, parentIn(snapshot()), created)
}

// ListenerOwner judges what listens on port, IPv4 or IPv6, before anything connects.
func ListenerOwner(port int, pane PaneProcess) Owner {
	rows, err := tcpTable(tableListeners)
	if err != nil {
		return OwnerUnknown
	}
	parent := parentIn(snapshot())
	var all Owner
	for _, r := range rows {
		if int(r.Local.Port()) != port {
			continue
		}
		o := underPane(r.PID, pane, parent, created)
		if all != 0 && o != all {
			return OwnerUnknown
		}
		all = o
	}
	if all == 0 {
		return OwnerUnknown
	}
	return all
}

func parentIn(parents map[int]int) func(int) (int, bool) {
	return func(pid int) (int, bool) { n, ok := parents[pid]; return n, ok }
}

// tcpTable is the rows of one class of the IPv4 and the IPv6 table.
func tcpTable(class uintptr) ([]TCPRow, error) {
	v4, err := rawTCPTable(windows.AF_INET, class)
	if err != nil {
		return nil, err
	}
	v6, err := rawTCPTable(windows.AF_INET6, class)
	if err != nil {
		return nil, err
	}
	var rows []TCPRow
	// MIB_TCPROW_OWNER_PID: state, local address and port, remote address and port, process.
	for b := range tableRows(v4, 24) {
		rows = append(rows, TCPRow{
			Local:  addrPort(b[4:8], b[8:]),
			Remote: addrPort(b[12:16], b[16:]),
			PID:    int(binary.LittleEndian.Uint32(b[20:])),
		})
	}
	// MIB_TCP6ROW_OWNER_PID: local address, scope and port, the same for remote, state, process.
	for b := range tableRows(v6, 56) {
		rows = append(rows, TCPRow{
			Local:  addrPort(b[0:16], b[20:]),
			Remote: addrPort(b[24:40], b[44:]),
			PID:    int(binary.LittleEndian.Uint32(b[52:])),
		})
	}
	return rows, nil
}

// tableRows walks a table: a row count, then rows of size bytes.
func tableRows(table []byte, size int) func(func([]byte) bool) {
	return func(yield func([]byte) bool) {
		if len(table) < 4 {
			return
		}
		n := int(binary.LittleEndian.Uint32(table))
		for b := table[4:]; n > 0 && len(b) >= size; n, b = n-1, b[size:] {
			if !yield(b[:size]) {
				return
			}
		}
	}
}

// addrPort reads a row's address and port, both in network order.
func addrPort(addr, port []byte) netip.AddrPort {
	a, _ := netip.AddrFromSlice(addr)
	return netip.AddrPortFrom(a, binary.BigEndian.Uint16(port))
}

func rawTCPTable(family, class uintptr) ([]byte, error) {
	var size uint32
	var table []byte
	// The table can grow between the call that sizes it and the one that fills it.
	for range 8 {
		var first uintptr
		if len(table) > 0 {
			first = uintptr(unsafe.Pointer(&table[0]))
		}
		status, _, _ := getExtendedTCPTable.Call(first, uintptr(unsafe.Pointer(&size)), 0, family, class, 0)
		switch windows.Errno(status) {
		case windows.ERROR_SUCCESS:
			return table, nil
		case windows.ERROR_INSUFFICIENT_BUFFER:
			table = make([]byte, size)
		default:
			return nil, windows.Errno(status)
		}
	}
	return nil, errors.New("the TCP table kept growing")
}
