// Package tuplespace implements a Linda tuple space with leases.
//
// A tuple is a string tag and an ordered list of JSON values, such as
// ("task", 7, "resize"), whose tag is "task". Processes coordinate only
// through the space: [Space.Out] writes a tuple, [Space.Rd] reads one, and
// [Space.In] removes one. [Space.Take] removes a tuple under a lease, which
// the holder ends with [Space.Finish] or [Space.Release]. If the lease
// expires first, the tuple returns to the space.
//
// A served space may be under a [Policy], whose [Guard] checks each call
// against its Caller's [Role].
//
// # Guarantees
//
// Conservation. Every tuple written is always in exactly one of three
// states. A stored tuple is visible to Rd, In and Take. A leased tuple is
// under one unexpired lease. A gone tuple was removed by In or discarded by
// Finish.
//
// Order. Rd, In and Take return the oldest matching stored tuple. A tuple
// that returns to the space keeps its place.
//
// Expiry. No operation observes an expired lease, because each operation
// first returns the tuples of expired leases. Out, Release and
// [Space.Sweep] wake blocked callers, so a blocked caller may see an
// expired lease's tuple up to a sweep interval late.
//
// Wire. A tuple or template means the same in process and as JSON. As
// JSON, it is an array whose first element is the tag, and {"?": type} in
// it is a formal. So a tuple holds no formal and no object of that form. A
// template whose literal would encode as a formal has no wire form. Values
// are as encoding/json decodes them, so 1 equals 1.0. An integer beyond
// 2^53, such as an int64 ID, rounds to a float64, so write such a value as
// a string.
//
// Leases give at-least-once processing. A holder that stalls past its lease
// may finish after another has taken the tuple, so work should be
// idempotent or its results keyed by the input.
package tuplespace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/btree"
	"github.com/google/uuid"
)

var (
	// ErrInvalidTuple reports a malformed tuple.
	ErrInvalidTuple = errors.New("invalid tuple")
	// ErrInvalidTemplate reports a malformed template.
	ErrInvalidTemplate = errors.New("invalid template")
	// ErrUnknownLease reports a lease that never was, has ended, or has
	// expired.
	ErrUnknownLease = errors.New("unknown lease")
)

// A Tuple is a non-empty tag and a list of JSON values. On the wire it is
// an array such as ["task", 7, "resize"]. Its fields are actuals, so none
// may be a [Formal] or a formal's wire form, {"?": type}.
type Tuple struct {
	Tag    string
	Fields []any
}

// A Template matches a tuple with the same tag and number of fields when
// every field matches. A [Formal] field matches any value of its type, and
// any other field matches an equal value. Its wire form is the same as a
// [Tuple]'s.
type Template struct {
	Tag    string
	Fields []any
}

// A Formal is a typed wildcard in a [Template]. Type is a JSON type name
// ("null", "boolean", "number", "string", "array" or "object"). A Type of
// "" matches any value.
type Formal struct {
	Type string
}

// Any is a [Formal] that matches every value.
var Any = Formal{}

// MarshalJSON encodes f as {"?": type}, which is the wire form of a
// formal.
func (f Formal) MarshalJSON() ([]byte, error) {
	return json.Marshal(map[string]string{"?": f.Type})
}

// MarshalJSON encodes t as a JSON array whose first element is its tag.
func (t Tuple) MarshalJSON() ([]byte, error) {
	return json.Marshal(append([]any{t.Tag}, t.Fields...))
}

// UnmarshalJSON decodes a JSON array whose first element is a string tag.
func (t *Tuple) UnmarshalJSON(b []byte) error {
	tag, fields, err := unmarshalWire(b)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidTuple, err)
	}
	*t = Tuple{Tag: tag, Fields: fields}
	return nil
}

// MarshalJSON encodes t as a JSON array whose first element is its tag and
// whose formals are {"?": type}. It fails with [ErrInvalidTemplate] where
// [Space.Rd] would, so a template with no wire form is never sent.
func (t Template) MarshalJSON() ([]byte, error) {
	c, err := compile(t)
	if err != nil {
		return nil, err
	}
	return Tuple(c).MarshalJSON()
}

// UnmarshalJSON decodes a JSON array whose first element is a string tag,
// with each {"?": type} field as a [Formal].
func (t *Template) UnmarshalJSON(b []byte) error {
	tag, fields, err := unmarshalWire(b)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidTemplate, err)
	}
	for i, v := range fields {
		if f, ok := wireFormal(v); ok {
			fields[i] = f
		}
	}
	*t = Template{Tag: tag, Fields: fields}
	return nil
}

// unmarshalWire decodes the wire form of a tuple or template.
func unmarshalWire(b []byte) (tag string, fields []any, err error) {
	var elems []any
	if err := json.Unmarshal(b, &elems); err != nil {
		return "", nil, err
	}
	if len(elems) == 0 {
		return "", nil, errors.New("empty array")
	}
	tag, ok := elems[0].(string)
	if !ok {
		return "", nil, fmt.Errorf("first element %v is not a string tag", elems[0])
	}
	if len(elems) == 1 {
		return tag, nil, nil // As in the zero Tuple, so it survives a round trip.
	}
	return tag, elems[1:], nil
}

// wireFormal returns the formal whose wire form is v, a decoded JSON
// value, if there is one.
func wireFormal(v any) (Formal, bool) {
	m, ok := v.(map[string]any)
	typ, isString := m["?"].(string)
	return Formal{Type: typ}, ok && len(m) == 1 && isString
}

// containsWireFormal reports whether v, a decoded JSON value, contains the
// wire form of a formal at any depth.
func containsWireFormal(v any) bool {
	if _, ok := wireFormal(v); ok {
		return true
	}
	switch v := v.(type) {
	case []any:
		return slices.ContainsFunc(v, containsWireFormal)
	case map[string]any:
		return slices.ContainsFunc(slices.Collect(maps.Values(v)), containsWireFormal)
	}
	return false
}

// A Lease is a tuple taken with [Space.Take].
type Lease struct {
	ID      string
	Tuple   Tuple
	Expires time.Time
}

// A Space is a tuple space that is safe for concurrent use. Create one
// with [New].
//
// seq numbers the tuples as they arrive. stored holds them by shape, oldest
// first, and keeps no empty tree. leased holds the leased tuples by lease
// ID, and expiry holds the same leases soonest first. Storing a tuple
// closes and replaces changed. Stored and leased tuples are never mutated,
// and callers get copies, so a found tuple may be read outside mu.
type Space struct {
	mu        sync.Mutex
	seq       uint64
	stored    map[shape]*btree.BTreeG[entry]
	leased    map[string]*leaseEntry
	expiry    *btree.BTreeG[*leaseEntry]
	changed   chan struct{}
	observers []func(Change)
}

// An Op is an operation on a space.
type Op int

// These are the operations. In a [Clause], OpAny is every operation.
// OpExpire is a lease lapsing.
const (
	OpAny Op = iota
	OpOut
	OpRd
	OpIn
	OpTake
	OpRenew
	OpFinish
	OpRelease
	OpExpire
)

var opNames = [...]string{"", "out", "rd", "in", "take", "renew", "finish", "release", "expire"}

// String returns the name of op's tool, such as "out".
func (op Op) String() string { return opNames[op] }

// MarshalText encodes op as its name.
func (op Op) MarshalText() ([]byte, error) { return []byte(op.String()), nil }

// A Change is an operation that changed a space. Tuple is the tuple it
// wrote, removed or leased. Lease is the lease it made, renewed or ended.
type Change struct {
	Op    Op
	Tuple Tuple
	Lease string
}

// Observe calls f with every change from now on, in order, as JavaSpaces'
// notify does for writes. It calls f under the space's lock, so f must be
// quick. f must not call the space or modify the tuple.
func (s *Space) Observe(f func(Change)) {
	s.update(func() { s.observers = append(s.observers, f) })
}

// notify calls the observers with a change. s.mu must be held.
func (s *Space) notify(op Op, t Tuple, lease string) {
	for _, f := range s.observers {
		f(Change{Op: op, Tuple: t, Lease: lease})
	}
}

// A shape is a tag and a number of fields. A template matches only tuples
// of its shape, so the space keeps each shape apart, as C-Linda partitions
// by signature.
type shape struct {
	tag   string
	arity int
}

// An entry is a stored tuple and its arrival number.
type entry struct {
	seq   uint64
	tuple Tuple
}

// A leaseEntry is a leased tuple and its lease's ID and expiry.
type leaseEntry struct {
	entry
	id      string
	expires time.Time
}

// New returns an empty tuple space.
func New() *Space {
	return &Space{
		stored: make(map[shape]*btree.BTreeG[entry]),
		leased: make(map[string]*leaseEntry),
		expiry: btree.NewG(32, func(a, b *leaseEntry) bool {
			return a.expires.Before(b.expires) || a.expires.Equal(b.expires) && a.id < b.id
		}),
		changed: make(chan struct{}),
	}
}

// Out writes a copy of t. Like Renew, Finish and Release, it does not
// block. It takes ctx only so that a Space implements [Interface].
func (s *Space) Out(_ context.Context, t Tuple) error {
	if t.Tag == "" {
		return fmt.Errorf("%w: empty tag", ErrInvalidTuple)
	}
	// Normalize t through its wire form, as [Tuple.UnmarshalJSON] decodes it.
	b, err := json.Marshal(append([]any{t.Tag}, t.Fields...))
	if err == nil {
		t.Tag, t.Fields, err = unmarshalWire(b)
	}
	if err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidTuple, err)
	}
	// Checking the normalized fields rejects a [Formal] and its wire form
	// alike, so a tuple means the same in process and on the wire.
	isFormal := func(v any) bool { _, ok := wireFormal(v); return ok }
	if i := slices.IndexFunc(t.Fields, isFormal); i >= 0 {
		return fmt.Errorf(
			"%w: field %d is a formal or its wire form, {\"?\": type}",
			ErrInvalidTuple,
			i,
		)
	}
	s.update(func() {
		s.seq++
		s.store(entry{seq: s.seq, tuple: t})
		s.notify(OpOut, t, "")
	})
	return nil
}

// Rd returns a copy of the oldest stored tuple that matches tmpl. It
// blocks until a tuple matches or ctx is done, and in the second case it
// returns ctx.Err(). It checks once before it blocks, so a done ctx makes
// it non-blocking.
func (s *Space) Rd(ctx context.Context, tmpl Template) (Tuple, error) {
	return s.await(ctx, tmpl, nil)
}

// In removes and returns the oldest stored tuple matching tmpl, blocking as
// [Space.Rd] does.
func (s *Space) In(ctx context.Context, tmpl Template) (Tuple, error) {
	return s.await(ctx, tmpl, s.claimed)
}

// Rdp is Linda's predicate form of Rd. It does not block, and it reports
// whether it found a tuple.
func (s *Space) Rdp(_ context.Context, tmpl Template) (Tuple, bool, error) {
	return s.poll(tmpl, nil)
}

// Inp is Linda's predicate form of In.
func (s *Space) Inp(_ context.Context, tmpl Template) (Tuple, bool, error) {
	return s.poll(tmpl, s.claimed)
}

// claimed reports In or Inp removing e to the observers.
func (s *Space) claimed(e entry) { s.notify(OpIn, e.tuple, "") }

// poll looks once for a tuple matching tmpl, claiming it if claim is set.
func (s *Space) poll(tmpl Template, claim func(entry)) (Tuple, bool, error) {
	tmpl, err := compile(tmpl)
	if err != nil {
		return Tuple{}, false, err
	}
	t, found, _ := s.try(tmpl, claim)
	return t, found, nil
}

// Take removes the oldest stored tuple matching tmpl under a lease that
// expires after ttl, blocking as [Space.Rd] does.
func (s *Space) Take(ctx context.Context, tmpl Template, ttl time.Duration) (Lease, error) {
	// Check the template first, as the wire does, so a call fails the same
	// way in both.
	if _, err := compile(tmpl); err != nil {
		return Lease{}, err
	}
	if ttl <= 0 {
		return Lease{}, fmt.Errorf("lease duration %v is not positive", ttl)
	}
	l := Lease{ID: uuid.NewString()}
	t, err := s.await(ctx, tmpl, func(e entry) {
		l.Expires = time.Now().Add(ttl)
		le := &leaseEntry{entry: e, id: l.ID, expires: l.Expires}
		s.leased[l.ID] = le
		s.expiry.ReplaceOrInsert(le)
		s.notify(OpTake, e.tuple, l.ID)
	})
	if err != nil {
		return Lease{}, err
	}
	l.Tuple = t
	return l, nil
}

// Renew extends a lease to expire ttl from now and returns the new expiry.
func (s *Space) Renew(_ context.Context, id string, ttl time.Duration) (time.Time, error) {
	if ttl <= 0 {
		return time.Time{}, fmt.Errorf("lease duration %v is not positive", ttl)
	}
	var expires time.Time
	err := s.withLease(id, func(l *leaseEntry) {
		s.expiry.Delete(l)
		expires = time.Now().Add(ttl)
		l.expires = expires
		s.expiry.ReplaceOrInsert(l)
		s.notify(OpRenew, l.tuple, l.id)
	})
	return expires, err
}

// Finish ends a lease and discards its tuple.
func (s *Space) Finish(_ context.Context, id string) error {
	return s.withLease(id, func(l *leaseEntry) {
		s.end(l)
		s.notify(OpFinish, l.tuple, l.id)
	})
}

// Release ends a lease and returns its tuple to the space.
func (s *Space) Release(_ context.Context, id string) error {
	return s.withLease(id, func(l *leaseEntry) {
		s.restore(l)
		s.notify(OpRelease, l.tuple, l.id)
	})
}

// end forgets the live lease l. s.mu must be held.
func (s *Space) end(l *leaseEntry) {
	delete(s.leased, l.id)
	s.expiry.Delete(l)
}

// restore ends the live lease l and returns its tuple to the space. s.mu
// must be held.
func (s *Space) restore(l *leaseEntry) {
	s.end(l)
	s.store(l.entry)
}

// update calls f under s.mu, after returning expired leases' tuples.
func (s *Space) update(f func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expire()
	f()
}

// withLease calls f with the live lease id under [Space.update], or returns
// ErrUnknownLease.
func (s *Space) withLease(id string, f func(*leaseEntry)) error {
	err := ErrUnknownLease
	s.update(func() {
		if l, ok := s.leased[id]; ok {
			f(l)
			err = nil
		}
	})
	return err
}

// Sweep returns expired leases' tuples, waking the callers they match.
func (s *Space) Sweep() {
	s.update(func() {})
}

// Run calls [Space.Sweep] every interval until ctx is done.
func (s *Space) Run(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.Sweep()
		}
	}
}

// Sweeping calls do with [Space.Run] beside it, and returns do's error
// once Run has stopped.
func (s *Space) Sweeping(
	ctx context.Context, interval time.Duration, do func(context.Context) error,
) error {
	ctx, cancel := context.WithCancel(ctx)
	var sweeper sync.WaitGroup
	sweeper.Go(func() { s.Run(ctx, interval) })
	defer sweeper.Wait()
	defer cancel()
	return do(ctx)
}

// await implements Rd, In and Take, which differ only in claim. If claim
// is set, await removes the tuple and calls claim in one critical section,
// so the tuple is always either stored or claimed.
//
// No wakeup is lost. A match reads s.changed under the same lock that
// every store holds when it closes s.changed. So a tuple stored after a
// failed match closes the channel the caller waits on.
func (s *Space) await(ctx context.Context, tmpl Template, claim func(entry)) (Tuple, error) {
	tmpl, err := compile(tmpl)
	if err != nil {
		return Tuple{}, err
	}
	for {
		t, found, changed := s.try(tmpl, claim)
		if found {
			return t, nil
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return Tuple{}, ctx.Err()
		}
	}
}

// try looks once for the oldest tuple that matches tmpl, which must be
// compiled, and claims it if claim is set. It returns a copy of the tuple
// if it found one. It also returns a channel that closes when a tuple is
// next stored.
func (s *Space) try(tmpl Template, claim func(entry)) (Tuple, bool, chan struct{}) {
	sh := shape{tmpl.Tag, len(tmpl.Fields)}
	var e entry
	found := false
	var changed chan struct{}
	s.update(func() {
		if tuples := s.stored[sh]; tuples != nil {
			tuples.Ascend(func(c entry) bool {
				e, found = c, matches(tmpl, c.tuple)
				return !found
			})
			if found && claim != nil {
				if tuples.Delete(e); tuples.Len() == 0 {
					delete(s.stored, sh)
				}
				claim(e)
			}
		}
		changed = s.changed
	})
	if !found {
		return Tuple{}, false, changed
	}
	return e.tuple.clone(), true, changed
}

// store adds e to the space and wakes blocked callers. s.mu must be held.
func (s *Space) store(e entry) {
	sh := shape{e.tuple.Tag, len(e.tuple.Fields)}
	tuples := s.stored[sh]
	if tuples == nil {
		tuples = btree.NewG(32, func(a, b entry) bool { return a.seq < b.seq })
		s.stored[sh] = tuples
	}
	tuples.ReplaceOrInsert(e)
	close(s.changed)
	s.changed = make(chan struct{})
}

// expire returns expired leases' tuples. s.mu must be held.
func (s *Space) expire() {
	now := time.Now()
	for l, ok := s.expiry.Min(); ok && !now.Before(l.expires); l, ok = s.expiry.Min() {
		s.restore(l)
		s.notify(OpExpire, l.tuple, l.id)
	}
}

// compile validates tmpl and returns a copy with normalized literals.
func compile(tmpl Template) (Template, error) {
	if tmpl.Tag == "" {
		return Template{}, fmt.Errorf("%w: empty tag", ErrInvalidTemplate)
	}
	// Normalize the tag as JSON normalizes Out's tag. Each byte of invalid
	// UTF-8 becomes U+FFFD, as in a conversion to []rune.
	tag := tmpl.Tag
	if !utf8.ValidString(tag) {
		tag = string([]rune(tag))
	}
	out := Template{Tag: tag, Fields: make([]any, len(tmpl.Fields))}
	for i, v := range tmpl.Fields {
		f, ok := v.(Formal)
		if ok && f.Type != "" && !slices.Contains(jsonTypes, f.Type) {
			return Template{}, fmt.Errorf(
				"%w: field %d: unknown type %q",
				ErrInvalidTemplate,
				i,
				f.Type,
			)
		}
		if out.Fields[i] = v; !ok {
			var err error
			if out.Fields[i], err = viaJSON(v); err != nil {
				return Template{}, fmt.Errorf("%w: field %d: %w", ErrInvalidTemplate, i, err)
			}
			// As a field, it would be a formal on the wire. Nested, it is
			// likely a misplaced formal, which would match nothing.
			if containsWireFormal(out.Fields[i]) {
				return Template{}, fmt.Errorf("%w: field %d: literal %v contains a formal or "+
					"its wire form; formals must be fields", ErrInvalidTemplate, i, v)
			}
		}
	}
	return out, nil
}

// Covers reports whether t matches every tuple that u matches. An invalid
// template covers nothing, and nothing covers it.
func (t Template) Covers(u Template) bool {
	return fieldwise(t, u, func(a, b any) bool {
		f, af := a.(Formal)
		g, bf := b.(Formal)
		switch {
		case af && f.Type == "":
			return true
		case af && bf:
			return f.Type == g.Type
		case af:
			return f.matches(b)
		case bf: // Only null's formal matches a single value.
			return g.Type == "null" && a == nil
		}
		return equal(a, b)
	})
}

// Overlaps reports whether some tuple matches both t and u. An invalid
// template overlaps nothing.
func (t Template) Overlaps(u Template) bool {
	return fieldwise(t, u, func(a, b any) bool {
		f, af := a.(Formal)
		g, bf := b.(Formal)
		switch {
		case af && bf:
			return f.Type == "" || g.Type == "" || f.Type == g.Type
		case af:
			return f.matches(b)
		case bf:
			return g.matches(a)
		}
		return equal(a, b)
	})
}

// fieldwise reports whether p and q are valid and of one shape, and
// whether each pair of their normalized fields satisfies ok. Fields match
// independently, so this lifts a relation on fields to templates.
func fieldwise(p, q Template, ok func(a, b any) bool) bool {
	p, err := compile(p)
	if err != nil {
		return false
	}
	if q, err = compile(q); err != nil || p.Tag != q.Tag || len(p.Fields) != len(q.Fields) {
		return false
	}
	for i := range p.Fields {
		if !ok(p.Fields[i], q.Fields[i]) {
			return false
		}
	}
	return true
}

// matches reports whether t matches tmpl. Both must be normalized.
func matches(tmpl Template, t Tuple) bool {
	if tmpl.Tag != t.Tag || len(tmpl.Fields) != len(t.Fields) {
		return false
	}
	for i, want := range tmpl.Fields {
		f, ok := want.(Formal)
		if ok && !f.matches(t.Fields[i]) || !ok && !equal(want, t.Fields[i]) {
			return false
		}
	}
	return true
}

// equal reports whether a and b, which must be normalized, are equal. They
// hold only JSON types, with no nil map or slice and no NaN. So equal
// agrees with reflect.DeepEqual and with JSON equality, and it is cheaper.
func equal(a, b any) bool {
	switch a := a.(type) {
	case []any:
		b, ok := b.([]any)
		return ok && slices.EqualFunc(a, b, equal)
	case map[string]any:
		b, ok := b.(map[string]any)
		return ok && maps.EqualFunc(a, b, equal)
	}
	return a == b // Comparable: nil, bool, float64 or string.
}

// clone returns a deep copy of t, whose fields are normalized.
func (t Tuple) clone() Tuple {
	if t.Fields != nil { // Keeps nil as nil.
		t.Fields = cloneSlice(t.Fields)
	}
	return t
}

func cloneSlice(v []any) []any {
	c := make([]any, len(v))
	for i, e := range v {
		c[i] = clone(e)
	}
	return c
}

// clone returns a deep copy of v, which must be normalized. It gives the
// same result as viaJSON(v) without encoding. Scalars are immutable, so
// only arrays and objects are copied.
func clone(v any) any {
	switch v := v.(type) {
	case []any:
		return cloneSlice(v)
	case map[string]any:
		c := make(map[string]any, len(v))
		for k, e := range v {
			c[k] = clone(e)
		}
		return c
	}
	return v
}

// jsonTypes are the types a [Formal] may name, besides "".
var jsonTypes = []string{"null", "boolean", "number", "string", "array", "object"}

// typeOf returns the JSON type of v, which must be normalized.
func typeOf(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case float64:
		return "number"
	case string:
		return "string"
	case []any:
		return "array"
	}
	return "object"
}

func (f Formal) matches(v any) bool { return f.Type == "" || f.Type == typeOf(v) }

// viaJSON returns v as encoding/json decodes it, so equal JSON values are
// equal Go values. For example, int(3) becomes float64(3), and a struct
// becomes a map.
func viaJSON[T any](v T) (T, error) {
	var out T
	b, err := json.Marshal(v)
	if err != nil {
		return out, err
	}
	return out, json.Unmarshal(b, &out)
}
