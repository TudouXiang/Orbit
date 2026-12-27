package orbit

import (
	"testing"
	"unsafe"
)

func TestNetworkMIBLayout(t *testing.T) {
	var row netIfRow
	if unsafe.Sizeof(row) != 1352 || unsafe.Offsetof(row.In) != 1208 || unsafe.Offsetof(row.Out) != 1280 {
		t.Fatal("MIB_IF_ROW2 ABI mismatch")
	}
}
