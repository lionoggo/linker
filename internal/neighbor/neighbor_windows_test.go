package neighbor

import (
	"testing"
	"unsafe"
)

func TestNativeNeighborLayout(t *testing.T) {
	var row nativeRow
	var table nativeTable
	if unsafe.Sizeof(row) != 88 || unsafe.Offsetof(row.Index) != 28 || unsafe.Offsetof(row.LUID) != 32 || unsafe.Offsetof(row.Physical) != 40 || unsafe.Offsetof(row.State) != 76 || unsafe.Offsetof(table.Rows) != 8 {
		t.Fatal("unexpected netioapi.h native neighbor table layout")
	}
}
