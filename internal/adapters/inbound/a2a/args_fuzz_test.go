package a2a

import (
	"encoding/json"
	"strings"
	"testing"
)

// FuzzOrderIDArgs: the {orderId} argument decoder never panics on any bytes. An accepted id is one
// the REST adapter would also accept (non-blank, no NUL, at most 64 bytes) and a refusal carries no id
// and names the status the problem document announces (bad argument, or not found for an over-long id).
func FuzzOrderIDArgs(f *testing.F) {
	for _, s := range []string{``, `{}`, `{"orderId":"order-1"}`, `{"orderId":"  "}`, `{"orderId":"a\u0000b"}`, `{"orderId":"` + strings.Repeat("x", 65) + `"}`, `{"orderId":"` + strings.Repeat("x", 64) + `"}`,
		`{"orderId":"o","extra":1}`, `{"orderId":1}`, `[]`, `{"orderId":"o"} {}`, `{"orderId":"o"}}`} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		id, p := orderID(json.RawMessage(raw))
		checkOrderIDUsable(t, raw, p)
		if p != nil {
			if id != "" || (p.Status != 400 && p.Status != 404 && p.Status != 422) {
				t.Fatalf("refused %q with id %q and status %d", raw, id, p.Status)
			}
			return
		}
		if strings.TrimSpace(string(id)) == "" || strings.ContainsRune(string(id), 0) || len(id) > maxOrderIDLength {
			t.Fatalf("accepted %q as the id %q", raw, id)
		}
	})
}

// checkOrderIDUsable: a document that is exactly {"orderId": <string>} is accepted exactly when the id is usable.
func checkOrderIDUsable(t *testing.T, raw []byte, p *problem) {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil || len(doc) != 1 {
		return
	}
	s, ok := doc["orderId"].(string)
	if !ok {
		return
	}
	if usable := strings.TrimSpace(s) != "" && !strings.ContainsRune(s, 0) && len(s) <= maxOrderIDLength; usable != (p == nil) {
		t.Fatalf("%q: usable=%v but the decoder answered %v", raw, usable, p)
	}
}
