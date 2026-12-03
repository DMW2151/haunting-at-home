package tuplespace

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"reflect"
	"regexp"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"pgregory.net/rapid"
)

// done is a cancelled context, which makes blocking calls non-blocking.
var done = func() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}()

func mustOut(t *testing.T, s *Space, tuples ...Tuple) {
	t.Helper()
	for _, tup := range tuples {
		if err := s.Out(context.Background(), tup); err != nil {
			t.Fatalf("Out(%v) = %v", tup, err)
		}
	}
}

func TestInvalidInput(t *testing.T) {
	s := New()
	for _, tup := range []Tuple{
		{}, // Empty tag.
		{"p", []any{Any}},
		{"p", []any{func() {}}},
	} {
		if err := s.Out(context.Background(), tup); !errors.Is(err, ErrInvalidTuple) {
			t.Errorf("Out(%v) = %v, want ErrInvalidTuple", tup, err)
		}
	}
	for _, tmpl := range []Template{
		{}, // Empty tag.
		{"p", []any{Formal{"integer"}}},
		{"p", []any{map[string]any{"?": "number"}}}, // A formal's wire form, as a literal.
		{"p", []any{map[string]any{"a": Any}}},      // Formals are fields only.
		{"p", []any{[]any{1, map[string]any{"?": ""}}}},
	} {
		if _, err := s.Rd(done, tmpl); !errors.Is(err, ErrInvalidTemplate) {
			t.Errorf("Rd(%v) = %v, want ErrInvalidTemplate", tmpl, err)
		}
	}
	// A tag that is missing, not a string, or a formal can occur only on the
	// wire.
	for _, b := range []string{`{}`, `[]`, `[42]`, `[null]`, `[{"?": ""}]`, `[["p"], 1]`} {
		if err := json.Unmarshal([]byte(b), new(Tuple)); !errors.Is(err, ErrInvalidTuple) {
			t.Errorf("Tuple.UnmarshalJSON(%s) = %v, want ErrInvalidTuple", b, err)
		}
		if err := json.Unmarshal([]byte(b), new(Template)); !errors.Is(err, ErrInvalidTemplate) {
			t.Errorf("Template.UnmarshalJSON(%s) = %v, want ErrInvalidTemplate", b, err)
		}
	}
	if _, err := s.Take(done, Template{Tag: "p"}, 0); err == nil {
		t.Error("Take with zero ttl succeeded")
	}
}

// TestReleaseWakesBlockedCaller requires Release to wake a caller blocked
// on a template that the released tuple matches.
func TestReleaseWakesBlockedCaller(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := New()
		mustOut(t, s, Tuple{"p", []any{1}})
		l, err := s.Take(done, Template{"p", []any{Any}}, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		got := make(chan error)
		go func() {
			_, err := s.In(context.Background(), Template{"p", []any{Any}})
			got <- err
		}()
		synctest.Wait() // In is blocked.
		if err := s.Release(context.Background(), l.ID); err != nil {
			t.Fatal(err)
		}
		if err := <-got; err != nil {
			t.Errorf("blocked In = %v, want the released tuple", err)
		}
	})
}

// TestRunSweeps requires Run to return expired tuples at its interval,
// waking blocked callers, and to stop when its context is done.
func TestRunSweeps(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := New()
		ctx, cancel := context.WithCancel(context.Background())
		stopped := make(chan struct{})
		go func() { s.Run(ctx, time.Second); close(stopped) }()
		mustOut(t, s, Tuple{"p", []any{1}})
		if _, err := s.Take(done, Template{"p", []any{Any}}, 1500*time.Millisecond); err != nil {
			t.Fatal(err)
		}
		got := make(chan error, 1)
		go func() {
			_, err := s.In(context.Background(), Template{"p", []any{Any}})
			got <- err
		}()

		time.Sleep(1999 * time.Millisecond) // The lease expired at 1.5s; the next sweep is at 2s.
		synctest.Wait()
		select {
		case err := <-got:
			t.Fatalf("In returned before a sweep: %v", err)
		default:
		}
		time.Sleep(time.Millisecond)
		synctest.Wait()
		select {
		case err := <-got:
			if err != nil {
				t.Errorf("In woken by the sweep = %v, want the expired tuple", err)
			}
		default:
			t.Fatal("the sweep at 2s did not wake In")
		}

		cancel()
		<-stopped
	})
}

// TestConcurrentIsolation races Rd, which copies a tuple outside the lock,
// against In, whose caller then mutates the tuple it got. Run with -race.
func TestConcurrentIsolation(t *testing.T) {
	s := New()
	for range 200 {
		mustOut(t, s, Tuple{"p", []any{map[string]any{"k": 0.0}}})
		var wg sync.WaitGroup
		wg.Go(func() {
			_, err := s.Rd(done, Template{"p", []any{Any}})
			if err != nil && !errors.Is(err, context.Canceled) {
				t.Errorf("Rd = %v", err)
			}
		})
		wg.Go(func() {
			got, err := s.In(context.Background(), Template{"p", []any{Any}})
			if err != nil {
				t.Errorf("In = %v", err)
				return
			}
			got.Fields[0].(map[string]any)["k"] = 1.0
		})
		wg.Wait()
	}
}

// TestNoLostWakeups blocks many callers, each on its own template, then
// writes one matching tuple for each. Every caller must return.
func TestNoLostWakeups(t *testing.T) {
	const n = 200
	s := New()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			if _, err := s.In(ctx, Template{"p", []any{i}}); err != nil {
				t.Errorf("In(p, %d) = %v", i, err)
			}
		})
	}
	for i := range n {
		if err := s.Out(context.Background(), Tuple{"p", []any{i}}); err != nil {
			t.Fatal(err)
		}
	}
	wg.Wait()
}

// TestConcurrentTakeIsExactlyOnce has workers race to take tuples, giving
// some back with Release. Every tuple must be finished exactly once.
func TestConcurrentTakeIsExactlyOnce(t *testing.T) {
	const tasks, workers = 1000, 16
	s := New()
	for i := range tasks {
		if err := s.Out(context.Background(), Tuple{"p", []any{i}}); err != nil {
			t.Fatal(err)
		}
	}

	var (
		mu       sync.Mutex
		finished = make(map[float64]int)
		wg       sync.WaitGroup
	)
	for range workers {
		wg.Go(func() {
			for {
				l, err := s.Take(done, Template{"p", []any{Any}}, time.Minute)
				if err != nil {
					return // Drained.
				}
				if rand.N(4) == 0 {
					if err := s.Release(context.Background(), l.ID); err != nil {
						t.Errorf("Release = %v", err)
					}
					continue
				}
				if err := s.Finish(context.Background(), l.ID); err != nil {
					t.Errorf("Finish = %v", err)
				}
				mu.Lock()
				finished[l.Tuple.Fields[0].(float64)]++
				mu.Unlock()
			}
		})
	}
	wg.Wait()

	if len(finished) != tasks {
		t.Errorf("finished %d distinct tuples, want %d", len(finished), tasks)
	}
	for v, n := range finished {
		if n != 1 {
			t.Errorf("tuple %v finished %d times", v, n)
		}
	}
}

// TestObserve requires every change, and only changes, to reach the
// observer, in order, with the lease it concerns.
func TestObserve(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := New()
		var ops []string
		leases := map[string]bool{}
		s.Observe(func(c Change) {
			ops = append(ops, c.Op.String()+" "+c.Tuple.Tag)
			if c.Lease != "" {
				leases[c.Lease] = true
			}
		})
		ctx := context.Background()
		mustOut(t, s, Tuple{"a", nil}, Tuple{"b", nil})
		p := Template{"a", nil}
		_, _ = s.Rd(ctx, p)
		l1, _ := s.Take(ctx, p, time.Second)
		_, _ = s.Renew(ctx, l1.ID, time.Second)
		time.Sleep(2 * time.Second)
		l2, _ := s.Take(ctx, p, time.Second)
		_ = s.Release(ctx, l2.ID)
		l3, _ := s.Take(ctx, p, time.Second)
		_ = s.Finish(ctx, l3.ID)
		_ = s.Finish(ctx, l3.ID) // Unknown: no change.
		_, _ = s.In(ctx, Template{"b", nil})
		want := []string{
			"out a",
			"out b",
			"take a",
			"renew a",
			"expire a",
			"take a",
			"release a",
			"take a",
			"finish a",
			"in b",
		}
		if !slices.Equal(ops, want) || len(leases) != 3 {
			t.Errorf("changes %q with %d leases, want %q with 3", ops, len(leases), want)
		}
	})
}

// Generators draw from small domains, so that equal values, and so matches,
// are common.
var (
	// jsonValue draws JSON values as Go writers build them. Numbers are ints
	// or floats, and containers are typed or untyped. Some are objects
	// shaped like formals, {"?": type}.
	jsonValue = rapid.Deferred(jsonValues)

	// actual draws a value that a tuple's field may hold. That is any JSON
	// value except an object shaped like a formal, which may still be
	// nested.
	actual = jsonValue.Filter(func(v any) bool {
		b, err := json.Marshal(v) // Generated values always encode.
		return err != nil || !formalShaped.Match(b)
	})

	formal = rapid.Map(
		rapid.SampledFrom(append([]string{""}, jsonTypes...)),
		func(s string) Formal { return Formal{Type: s} },
	)

	// field draws a template field, which is a formal or a literal.
	field = rapid.OneOf(formal.AsAny(), jsonValue)
)

// point is a struct whose fields are not in sorted order, so that it encodes
// differently from the equal map.
type point struct {
	Y int `json:"y"`
	X int `json:"x,omitempty"`
}

func jsonValues() *rapid.Generator[any] {
	inner := rapid.Deferred(jsonValues)
	return rapid.OneOf(
		rapid.Just[any](nil),
		rapid.Bool().AsAny(),
		rapid.IntRange(-2, 2).AsAny(),
		rapid.Map(rapid.IntRange(-2, 2), func(i int) any { return float64(i) / 2 }),
		rapid.SampledFrom([]string{"", "a", "?", "number"}).AsAny(),
		rapid.SliceOfN(inner, 0, 2).AsAny(),
		rapid.SliceOfN(rapid.IntRange(0, 1), 0, 2).AsAny(),
		rapid.MapOfN(rapid.SampledFrom([]string{"a", "?"}), inner, 0, 2).AsAny(),
		rapid.Map(rapid.IntRange(0, 1), func(i int) any { return point{Y: 1, X: i} }),
		rapid.Map(
			rapid.SampledFrom(jsonTypes),
			func(s string) any { return map[string]any{"?": s} },
		),
		rapid.Map(rapid.IntRange(0, 1), func(i int) any { return map[string]any{"x": 1, "y": i} }),
	)
}

// formalShaped matches the canonical JSON of an object shaped like a formal:
// one key, "?", whose value is a string. Generated strings need no escapes.
var formalShaped = regexp.MustCompile(`^\{"\?":"[^"\\]*"\}$`)

// jsonOf returns v's canonical JSON encoding. v is encoded, decoded with
// numbers kept as their text, and encoded again, so that object keys are
// sorted. So equal JSON values have equal encodings, except for -0, which no
// generator draws.
func jsonOf(t *rapid.T, v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("json.Marshal(%v) = %v", v, err)
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var exact any
	if err := dec.Decode(&exact); err != nil {
		t.Fatal(err)
	}
	if b, err = json.Marshal(exact); err != nil {
		t.Fatal(err)
	}
	return b
}

// oracleMatch is the specification of matching, written without the
// package's normalization or type switch. Tags must be equal. Literals
// must have equal JSON encodings. A formal's type must name the first byte
// of the value's encoding.
func oracleMatch(t *rapid.T, tmpl Template, tup Tuple) bool {
	if tmpl.Tag != tup.Tag || len(tmpl.Fields) != len(tup.Fields) {
		return false
	}
	for i, want := range tmpl.Fields {
		got := jsonOf(t, tup.Fields[i])
		if f, ok := want.(Formal); ok {
			typ := map[byte]string{
				'n': "null", 't': "boolean", 'f': "boolean",
				'"': "string", '[': "array", '{': "object",
			}[got[0]]
			if f.Type != "" && f.Type != cmp.Or(typ, "number") {
				return false
			}
		} else if !bytes.Equal(jsonOf(t, want), got) {
			return false
		}
	}
	return true
}

// TestMatchingIsJSON checks matching against the oracle on random tuples and
// templates, mostly of equal length.
func TestMatchingIsJSON(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(0, 3).Draw(t, "n")
		tup := Tuple{wireTags.Draw(t, "tag"), rapid.SliceOfN(actual, n, n).Draw(t, "values")}
		tmpl := Template{
			wireTags.Draw(t, "template tag"), rapid.SliceOfN(field, n, n+1).Draw(t, "fields"),
		}
		s := New()
		if err := s.Out(context.Background(), tup); err != nil {
			t.Fatalf("Out(%v) = %v", tup, err)
		}
		_, err := s.Rd(done, tmpl)
		if errors.Is(err, ErrInvalidTemplate) {
			t.Skip("invalid template")
		}
		if got, want := err == nil, oracleMatch(t, tmpl, tup); got != want {
			t.Fatalf("Rd(%v) on %v: matched = %v (err %v), oracle = %v", tmpl, tup, got, err, want)
		}
	})
}

// TestTemplateWire checks that a template means the same in process and
// over the wire. Either it has no wire form and is invalid, or its wire
// form is the array of its tag and fields. In the second case, the wire
// form decodes to a template that is valid exactly when the original is,
// and then compiles to the same template.
func TestTemplateWire(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		tmpl := Template{wireTags.Draw(t, "tag"), rapid.SliceOfN(field, 0, 3).Draw(t, "fields")}
		want, errIn := compile(tmpl)
		b, err := json.Marshal(tmpl)
		if err != nil {
			if !errors.Is(err, ErrInvalidTemplate) || errIn == nil {
				t.Fatalf("json.Marshal(%v) = %v, but compile = %v", tmpl, err, errIn)
			}
			return
		}
		array := jsonOf(t, append([]any{tmpl.Tag}, tmpl.Fields...))
		if !bytes.Equal(jsonOf(t, tmpl), array) {
			t.Fatalf("wire form %s, want the array %s", b, array)
		}
		var wire Template
		if err := json.Unmarshal(b, &wire); err != nil {
			t.Fatal(err)
		}
		got, errWire := compile(wire)
		if (errIn == nil) != (errWire == nil) {
			t.Fatalf(
				"compile(%#v) = %v, but its wire form %s compiles with %v",
				tmpl,
				errIn,
				b,
				errWire,
			)
		}
		if errIn == nil && !reflect.DeepEqual(got, want) {
			t.Fatalf("wire round trip of %s = %#v, want %#v", b, got, want)
		}
	})
}

// TestTupleWire checks that a tuple means the same in process and over the
// wire. Its wire form is the array of its tag and fields. Out accepts both
// the tuple and its decoded wire form exactly when no field is a formal or
// shaped like one. It then stores the same tuple for both.
func TestTupleWire(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		tup := Tuple{wireTags.Draw(t, "tag"), rapid.SliceOfN(field, 0, 3).Draw(t, "fields")}
		b := jsonOf(t, tup)
		if array := jsonOf(t, append([]any{tup.Tag}, tup.Fields...)); !bytes.Equal(b, array) {
			t.Fatalf("wire form %s, want the array %s", b, array)
		}
		var wire Tuple
		if err := json.Unmarshal(b, &wire); err != nil {
			t.Fatal(err)
		}
		shaped := func(v any) bool { return formalShaped.Match(jsonOf(t, v)) }
		actuals := !slices.ContainsFunc(tup.Fields, shaped)
		in, over := New(), New()
		errIn, errWire := in.Out(context.Background(), tup), over.Out(context.Background(), wire)
		for _, err := range []error{errIn, errWire} {
			if (err == nil) != actuals || err != nil && !errors.Is(err, ErrInvalidTuple) {
				t.Fatalf("Out of %s: in process %v, from the wire %v; "+
					"want success iff no field is a formal (%v)", b, errIn, errWire, actuals)
			}
		}
		if !actuals {
			return
		}
		all := Template{Tag: tup.Tag, Fields: slices.Repeat([]any{Any}, len(tup.Fields))}
		gotIn, errIn := in.Rd(done, all)
		gotWire, errWire := over.Rd(done, all)
		if err := errors.Join(errIn, errWire); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(gotIn, gotWire) {
			t.Fatalf("stored %#v in process, %#v from the wire", gotIn, gotWire)
		}
	})
}

var (
	tags = rapid.SampledFrom([]string{"a", "b"})
	// wireTags include invalid UTF-8, which JSON makes valid.
	wireTags = rapid.SampledFrom([]string{"a", "b", "\xff", "a\xe2\x82"})
	ttls     = rapid.Map(
		rapid.IntRange(1, 60),
		func(n int) time.Duration { return time.Duration(n) * time.Second },
	)
)

// machine is a model of a Space. It holds the stored tuples in arrival
// order, matched with oracleMatch. It also holds the live leases, every
// lease issued, and counts of the tuples written and of those removed by In
// or Finish. Each tuple holds its arrival number as field 0, so sorting
// restores a returned tuple's place. Its exported methods are the actions
// of [TestStateMachine]. Each draws all it needs before changing anything,
// since rapid abandons an action whose draw fails, such as a filter that
// finds no value.
type machine struct {
	s             *Space
	stored        []Tuple
	leased        map[string]*lease
	ids           []string
	written, gone int
}

type lease struct {
	tuple   Tuple
	expires time.Time
}

// TestStateMachine runs random operations against a Space and the model,
// in a synctest bubble so that the Sleep action costs no real time. Every
// result must equal the model's.
func TestStateMachine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		rapid.SyncTest(t, func(t *rapid.T) {
			t.Repeat(rapid.StateMachineActions(&machine{
				s:      New(),
				leased: make(map[string]*lease),
			}))
		})
	})
}

// expire is what every operation does first.
func (m *machine) expire() {
	for id, l := range m.leased {
		if !time.Now().Before(l.expires) {
			delete(m.leased, id)
			m.stored = append(m.stored, l.tuple)
		}
	}
	slices.SortFunc(m.stored, func(a, b Tuple) int {
		return cmp.Compare(a.Fields[0].(float64), b.Fields[0].(float64))
	})
}

func (m *machine) Out(t *rapid.T) {
	tup := Tuple{tags.Draw(t, "tag"), []any{m.written + 1, actual.Draw(t, "value")}}
	if err := m.s.Out(context.Background(), tup); err != nil {
		t.Fatalf("Out(%v) = %v", tup, err)
	}
	m.written++
	norm, err := viaJSON(tup)
	if err != nil {
		t.Fatal(err)
	}
	m.expire()
	m.stored = append(m.stored, norm)
}

// Match runs Rd, In, Rdp, Inp or Take, on a template drawn mostly from
// stored tuples' fields so that matches, often several, are likely.
func (m *machine) Match(t *rapid.T) {
	ids, values := []any{m.written + 1}, []any{nil} // Unmatched, if nothing is stored.
	for _, tup := range m.stored {
		ids, values = append(ids, tup.Fields[0]), append(values, tup.Fields[1])
	}
	tmpl := Template{Tag: tags.Draw(t, "tag"), Fields: []any{
		rapid.OneOf(rapid.Just[any](Any), rapid.SampledFrom(ids)).Draw(t, "id"),
		rapid.OneOf(rapid.Just[any](Any), rapid.SampledFrom(values), field).Draw(t, "value"),
	}}
	ops := []string{"Rd", "In", "Rdp", "Inp", "Take"}
	op, ttl := rapid.SampledFrom(ops).Draw(t, "op"), ttls.Draw(t, "ttl")
	run := func() (got Tuple, l Lease, err error) {
		found := true
		switch op {
		case "Rd":
			got, err = m.s.Rd(done, tmpl)
		case "In":
			got, err = m.s.In(done, tmpl)
		case "Rdp":
			got, found, err = m.s.Rdp(context.Background(), tmpl)
		case "Inp":
			got, found, err = m.s.Inp(context.Background(), tmpl)
		default:
			l, err = m.s.Take(done, tmpl, ttl)
			got = l.Tuple
		}
		if err == nil && !found {
			err = context.Canceled // As Rd and In report none, under done.
		}
		return got, l, err
	}
	if _, err := compile(tmpl); err != nil { // Validity rules are tested apart.
		if _, _, err := run(); !errors.Is(err, ErrInvalidTemplate) {
			t.Fatalf("%s(%v) = %v, want ErrInvalidTemplate", op, tmpl, err)
		}
		return
	}
	m.expire()
	i := slices.IndexFunc(m.stored, func(tup Tuple) bool { return oracleMatch(t, tmpl, tup) })
	got, l, err := run()
	if (err == nil) != (i >= 0) {
		t.Fatalf("%s(%v) = %v, model found = %v", op, tmpl, err, i >= 0)
	}
	if i < 0 {
		return
	}
	if want := m.stored[i]; !bytes.Equal(jsonOf(t, got), jsonOf(t, want)) {
		t.Fatalf("%s(%v) = %v, want the oldest match %v", op, tmpl, got, want)
	}
	switch op {
	case "In", "Inp":
		m.gone++
	case "Take":
		if want := time.Now().Add(ttl); !l.Expires.Equal(want) || slices.Contains(m.ids, l.ID) {
			t.Fatalf(
				"Take = lease %s expiring %v, want a new id expiring %v",
				l.ID,
				l.Expires,
				want,
			)
		}
		m.leased[l.ID] = &lease{m.stored[i], l.Expires}
		m.ids = append(m.ids, l.ID)
	}
	if op != "Rd" && op != "Rdp" {
		m.stored = slices.Delete(m.stored, i, i+1)
	}
}

// End renews, finishes or releases a lease, live or not.
func (m *machine) End(t *rapid.T) {
	if len(m.ids) == 0 {
		t.Skip("no leases")
	}
	id := rapid.SampledFrom(m.ids).Draw(t, "lease")
	op := rapid.SampledFrom([]string{"Renew", "Finish", "Release"}).Draw(t, "op")
	ttl := ttls.Draw(t, "ttl")
	m.expire()
	l, live := m.leased[id]
	var err error
	switch op {
	case "Renew":
		_, err = m.s.Renew(context.Background(), id, ttl)
	case "Finish":
		err = m.s.Finish(context.Background(), id)
	case "Release":
		err = m.s.Release(context.Background(), id)
	}
	if live && err != nil || !live && !errors.Is(err, ErrUnknownLease) {
		t.Fatalf("%s(%s) = %v, model live = %v", op, id, err, live)
	}
	switch {
	case !live:
	case op == "Renew":
		l.expires = time.Now().Add(ttl)
	case op == "Finish":
		delete(m.leased, id)
		m.gone++
	case op == "Release":
		delete(m.leased, id)
		m.stored = append(m.stored, l.tuple)
		m.expire() // Re-sort.
	}
}

func (m *machine) Sweep(*rapid.T) { m.s.Sweep(); m.expire() }

// Sleep advances the bubble's clock. Expiry happens at the next operation.
func (m *machine) Sleep(t *rapid.T) {
	time.Sleep(time.Duration(rapid.IntRange(0, 90).Draw(t, "seconds")) * time.Second)
}

// Check verifies conservation and expiry against the space's internals.
func (m *machine) Check(t *rapid.T) {
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	// Conservation. Each tuple not removed by In or Finish is stored or
	// leased, exactly once.
	held := make(map[float64]bool)
	hold := func(tup Tuple) {
		id := tup.Fields[0].(float64)
		if held[id] {
			t.Fatalf("tuple %v is held twice", id)
		}
		held[id] = true
	}
	for sh, tuples := range m.s.stored {
		if tuples.Len() == 0 {
			t.Fatalf("shape %v is kept with no tuples", sh)
		}
		for e := range tuples.Ascend {
			if got := (shape{e.tuple.Tag, len(e.tuple.Fields)}); got != sh {
				t.Fatalf("tuple %v of shape %v is stored with shape %v", e.tuple, got, sh)
			}
			hold(e.tuple)
		}
	}
	for _, l := range m.s.leased {
		hold(l.tuple)
	}
	// The expiry tree holds exactly the leases, soonest first.
	if m.s.expiry.Len() != len(m.s.leased) {
		t.Fatalf("expiry tree holds %d leases, the lease map %d", m.s.expiry.Len(), len(m.s.leased))
	}
	for l := range m.s.expiry.Ascend {
		if m.s.leased[l.id] != l {
			t.Fatalf("expiry tree holds lease %s, which the lease map does not", l.id)
		}
	}
	if len(held) != m.written-m.gone {
		t.Fatalf(
			"space holds %d tuples, want %d written less %d removed",
			len(held),
			m.written,
			m.gone,
		)
	}
	// Expiry. No lease that the model has ended or expired is held.
	for id := range m.s.leased {
		if m.leased[id] == nil {
			t.Fatalf("lease %s is held, but the model has ended or expired it", id)
		}
	}
}

// TestEqualIsDeepEqual checks that equal, which matching uses, agrees with
// reflect.DeepEqual on normalized values, drawn from small domains so that
// equal pairs are common.
func TestEqualIsDeepEqual(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		a, err := viaJSON(jsonValue.Draw(t, "a"))
		if err != nil {
			t.Skip("no exact JSON form")
		}
		b, err := viaJSON(jsonValue.Draw(t, "b"))
		if err != nil {
			t.Skip("no exact JSON form")
		}
		for _, p := range [][2]any{{a, b}, {a, a}, {b, a}} {
			if got, want := equal(p[0], p[1]), reflect.DeepEqual(p[0], p[1]); got != want {
				t.Fatalf("equal(%#v, %#v) = %v, reflect.DeepEqual = %v", p[0], p[1], got, want)
			}
		}
	})
}

// TestCloneIsACopy checks that the copy Rd, In and Take return of a stored
// tuple equals the tuple's normal form and shares no memory with it.
func TestCloneIsACopy(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		tup, err := viaJSON(Tuple{"p", rapid.SliceOfN(actual, 0, 3).Draw(t, "fields")})
		if err != nil {
			t.Skip("no exact JSON form")
		}
		c := tup.clone()
		if !reflect.DeepEqual(c, tup) {
			t.Fatalf("clone of %#v = %#v", tup, c)
		}
		before := jsonOf(t, tup)
		scramble(c.Fields)
		if after := jsonOf(t, tup); !bytes.Equal(after, before) {
			t.Fatalf("changing a clone changed the original from %s to %s", before, after)
		}
	})
}

// scramble overwrites every element of every array and object within v.
func scramble(v any) {
	switch v := v.(type) {
	case []any:
		for i, e := range v {
			scramble(e)
			v[i] = "scrambled"
		}
	case map[string]any:
		for k, e := range v {
			scramble(e)
			v[k] = "scrambled"
		}
	}
}

// values holds two values of each JSON type but null, which has one, so
// that whether a template covers, overlaps or allows another over them is
// whether it does over all values. The strings are names, for Me.
var values = []any{nil, true, false, 1.0, 2.0, "ann", "bob"}

// TestTemplateAlgebra checks Covers and Overlaps against the space's own
// matching, over every tuple of the templates' shape on values.
func TestTemplateAlgebra(t *testing.T) {
	field := policyField(false)
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(0, 2).Draw(t, "arity")
		p := Template{"a", rapid.SliceOfN(field, n, n).Draw(t, "p")}
		q := Template{
			rapid.SampledFrom([]string{"a", "a", "b"}).Draw(t, "tag"),
			rapid.SliceOfN(field, n, n+rapid.IntRange(0, 1).Draw(t, "longer")).Draw(t, "q"),
		}
		if rapid.IntRange(0, 9).Draw(t, "invalid") == 0 && n > 0 {
			q.Fields[0] = Formal{Type: "bogus"}
		}
		cp, errP := compile(p)
		cq, errQ := compile(q)
		covers, overlaps := errP == nil && errQ == nil, false
		if covers {
			for _, tup := range tuples(q.Tag, len(q.Fields)) {
				inP, inQ := matches(cp, tup), matches(cq, tup)
				covers = covers && (!inQ || inP)
				overlaps = overlaps || inP && inQ
			}
		}
		if p.Covers(q) != covers || p.Overlaps(q) != overlaps {
			t.Fatalf(
				"%v covers %v: %v, overlaps: %v; want %v, %v",
				p,
				q,
				p.Covers(q),
				p.Overlaps(q),
				covers,
				overlaps,
			)
		}
	})
}

// tuples returns every tuple of tag with n fields from values.
func tuples(tag string, n int) []Tuple {
	all := []Tuple{{tag, []any{}}}
	for range n {
		var next []Tuple
		for _, t := range all {
			for _, v := range values {
				next = append(next, Tuple{tag, append(cloneSlice(t.Fields), v)})
			}
		}
		all = next
	}
	return all
}
