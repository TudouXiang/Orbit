package orbit

import (
	"encoding/binary"
	"fmt"
	"net"
	"os"
	"strings"
	"testing"
)

func TestRootLoopbackClient(t *testing.T) {
	addr := binary.NativeEndian.Uint32([]byte{127, 0, 0, 1})
	row := fmt.Sprintf("  5: %08X:CAFE %08X:2634 01 00000000:00000000 00:00000000 00000000 0 0 42101 1", addr, addr)
	for _, tc := range []struct {
		name, text string
		want       bool
	}{
		{"active", "header\n" + row, true},
		{"other_uid", strings.Replace(row, " 0 0 42101", " 997 0 42101", 1), false},
		{"other_client", strings.Replace(row, ":CAFE", ":CAFF", 1), false},
		{"other_server", strings.Replace(row, ":2634", ":2635", 1), false},
		{"closed", strings.Replace(row, " 01 ", " 06 ", 1), false},
		{"no_inode", strings.Replace(row, "42101", "0", 1), false},
		{"malformed", "header\n  1: 0100007F:CAFE", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := rootLoopbackClient(strings.NewReader(tc.text), 0xcafe, 9780); got != tc.want {
				t.Fatalf("got %t want %t", got, tc.want)
			}
		})
	}
}

func TestLinuxPasswordlessServeOptIn(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	c, err := net.Dial("tcp4", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	server, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	t.Setenv("ORBIT_TAILSCALE_SSO", "")
	if trustedServePeer(server) {
		t.Fatal("passwordless mode enabled by default")
	}
	t.Setenv("ORBIT_TAILSCALE_SSO", "1")
	if trustedServePeer(server) != (os.Geteuid() == 0) {
		t.Fatal("unexpected TCP client identity")
	}
}
