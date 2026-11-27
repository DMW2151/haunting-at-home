package tuplespace

import "testing"

func BenchmarkAllows(b *testing.B) {
	guest := Caller{Name: "guest-1", Role: example().Roles["guest"]}
	q := tmpl("assign", "archive", num, "guest-1")
	for b.Loop() {
		if !guest.Allows(OpTake, q) {
			b.Fatal("denied")
		}
	}
}
