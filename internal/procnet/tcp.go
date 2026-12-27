// Package procnet parses Linux socket tables without accessing the live host.
package procnet

import (
	"bytes"
	"strconv"
)

type Listener struct {
	Port     int
	Priority int
}

// Only LISTEN rows in /proc/net/tcp{,6} can contribute a socket. Walk
// fields lazily to avoid allocating a slice for every established connection.
func procSocketFields(line []byte) (local, inode []byte) {
	column := 0
	for field := range bytes.FieldsSeq(line) {
		column++
		switch column {
		case 2:
			local = field
		case 4:
			if string(field) != "0A" {
				return nil, nil
			}
		case 10:
			return local, field
		}
	}
	return nil, nil
}

// ParseTCP adds loopback and wildcard listeners from one TCP table, keyed
// by the socket links used in /proc/<pid>/fd. IPv4 and IPv6 share the map.
func ParseTCP(table []byte, sockets map[string]Listener) {
	for line := range bytes.Lines(table) {
		if !bytes.Contains(line, []byte("0A")) {
			continue
		}
		local, inode := procSocketFields(line)
		if inode == nil {
			continue
		}
		address, rawPort, ok := bytes.Cut(local, []byte(":"))
		if !ok {
			continue
		}
		priority := 0
		switch string(address) {
		case "0100007F", "0000000000000000FFFF00000100007F":
			priority = 3
		case "00000000":
			priority = 2
		case "00000000000000000000000000000000":
			priority = 1
		default:
			continue
		}
		port, err := strconv.ParseUint(string(rawPort), 16, 16)
		if err != nil || port == 0 {
			continue
		}
		sockets["socket:["+string(inode)+"]"] = Listener{int(port), priority}
	}
}
