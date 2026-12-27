package orbit

import (
	"strings"
	"syscall"
	"unsafe"
)

// Native IP Helper layout. Keep the padding before the 64-bit counters even
// on 32-bit Windows, where Go's default uint64 alignment is only four bytes.
type netIfRow struct {
	LUID                                                  uint64
	Index                                                 uint32
	GUID                                                  [16]byte
	Alias, Description                                    [257]uint16
	AddressLength                                         uint32
	Addresses                                             [64]byte
	MTU, Kind, Tunnel, Media, Physical, Access, Direction uint32
	Flags                                                 uint8
	_                                                     [3]byte
	Operational, Admin, Link                              uint32
	NetworkGUID                                           [16]byte
	Connection                                            uint32
	_                                                     [4]byte
	TransmitSpeed, ReceiveSpeed                           uint64
	In                                                    [9]uint64
	Out                                                   [9]uint64
}

var (
	netIfDLL   = syscall.NewLazyDLL("iphlpapi.dll")
	netIfTable = netIfDLL.NewProc("GetIfTable2")
	netIfFree  = netIfDLL.NewProc("FreeMibTable")
)

func readNetCounters() ([]netCounter, error) {
	var table *struct {
		Count uint32
		_     uint32
		First netIfRow
	}
	if code, _, _ := netIfTable.Call(uintptr(unsafe.Pointer(&table))); code != 0 {
		return nil, syscall.Errno(code)
	}
	defer netIfFree.Call(uintptr(unsafe.Pointer(table)))
	out := make([]netCounter, 0, table.Count)
	rows := unsafe.Slice(&table.First, table.Count)
	for i := range rows {
		row := &rows[i]
		if row.Kind == 24 || row.Flags&2 != 0 {
			continue
		} // loopback or filter
		name := syscall.UTF16ToString(row.Alias[:])
		desc := syscall.UTF16ToString(row.Description[:])
		kind := "其他"
		switch {
		case strings.Contains(strings.ToLower(name+" "+desc), "tailscale"):
			kind = "Tailscale"
		case row.Kind == 71 || row.Physical == 9:
			kind = "Wi-Fi"
		case row.Kind == 6 && row.Flags&1 != 0:
			kind = "有线"
		case row.Flags&1 == 0:
			kind = "虚拟"
		}
		out = append(out, netCounter{Name: name, Kind: kind, Up: row.Operational == 1, RX: row.In[0], TX: row.Out[0]})
	}
	return out, nil
}
