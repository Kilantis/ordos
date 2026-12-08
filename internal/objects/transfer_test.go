package objects

import (
	"strings"
	"testing"
)

func TestTransferGroupValidation(t *testing.T) {
	valid := TransferGroup{ID: strings.Repeat("a", 32), Operation: "sync", Root: "run/docs/"}
	if !valid.Valid() || !(TransferGroup{}).Valid() {
		t.Fatal("valid group rejected")
	}
	for _, change := range []func(*TransferGroup){
		func(g *TransferGroup) { g.ID = "" },
		func(g *TransferGroup) { g.ID = strings.Repeat("z", 32) },
		func(g *TransferGroup) { g.Operation = "delete" },
		func(g *TransferGroup) { g.Root = strings.Repeat("x", 2049) },
	} {
		group := valid
		change(&group)
		if group.Valid() {
			t.Fatalf("accepted invalid group: %+v", group)
		}
	}
}
