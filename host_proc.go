package main

import (
	"bytes"
	"strconv"
)

type procListener struct {
	port     int
	priority int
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

func parseTCP(table []byte, sockets map[string]procListener) {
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
		sockets["socket:["+string(inode)+"]"] = procListener{int(port), priority}
	}
}
