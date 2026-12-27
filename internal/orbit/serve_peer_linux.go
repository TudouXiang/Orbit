package orbit

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
)

// For opt-in passwordless Serve, trust the root-run proxy on this host.
// Check the client half, not Orbit's own accepted socket. The Tailscale
// account and destination are still matched on each request by tailAccess.
func trustedServePeer(c net.Conn) bool {
	if os.Getenv("ORBIT_TAILSCALE_SSO") != "1" {
		return false
	}
	client, cok := c.RemoteAddr().(*net.TCPAddr)
	server, sok := c.LocalAddr().(*net.TCPAddr)
	if !cok || !sok || !client.IP.Equal(net.IPv4(127, 0, 0, 1)) || !client.IP.Equal(server.IP) {
		return false
	}
	table, err := os.Open("/proc/net/tcp")
	if err != nil {
		return false
	}
	defer table.Close()
	return rootLoopbackClient(table, client.Port, server.Port)
}

func rootLoopbackClient(table io.Reader, source, target int) bool {
	return loopbackPeerUID(table, source, target, "0")
}

func loopbackPeerUID(table io.Reader, source, target int, uid string) bool {
	// procfs prints the IPv4 address in native byte order and the port in hex.
	addr := binary.NativeEndian.Uint32([]byte{127, 0, 0, 1})
	local := fmt.Sprintf("%08X:%04X", addr, source)
	remote := fmt.Sprintf("%08X:%04X", addr, target)
	scan := bufio.NewScanner(table)
	for scan.Scan() {
		row := strings.Fields(scan.Text())
		if len(row) >= 10 && row[1] == local && row[2] == remote && row[3] == "01" {
			return row[7] == uid && row[9] != "0"
		}
	}
	return false
}
