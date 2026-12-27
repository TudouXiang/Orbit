package main

import (
	"bytes"
	"fmt"
	"maps"
	"testing"
)

func TestHostLinuxTCP(t *testing.T) {
	sockets := map[string]procListener{}
	parseTCP([]byte("0: 0100007F:1F90 00000000:0000 0A 0 0 0 0 0 111\n"+
		"1: 00000000:01BB 00000000:0000 01 0 0 0 0 0 112\n"+
		"2: 0200007F:1234 00000000:0000 0A 0 0 0 0 0 113\n"+
		"3: 00000000000000000000000000000000:0050 00000000:0000 0A 0 0 0 0 0 114"), sockets)
	if len(sockets) != 2 || sockets["socket:[111]"].port != 8080 || sockets["socket:[114]"].port != 80 {
		t.Errorf("got %v", sockets)
	}
}

func TestProcSocketSelection(t *testing.T) {
	const table = "sl local_address rem_address st tx_queue rx_queue tr tm retrnsmt uid timeout inode\n" +
		"  0:\t0100007F:0050  00000000:0000\t0A 0 0 0 0 0 42  1 0 100\n" +
		"1: 00000000:0000 00000000:0000 0A 0 0 0 0 0 43\n" +
		"2: 00000000:FE24 00000000:0000 0A 0 0 0 0 0 44\r\n" +
		"3: 0000000000000000FFFF00000100007F:20FB 00000000:0000 0A 0 0 0 0 0 45\n" +
		"4: 0100007F:FFFF 00000000:0000 0A 0 0 0 0 0\n" +
		"5: 0100007F:XXXX 00000000:0000 0A 0 0 0 0 0 47\n" +
		"6: 0100007F:1FFFF 00000000:0000 0A 0 0 0 0 0 48\n" +
		"7: 0100007F:FFFF 00000000:0000 01 0 0 0 0 0 49 0A\n" +
		"8: 0100007F 00000000:0000 0A 0 0 0 0 0 50\n" +
		"\n9: 0100007F:0001 00000000:0000 0A 0 0 0 0 0 51"
	sockets := map[string]procListener{"socket:[1]": {10, 1}}
	parseTCP([]byte(table), sockets)
	want := map[string]procListener{
		"socket:[1]": {10, 1}, "socket:[42]": {80, 3}, "socket:[44]": {65060, 2}, "socket:[45]": {8443, 3}, "socket:[51]": {1, 3},
	}
	if !maps.Equal(sockets, want) {
		t.Fatalf("parsed %v, want %v", sockets, want)
	}
}

func TestProcTCPDiscardedRows(t *testing.T) {
	// Leave "0A" in the address to exercise the state check as well as
	// the fast path for established connections without that byte pair.
	rows := bytes.Repeat([]byte("0: 0100007F:120A 00000000:0000 01 0 0 0 0 0 11\n"+
		"1: 00000000:0012 00000000:0000 06 0 0 0 0 0 12\n"), 256)
	sockets := map[string]procListener{}
	allocations := testing.AllocsPerRun(10, func() { parseTCP(rows, sockets) })
	if len(sockets) != 0 || allocations > 4 {
		t.Fatalf("discarded rows produced %d listeners and %.0f allocations", len(sockets), allocations)
	}
}

func BenchmarkProcTCP(b *testing.B) {
	for _, rows := range []int{128, 4096} {
		b.Run(fmt.Sprintf("rows-%d", rows), func(b *testing.B) {
			const listeners = 32
			var buf bytes.Buffer
			fmt.Fprintln(&buf, "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode")
			for i := 0; i < rows; i++ {
				state := "01"
				if i < listeners {
					state = "0A"
				}
				fmt.Fprintf(&buf, "%4d: 0100007F:%04X 00000000:0000 %s 00000000:00000000 00:00000000 00000000  1000  0 %d 1 0000000000000000 100 0 0 10 0\n", i, 1024+i, state, 121000+i)
			}
			table := buf.Bytes()
			b.ReportAllocs()
			for b.Loop() {
				sockets := map[string]procListener{}
				parseTCP(table, sockets)
				if len(sockets) != listeners {
					b.Fatal("lost listeners")
				}
			}
		})
	}
}
