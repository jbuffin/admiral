package proctree

import (
	"encoding/binary"
	"net/netip"
	"unsafe"
)

// MIB_TCPROW_OWNER_MODULE and MIB_TCP6ROW_OWNER_MODULE. Their 8-byte fields pad both tables' row count to 8 bytes.
type moduleRow4 struct {
	State, LocalAddr, LocalPort, RemoteAddr, RemotePort, PID uint32
	Created                                                  int64
	Modules                                                  [16]uint64 // TCPIP_OWNING_MODULE_SIZE
}

type moduleRow6 struct {
	LocalAddr               [16]byte
	LocalScope, LocalPort   uint32
	RemoteAddr              [16]byte
	RemoteScope, RemotePort uint32
	State, PID              uint32
	Created                 int64
	Modules                 [16]uint64
}

// ownerModuleRows is the rows of the IPv4 and the IPv6 owner-module table, each with when its connection was made.
func ownerModuleRows(v4, v6 []byte) []TCPRow {
	var r4 moduleRow4
	var r6 moduleRow6
	first4 := unsafe.Offsetof(struct {
		n    uint32
		rows [1]moduleRow4
	}{}.rows)
	first6 := unsafe.Offsetof(struct {
		n    uint32
		rows [1]moduleRow6
	}{}.rows)
	var rows []TCPRow
	for b := range tableRows(v4, int(first4), int(unsafe.Sizeof(r4))) {
		rows = append(rows, TCPRow{
			Local:     addrPort(b[unsafe.Offsetof(r4.LocalAddr):][:4], b[unsafe.Offsetof(r4.LocalPort):]),
			Remote:    addrPort(b[unsafe.Offsetof(r4.RemoteAddr):][:4], b[unsafe.Offsetof(r4.RemotePort):]),
			PID:       int(binary.LittleEndian.Uint32(b[unsafe.Offsetof(r4.PID):])),
			Connected: binary.LittleEndian.Uint64(b[unsafe.Offsetof(r4.Created):]),
		})
	}
	for b := range tableRows(v6, int(first6), int(unsafe.Sizeof(r6))) {
		rows = append(rows, TCPRow{
			Local:     addrPort(b[unsafe.Offsetof(r6.LocalAddr):][:16], b[unsafe.Offsetof(r6.LocalPort):]),
			Remote:    addrPort(b[unsafe.Offsetof(r6.RemoteAddr):][:16], b[unsafe.Offsetof(r6.RemotePort):]),
			PID:       int(binary.LittleEndian.Uint32(b[unsafe.Offsetof(r6.PID):])),
			Connected: binary.LittleEndian.Uint64(b[unsafe.Offsetof(r6.Created):]),
		})
	}
	return rows
}

// tableRows walks a table: a row count, then from byte first rows of size bytes.
func tableRows(table []byte, first, size int) func(func([]byte) bool) {
	return func(yield func([]byte) bool) {
		if len(table) < first {
			return
		}
		n := int(binary.LittleEndian.Uint32(table))
		for b := table[first:]; n > 0 && len(b) >= size; n, b = n-1, b[size:] {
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
