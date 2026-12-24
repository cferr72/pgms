package query

import "testing"

func TestBuiltinTypeName(t *testing.T) {
	for oid, want := range map[uint32]string{23: "int4", 1007: "_int4", 1266: "timetz", oidMoney: "money", 2205: "regclass",
		2278: "void", 3615: "tsquery", 16384: "", 0: ""} {
		if got := BuiltinTypeName(oid); got != want {
			t.Errorf("BuiltinTypeName(%d) = %q, want %q", oid, got, want)
		}
	}
	for oid := range moreBuiltinTypes {
		if ty, ok := builtinTypes.TypeForOID(oid); ok {
			t.Errorf("%d is pgx's own %s: delete it", oid, ty.Name)
		}
	}
}
