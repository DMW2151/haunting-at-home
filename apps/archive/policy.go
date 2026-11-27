package main

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/dmw2151/haunting-at-home/tuplespace"
)

// newPolicy returns the archive's policy. A guest may read anything. A
// guest may join, take and answer only under its own name, which comes
// from its token or its session. The coordinator Role belongs to an
// operator and may do anything.
func newPolicy() *tuplespace.Policy {
	num, w := tuplespace.Formal{Type: "number"}, tuplespace.Any
	return tuplespace.NewPolicy(
		&tuplespace.Role{
			Name:  "guest",
			Rate:  20,
			Lease: time.Minute,
			Bytes: 4096,
			Clauses: []tuplespace.Clause{
				tuplespace.Allow(tuplespace.OpOut, "worker", w, tuplespace.Me),
				tuplespace.Allow(tuplespace.OpOut, "answer", w, num, tuplespace.Me, w),
				tuplespace.Allow(tuplespace.OpTake, "assign", w, num, tuplespace.Me),
				tuplespace.Allow(tuplespace.OpRd),
			},
		},
		&tuplespace.Role{
			Name:    "coordinator",
			Rate:    1000,
			Lease:   time.Hour,
			Clauses: []tuplespace.Clause{tuplespace.Allow(tuplespace.OpAny)},
		},
	)
}

// grant grants l the tokens in the file at path. Each line holds a
// token's SHA-256 in hex, the name the token gives and its role.
func grant(l *tuplespace.Policy, path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	for i, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		if len(f) != 3 {
			return fmt.Errorf("%s:%d: want <sha-256> <name> <role>", path, i+1)
		}
		if err := l.Grant(f[0], f[1], f[2]); err != nil {
			return fmt.Errorf("%s:%d: %w", path, i+1, err)
		}
	}
	return nil
}
