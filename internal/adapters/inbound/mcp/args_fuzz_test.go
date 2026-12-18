package mcp

import (
	"testing"
)

// FuzzOrderIDGuard: the orderId guard of the tool arguments never panics and accepts exactly the ids
// of 1 to 64 bytes (the REST adapter's guard), returning them unchanged; every other id is a tool error.
func FuzzOrderIDGuard(f *testing.F) {
	for _, s := range []string{"", "order-1", " ", "a\x00b", "é", string(make([]byte, 65)), string(make([]byte, 64))} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		id, err := orderID(s)
		if want := s != "" && len(s) <= maxOrderIDLength; (err == nil) != want {
			t.Fatalf("orderID(%q) error=%v, want accepted=%v", s, err, want)
		}
		if err == nil && string(id) != s {
			t.Fatalf("orderID(%q) changed the id to %q", s, id)
		}
	})
}
