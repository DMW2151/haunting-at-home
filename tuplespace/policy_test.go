package tuplespace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"pgregory.net/rapid"
)

var (
	num   = Formal{Type: "number"}
	names = rapid.SampledFrom([]string{"ann", "bob"})
)

// A guestCase is a call that the guest's policy allows or refuses.
type guestCase struct {
	op    Op
	tmpl  Template
	allow bool
}

func tmpl(tag string, fields ...any) Template {
	return Template{Tag: tag, Fields: fields}
}

// example is a guest that may join the archive's job only as itself, and
// an admin with the default limits.
func example() *Policy {
	return NewPolicy(
		&Role{Name: "guest", Rate: 5, Lease: 2 * time.Minute, Bytes: 4096, Clauses: []Clause{
			Deny(OpRd, "answer", Any, Any, Any, Any),
			Allow(OpOut, "worker", "archive", Me),
			Allow(OpOut, "answer", "archive", num, Me, Any),
			Allow(OpTake, "assign", "archive", num, Me),
			Allow(OpRd, "task", "archive", num, Any),
			Allow(OpRd, "done", "archive"),
		}},
		&Role{Name: "admin", Clauses: []Clause{Allow(OpAny)}},
	)
}

// TestPolicy checks a policy's decisions for a guest, a granted token's caller,
// the default limits, and grants that cannot be.
func TestPolicy(t *testing.T) {
	l := example()
	guest := Caller{Name: "guest-1", Role: l.Roles["guest"]}
	for _, tc := range []guestCase{
		{OpOut, tmpl("worker", "archive", "guest-1"), true},
		{OpOut, tmpl("worker", "archive", "guest-2"), false},
		{OpTake, tmpl("assign", "archive", Any, "guest-1"), false}, // Not only numbers.
		{OpTake, tmpl("assign", "archive", num, "guest-1"), true},
		{OpTake, tmpl("assign", "archive", 3, Any), false},
		{OpRd, tmpl("answer", "archive", 3, "guest-1", Any), false},
		{OpIn, tmpl("task", "archive", 3, Any), false},
		{OpRd, tmpl("task", "archive", 3, Any), true},
	} {
		if got := guest.Allows(tc.op, tc.tmpl); got != tc.allow {
			t.Errorf("guest-1 %s %v = %v, want %v", tc.op, tc.tmpl, got, tc.allow)
		}
	}
	sum := sha256.Sum256([]byte("test"))
	if err := l.Grant(hex.EncodeToString(sum[:]), "ops", "admin"); err != nil {
		t.Fatal(err)
	}
	ctx, err := l.Admit(context.Background(), "test", "")
	c, _ := CallerOf(ctx)
	admin := l.Roles["admin"]
	if err != nil || c.Name != "ops" || c.Role != admin {
		t.Errorf("the token's caller = %+v, %v; want ops, an admin", c, err)
	}
	if g := l.Roles["guest"]; g.Burst != 10 || admin.Rate != 10 || admin.Burst != 20 ||
		admin.Lease != time.Minute || admin.Bytes != 64<<10 {
		t.Errorf("limits: guest %+v, admin %+v; want the defaults where zero", g, admin)
	}
	if l.Grant("abc", "ops", "admin") == nil ||
		l.Grant(hex.EncodeToString(sum[:]), "x", "none") == nil {
		t.Error("Grant took a short sum, or a role the policy lacks")
	}
	a, _ := l.caller("", "ABCDEF-one")
	b, _ := l.caller("", "ABCDEF-two")
	if a.Name == b.Name || !strings.HasPrefix(a.Name, "guest-") {
		t.Errorf("guests of two sessions are %s and %s", a.Name, b.Name)
	}
	defer func() {
		if recover() == nil {
			t.Error("Deny with a pattern that is not a template did not panic")
		}
	}()
	Deny(OpOut, 42)
}

func policyField(withMe bool) *rapid.Generator[any] {
	gens := []*rapid.Generator[any]{
		rapid.SampledFrom(values),
		rapid.Map(
			rapid.SampledFrom([]string{"", "null", "boolean", "number", "string"}),
			func(s string) any { return Formal{Type: s} },
		),
	}
	if withMe {
		gens = append(gens, rapid.Just(Me))
	}
	return rapid.OneOf(gens...)
}

var policies = rapid.SliceOfN(rapid.Custom(func(t *rapid.T) Clause {
	c := Clause{
		Op:    rapid.SampledFrom([]Op{OpAny, OpOut, OpRd, OpIn, OpTake}).Draw(t, "op"),
		Allow: rapid.Bool().Draw(t, "allow"),
	}
	if rapid.IntRange(0, 7).Draw(t, "any") > 0 {
		p := tmpl(
			tags.Draw(t, "tag"),
			rapid.SliceOfN(policyField(true), 0, 2).Draw(t, "pattern")...)
		c.Pattern = &p
	}
	return c
}), 0, 4)

// spaceMatches asks a new space whether tmpl matches t.
func spaceMatches(tmpl Template, t Tuple) bool {
	s := New()
	_ = s.Out(context.Background(), t)
	_, ok, _ := s.Rdp(context.Background(), tmpl)
	return ok
}

// TestPolicyMatches checks that a policy decides a tuple as a match
// expression does. The first clause whose op fits and whose pattern matches
// the tuple decides.
func TestPolicyMatches(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		policy, name := policies.Draw(t, "policy"), names.Draw(t, "name")
		op := rapid.SampledFrom([]Op{OpOut, OpRd}).Draw(t, "op")
		fields := rapid.SliceOfN(rapid.SampledFrom(values), 0, 2).Draw(t, "tuple")
		tup := Tuple{Tag: tags.Draw(t, "tag"), Fields: fields}
		want := false
		for _, c := range policy {
			if c.Op != OpAny && c.Op != op {
				continue
			}
			if c.Pattern == nil || spaceMatches(bind(*c.Pattern, name), tup) {
				want = c.Allow
				break
			}
		}
		if got := allows(policy, op, name, Template(tup)); got != want {
			t.Fatalf("%s %s %v under %v = %v, want %v", name, op, tup, policy, got, want)
		}
	})
}

// TestPolicyIsSound checks that a policy allows a template only if it allows
// every tuple the template matches.
func TestPolicyIsSound(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		name := names.Draw(t, "name")
		op := rapid.SampledFrom([]Op{OpRd, OpIn, OpTake}).Draw(t, "op")
		n := rapid.IntRange(0, 2).Draw(t, "arity")
		// Wide formals, so that clauses can narrow the template.
		wide := rapid.Map(
			rapid.SampledFrom([]string{"", "", "number", "string"}),
			func(s string) any { return Formal{Type: s} },
		)
		fields := rapid.SliceOfN(rapid.OneOf(policyField(false), wide), n, n).Draw(t, "template")
		q := tmpl(tags.Draw(t, "tag"), fields...)
		policy := around(t, q, op)
		if !allows(policy, op, name, q) {
			return
		}
		for _, tup := range tuples(q.Tag, len(q.Fields)) {
			if spaceMatches(q, tup) && !allows(policy, op, name, Template(tup)) {
				t.Fatalf(
					"%s %s %v is allowed under %v, but not %v, which it matches",
					name,
					op,
					q,
					policy,
					tup,
				)
			}
		}
	})
}

// around draws a policy about q. Each clause's pattern narrows q, widens it
// or is drawn afresh, so that the clauses overlap q in every way.
func around(t *rapid.T, q Template, op Op) []Clause {
	policy := policies.Draw(t, "policy")
	for i := range policy {
		fields := make([]any, len(q.Fields))
		for j, f := range q.Fields {
			fields[j] = rapid.OneOf(rapid.Just(f), policyField(true)).Draw(t, "field")
		}
		switch rapid.IntRange(0, 2).Draw(t, "kind") {
		case 0:
			p := tmpl(q.Tag, fields...)
			policy[i].Pattern = &p
			policy[i].Op = rapid.SampledFrom([]Op{OpAny, op}).Draw(t, "op")
		case 1:
			policy[i].Op = rapid.SampledFrom([]Op{OpAny, op}).Draw(t, "op")
		}
	}
	return policy
}

type (
	// A call is an operation on a space with a template. It returns the
	// tuple and the lease ID, if any.
	call func(ctx context.Context, s Interface, q Template) (any, string, error)
	// An end is an operation on a lease.
	end func(ctx context.Context, s Interface, id string) error
)

var calls = map[Op]call{
	OpOut: func(ctx context.Context, s Interface, q Template) (any, string, error) {
		return nil, "", s.Out(ctx, Tuple(q))
	},
	OpRd: func(ctx context.Context, s Interface, q Template) (any, string, error) {
		t, err := s.Rd(ctx, q)
		return t, "", err
	},
	OpIn: func(ctx context.Context, s Interface, q Template) (any, string, error) {
		t, err := s.In(ctx, q)
		return t, "", err
	},
	OpTake: func(
		ctx context.Context, s Interface, q Template,
	) (any, string, error) {
		l, err := s.Take(ctx, q, time.Minute)
		return l.Tuple, l.ID, err
	},
}

var ends = map[Op]end{
	OpRenew: func(ctx context.Context, s Interface, id string) error {
		_, err := s.Renew(ctx, id, time.Minute)
		return err
	},
	OpFinish: func(ctx context.Context, s Interface, id string) error {
		return s.Finish(ctx, id)
	},
	OpRelease: func(ctx context.Context, s Interface, id string) error {
		return s.Release(ctx, id)
	},
}

// A heldLease is a lease taken in both spaces. It holds the lease's ID in
// each space and its holder.
type heldLease struct{ guarded, plain, holder string }

// TestGuardRefinesSpace runs calls by two callers under a drawn policy on a
// guarded space and an unguarded one. A call the policy allows must return
// what the unguarded space returns. A call it denies must be forbidden. A
// lease must be unknown to anyone but its holder. The spaces must end
// holding the same tuples.
func TestGuardRefinesSpace(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		role := &Role{
			Clauses: policies.Draw(t, "policy"),
			Rate:    1e9,
			Burst:   1 << 30,
			Lease:   time.Hour,
			Bytes:   1 << 20,
		}
		guarded, plain := New(), New()
		g := NewGuard(guarded)
		var leases []heldLease
		// both makes call op with q on the guarded space as a drawn caller.
		// If the policy allows it, both makes it on the unguarded space too.
		both := func(t *rapid.T, op Op, q Template) {
			name := names.Draw(t, "caller")
			ctx := withCaller(done, Caller{Name: name, Role: role})
			got, idG, errG := calls[op](ctx, g, q)
			if !allows(role.Clauses, op, name, q) {
				if !errors.Is(errG, ErrForbidden) {
					t.Fatalf("%s %s %v = %v, want ErrForbidden", name, op, q, errG)
				}
				return
			}
			want, idP, errP := calls[op](ctx, plain, q)
			if (errG == nil) != (errP == nil) || !reflect.DeepEqual(got, want) {
				t.Fatalf(
					"%s %s %v: guarded %v, %v; unguarded %v, %v",
					name,
					op,
					q,
					got,
					errG,
					want,
					errP,
				)
			}
			if idG != "" {
				leases = append(leases, heldLease{idG, idP, name})
			}
		}
		t.Repeat(map[string]func(*rapid.T){
			"Out": func(t *rapid.T) {
				fields := rapid.SliceOfN(rapid.SampledFrom(values), 0, 2).Draw(t, "tuple")
				both(t, OpOut, tmpl(tags.Draw(t, "tag"), fields...))
			},
			"Match": func(t *rapid.T) {
				op := rapid.SampledFrom([]Op{OpRd, OpIn, OpTake}).Draw(t, "op")
				fields := rapid.SliceOfN(policyField(false), 0, 2).Draw(t, "template")
				both(t, op, tmpl(tags.Draw(t, "tag"), fields...))
			},
			"End": func(t *rapid.T) {
				if len(leases) == 0 {
					t.Skip("no leases")
				}
				name := names.Draw(t, "caller")
				ctx := withCaller(done, Caller{Name: name, Role: role})
				op := rapid.SampledFrom([]Op{OpRenew, OpFinish, OpRelease}).Draw(t, "op")
				i := rapid.IntRange(0, len(leases)-1).Draw(t, "lease")
				l := leases[i]
				errG := ends[op](ctx, g, l.guarded)
				if l.holder != name {
					if !errors.Is(errG, ErrUnknownLease) {
						t.Fatalf(
							"%s %s %s's lease = %v, want ErrUnknownLease",
							name,
							op,
							l.holder,
							errG,
						)
					}
					return
				}
				if errP := ends[op](ctx, plain, l.plain); (errG == nil) != (errP == nil) {
					t.Fatalf("%s %s: guarded %v, unguarded %v", name, op, errG, errP)
				}
				if op != OpRenew {
					leases = slices.Delete(leases, i, i+1)
				}
			},
		})
		for _, tag := range []string{"a", "b"} {
			for n := range 3 {
				for _, tup := range tuples(tag, n) {
					if a, b := count(guarded, tup), count(plain, tup); a != b {
						t.Fatalf("the guarded space holds %d of %v, the unguarded %d", a, tup, b)
					}
				}
			}
		}
	})
}

// count removes each copy of t from s and returns how many there were.
func count(s *Space, t Tuple) int {
	n := 0
	for {
		if _, ok, _ := s.Inp(context.Background(), Template(t)); !ok {
			return n
		}
		n++
	}
}

// TestRate checks that the Guard admits a Caller's burst, then refuses its
// next call with the wait that admits it. x/time/rate keeps the rate.
func TestRate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		role := &Role{
			Clauses: []Clause{Allow(OpAny)},
			Rate:    2,
			Burst:   3,
			Lease:   time.Minute,
			Bytes:   1024,
		}
		g := NewGuard(New())
		ctx := withCaller(context.Background(), Caller{Name: "ann", Role: role})
		for range role.Burst {
			if err := g.Out(ctx, Tuple{Tag: "p"}); err != nil {
				t.Fatal(err)
			}
		}
		err := g.Out(ctx, Tuple{Tag: "p"})
		wait, ok := strings.CutPrefix(fmt.Sprint(err), ErrRateLimited.Error()+": retry in ")
		d, perr := time.ParseDuration(wait)
		if !ok || perr != nil || d <= 0 || d > time.Second/2+2*time.Millisecond {
			t.Fatalf("Out past the burst = %v, want ErrRateLimited and a wait of 0.5s", err)
		}
		time.Sleep(d)
		if err := g.Out(ctx, Tuple{Tag: "p"}); err != nil {
			t.Errorf("Out after waiting %v as told = %v", d, err)
		}
	})
}

// TestLimits checks a role's longest lease and largest tuple, and that a
// call with no caller is forbidden.
func TestLimits(t *testing.T) {
	role := &Role{
		Clauses: []Clause{Allow(OpAny)},
		Rate:    100,
		Burst:   100,
		Lease:   2 * time.Minute,
		Bytes:   32,
	}
	s := New()
	g := NewGuard(s)
	ctx := withCaller(context.Background(), Caller{Name: "ann", Role: role})
	_ = s.Out(ctx, Tuple{Tag: "p"})
	limit := time.Now().Add(2*time.Minute + time.Second)
	l, err := g.Take(ctx, Template{Tag: "p"}, time.Hour)
	if err != nil || l.Expires.After(limit) {
		t.Errorf("Take for an hour = %v, %v; want a lease of at most 2m", l, err)
	}
	if exp, err := g.Renew(ctx, l.ID, time.Hour); err != nil || exp.After(limit) {
		t.Errorf("Renew for an hour = %v, %v; want at most 2m", exp, err)
	}
	big := Tuple{Tag: "p", Fields: []any{strings.Repeat("x", 40)}}
	if err := g.Out(ctx, big); !errors.Is(err, ErrForbidden) {
		t.Errorf("Out of 50 bytes = %v, want ErrForbidden over 32", err)
	}
	err = g.Out(context.Background(), Tuple{Tag: "p"})
	if !errors.Is(err, ErrForbidden) {
		t.Errorf("Out with no caller = %v, want ErrForbidden", err)
	}
}
