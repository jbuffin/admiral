package proctree

import (
	"encoding/binary"
	"errors"
	"net/netip"
	"unsafe"

	"golang.org/x/sys/windows"
)

var getExtendedTCPTable = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetExtendedTcpTable")

// The TCP_TABLE_CLASS values that carry the owning process; the module one also says when a connection was made.
const (
	tableListeners         = 3
	tableConnections       = 4
	tableModuleConnections = 7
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

func ownerModuleConnections() ([]TCPRow, error) {
	v4, err := rawTCPTable(windows.AF_INET, tableModuleConnections)
	if err != nil {
		return nil, err
	}
	v6, err := rawTCPTable(windows.AF_INET6, tableModuleConnections)
	if err != nil {
		return nil, err
	}
	return ownerModuleRows(v4, v6), nil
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
	for b := range tableRows(v4, 4, 24) {
		rows = append(rows, TCPRow{
			Local:  addrPort(b[4:8], b[8:]),
			Remote: addrPort(b[12:16], b[16:]),
			PID:    int(binary.LittleEndian.Uint32(b[20:])),
		})
	}
	// MIB_TCP6ROW_OWNER_PID: local address, scope and port, the same for remote, state, process.
	for b := range tableRows(v6, 4, 56) {
		rows = append(rows, TCPRow{
			Local:  addrPort(b[0:16], b[20:]),
			Remote: addrPort(b[24:40], b[44:]),
			PID:    int(binary.LittleEndian.Uint32(b[52:])),
		})
	}
	return rows, nil
}

func rawTCPTable(family, class uintptr) ([]byte, error) {
	var size uint32
	var table []byte
	// The table can grow between the call that sizes it and the one that fills it.
	for range 8 {
		status, _, _ := getExtendedTCPTable.Call(uintptr(unsafe.Pointer(unsafe.SliceData(table))), uintptr(unsafe.Pointer(&size)), 0, family, class, 0)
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
