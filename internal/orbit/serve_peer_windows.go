package orbit

import (
	"encoding/binary"
	"net"
	"strings"
	"syscall"
	"unsafe"
)

var serviceStatusEx = scm.NewProc("QueryServiceStatusEx")

func tailServicePID() uint32 {
	manager, _, _ := openManager.Call(0, 0, 1) // SC_MANAGER_CONNECT
	if manager == 0 {
		return 0
	}
	defer closeService.Call(manager)
	h, err := serviceHandle(manager, "Tailscale", 0)
	if err != nil {
		return 0
	}
	defer closeService.Call(h)
	var status [9]uint32 // SERVICE_STATUS_PROCESS
	var need uint32
	ok, _, _ := serviceStatusEx.Call(h, 0, uintptr(unsafe.Pointer(&status)), unsafe.Sizeof(status), uintptr(unsafe.Pointer(&need)))
	if ok == 0 || status[1] != 4 { // SERVICE_RUNNING
		return 0
	}
	return status[7]
}

// Find the client half of this particular IPv4 loopback connection.
func loopbackClientPID(table []byte, source, target int) uint32 {
	const rowSize = 24 // MIB_TCPROW_OWNER_PID
	if len(table) < 4 {
		return 0
	}
	count := int(binary.LittleEndian.Uint32(table))
	table = table[4:]
	for i := 0; i < count && len(table) >= rowSize; i++ {
		row := table[:rowSize]
		table = table[rowSize:]
		if binary.LittleEndian.Uint32(row) == 5 && // MIB_TCP_STATE_ESTAB
			int(binary.BigEndian.Uint16(row[8:])) == source && int(binary.BigEndian.Uint16(row[16:])) == target &&
			binary.BigEndian.Uint32(row[4:]) == 0x7f000001 && binary.BigEndian.Uint32(row[12:]) == 0x7f000001 {
			return binary.LittleEndian.Uint32(row[20:])
		}
	}
	return 0
}

func trustedServePeer(c net.Conn) bool {
	client, clientOK := c.RemoteAddr().(*net.TCPAddr)
	server, serverOK := c.LocalAddr().(*net.TCPAddr)
	if !clientOK || !serverOK || !client.IP.IsLoopback() || !server.IP.IsLoopback() {
		return false
	}
	table, err := tcpOwnerTable(syscall.AF_INET, 4) // TCP_TABLE_OWNER_PID_CONNECTIONS
	if err != nil {
		return false
	}
	pid := loopbackClientPID(table, client.Port, server.Port)
	service := tailServicePID()
	if pid == 0 || service == 0 {
		return false
	}
	if pid == service {
		return true
	}
	// The Windows service may supervise a second tailscaled.exe process.
	snap, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return false
	}
	defer syscall.CloseHandle(snap)
	var p syscall.ProcessEntry32
	p.Size = uint32(unsafe.Sizeof(p))
	for err := syscall.Process32First(snap, &p); err == nil; err = syscall.Process32Next(snap, &p) {
		if p.ProcessID == pid {
			return p.ParentProcessID == service && strings.EqualFold(syscall.UTF16ToString(p.ExeFile[:]), "tailscaled.exe")
		}
	}
	return false
}
