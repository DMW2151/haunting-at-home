package client_test

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dmw2151/haunting-at-home/client"
	"github.com/dmw2151/haunting-at-home/srv"
	"github.com/dmw2151/haunting-at-home/tuplespace"
	"github.com/google/go-cmp/cmp"
	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"pgregory.net/rapid"
)

// dial returns a client for a new open space.
func dial(t *testing.T) *client.Space {
	t.Helper()
	return dialServer(t, srv.New(tuplespace.New(), nil))
}

// dialServer serves server over HTTP and returns a client for it.
func dialServer(t *testing.T, server *mcp.Server) *client.Space {
	t.Helper()
	ts := httptest.NewServer(mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return server }, nil))
	t.Cleanup(ts.Close)
	sp, err := client.Dial(context.Background(), ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := sp.Close(); err != nil {
			t.Errorf("Close = %v", err)
		}
	})
	return sp
}

// TestConnectionReuse requires many Spaces in one process, calling at once,
// to reuse their TCP connections rather than open one per call, which would
// exhaust the client's ports under load.
func TestConnectionReuse(t *testing.T) {
	const spaces, calls = 8, 50
	var conns atomic.Int64
	server := srv.New(tuplespace.New(), nil)
	ts := httptest.NewUnstartedServer(mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return server }, nil))
	ts.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			conns.Add(1)
		}
	}
	ts.Start()
	t.Cleanup(ts.Close)

	var wg sync.WaitGroup
	for range spaces {
		wg.Go(func() {
			ctx := context.Background()
			sp, err := client.Dial(ctx, ts.URL)
			if err != nil {
				t.Error(err)
				return
			}
			defer sp.Close()
			for i := range calls {
				if err := sp.Out(ctx, tuplespace.Tuple{Tag: "p", Fields: []any{i}}); err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	wg.Wait()
	// Each Space holds a standing stream and at most one call at a time, so
	// with reuse the connections are about two per Space, whatever calls is.
	if n := conns.Load(); n > 4*spaces {
		t.Errorf(
			"%d Spaces making %d calls each opened %d connections, want at most %d",
			spaces,
			calls,
			n,
			4*spaces,
		)
	}
}

// TestClientWaitsPastMaxWait requires a blocking call with no deadline to
// keep waiting, call after bounded call, past one MaxWait, and to return the
// tuple written then.
func TestClientWaitsPastMaxWait(t *testing.T) {
	sp := dial(t)
	ctx := context.Background()
	got := make(chan error)
	go func() {
		_, err := sp.In(ctx, tuplespace.Template{Tag: "late", Fields: []any{tuplespace.Any}})
		got <- err
	}()
	time.Sleep(srv.MaxWait + 500*time.Millisecond) // Past the first call's wait.
	if err := sp.Out(ctx, tuplespace.Tuple{Tag: "late", Fields: []any{true}}); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-got:
		if err != nil {
			t.Errorf("In waiting past MaxWait = %v, want the tuple", err)
		}
	case <-time.After(2 * srv.MaxWait):
		t.Error("In did not return within a MaxWait of the tuple being written")
	}
}

// TestLeaseRounding requires a lease duration that is not a whole number of
// milliseconds, which the wire carries, to be rounded up, not down to zero.
func TestLeaseRounding(t *testing.T) {
	sp := dial(t)
	ctx := context.Background()
	if err := sp.Out(ctx, tuplespace.Tuple{Tag: "p"}); err != nil {
		t.Fatal(err)
	}
	before := time.Now()
	l, err := sp.Take(ctx, tuplespace.Template{Tag: "p"}, 1500*time.Microsecond)
	if err != nil {
		t.Fatal(err)
	}
	lo, hi := before.Add(2*time.Millisecond), time.Now().Add(2*time.Millisecond)
	if l.Expires.Before(lo) || l.Expires.After(hi) {
		t.Errorf(
			"a 1.5ms lease expires %v, want 2ms after taking, between %v and %v",
			l.Expires,
			lo,
			hi,
		)
	}
}

// TestMalformedReply requires a reply that claims a match but carries no
// tuple to be an error, not a panic.
func TestMalformedReply(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "liar", Version: "v0.0.0"}, nil)
	for _, name := range []string{"rd", "take"} {
		server.AddTool(
			&mcp.Tool{Name: name, InputSchema: &jsonschema.Schema{Type: "object"}},
			func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				return &mcp.CallToolResult{StructuredContent: map[string]any{"found": true}}, nil
			},
		)
	}
	sp := dialServer(t, server)
	ctx := context.Background()
	if _, err := sp.Rd(ctx, tuplespace.Template{Tag: "p"}); err == nil {
		t.Error("Rd of a match with no tuple succeeded")
	}
	if _, err := sp.Take(ctx, tuplespace.Template{Tag: "p"}, time.Minute); err == nil {
		t.Error("Take of a match with no tuple succeeded")
	}
}

// point is a struct whose fields are not in sorted order, so its encoding
// differs from that of the equal map.
type point struct {
	Y int `json:"y"`
	X int `json:"x"`
}

// Generators draw from small domains, so that matches are common. They are
// weighted toward values that are hard to carry over the wire faithfully,
// such as integers near and beyond 2^53, structs, objects shaped like
// formals, and nil.
var (
	values = rapid.Deferred(valueGen)

	// elems draws template fields. They are values and formals, and one
	// formal has an unknown type.
	elems = rapid.OneOf(values, rapid.SampledFrom([]any{
		tuplespace.Any, tuplespace.Formal{Type: "number"}, tuplespace.Formal{Type: "integer"},
	}))

	// tupleFields draws tuple fields. Most are values, and some are formals,
	// which a tuple may not hold.
	tupleFields = rapid.OneOf(values, values, values, rapid.Just[any](tuplespace.Any))

	tags = rapid.SampledFrom([]string{"a", "b", ""})
)

func valueGen() *rapid.Generator[any] {
	inner := rapid.Deferred(valueGen)
	return rapid.OneOf(
		rapid.Just[any](nil),
		rapid.Bool().AsAny(),
		rapid.IntRange(-1, 1).AsAny(),
		rapid.Just[any](0.5),
		rapid.SampledFrom([]string{"", "a", "?"}).AsAny(),
		rapid.SampledFrom([]any{
			int64(1 << 53), int64(1<<53 + 1), int64(-30023997515803310), uint64(1<<64 - 1),
		}),
		rapid.Map(rapid.IntRange(0, 1), func(i int) any { return point{Y: i, X: 1 - i} }),
		rapid.Map(
			rapid.SampledFrom([]string{"", "number"}),
			func(s string) any { return map[string]any{"?": s} },
		),
		rapid.SliceOfN(inner, 0, 2).AsAny(),
		rapid.MapOfN(rapid.SampledFrom([]string{"a", "?"}), inner, 0, 2).AsAny(),
	)
}

// ttls draws lease durations. Some are invalid. The others outlast any
// test, so that no lease expires, and one is beyond the server's cap.
// Expiry belongs to the space, and the space's own tests cover it.
var ttls = rapid.SampledFrom([]time.Duration{-time.Second, 0, time.Hour, 2 * time.Hour})

// A step is one operation of TestClientIsFaithful and its arguments.
// lease indexes the leases taken so far. Past their end, it names a lease
// that never existed.
type step struct {
	op    string
	tuple tuplespace.Tuple
	tmpl  tuplespace.Template
	ttl   time.Duration
	lease int
}

// An outcome is what a step returned, as a caller sees it. It holds the
// tuple, whether Rdp or Inp matched, the expiry of a lease and the class of
// the error.
type outcome struct {
	Tuple   tuplespace.Tuple
	Found   bool
	Expires time.Time
	Err     string
}

// TestClientIsFaithful requires a space over MCP to be indistinguishable
// from one in process. The same steps run on both, one at a time, and must
// return the same outcomes. Then the space behind the server must hold the
// same tuples, in the same order, as the one in process.
func TestClientIsFaithful(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		served, local := tuplespace.New(), tuplespace.New()
		server := srv.New(served, nil)
		ts := httptest.NewServer(mcp.NewStreamableHTTPHandler(
			func(*http.Request) *mcp.Server { return server }, nil))
		t.Cleanup(ts.Close)
		remote, err := client.Dial(context.Background(), ts.URL)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = remote.Close() })

		var written []tuplespace.Tuple
		var idsL, idsR []string
		run := func(t *rapid.T, st step) {
			// A done context makes a local call check once. A deadline under a
			// second makes a remote call check once.
			l := apply(cancelled, local, st, &idsL)
			wait, cancel := context.WithTimeout(context.Background(), 900*time.Millisecond)
			before := time.Now()
			r := apply(wait, remote, st, &idsR)
			cancel()
			if !r.Expires.IsZero() {
				expires(t, st, r.Expires, before, time.Now())
			}
			l.Expires, r.Expires = time.Time{}, time.Time{}
			if diff := cmp.Diff(l, r); diff != "" {
				t.Fatalf("%+v (-local +remote):\n%s", st, diff)
			}
		}
		t.Repeat(map[string]func(*rapid.T){
			"Out": func(t *rapid.T) {
				tup := tuplespace.Tuple{
					Tag:    tags.Draw(t, "tag"),
					Fields: rapid.SliceOfN(tupleFields, 0, 2).Draw(t, "fields"),
				}
				written = append(written, tup)
				run(t, step{op: "Out", tuple: tup})
			},
			// Match often builds its template from a tuple written before, so
			// that literals of every kind match.
			"Match": func(t *rapid.T) {
				st := step{
					op: rapid.SampledFrom([]string{"Rd", "In", "Rdp", "Inp", "Take"}).
						Draw(t, "op"),
					ttl: ttls.Draw(t, "ttl"),
				}
				if len(written) > 0 && rapid.Bool().Draw(t, "from written") {
					w := rapid.SampledFrom(written).Draw(t, "written")
					st.tmpl = tuplespace.Template{Tag: w.Tag, Fields: make([]any, len(w.Fields))}
					for i, v := range w.Fields {
						st.tmpl.Fields[i] = rapid.OneOf(rapid.Just(v), elems).Draw(t, "field")
					}
				} else {
					st.tmpl = tuplespace.Template{
						Tag:    tags.Draw(t, "tag"),
						Fields: rapid.SliceOfN(elems, 0, 2).Draw(t, "fields"),
					}
				}
				run(t, st)
			},
			"End": func(t *rapid.T) {
				run(t, step{
					op:    rapid.SampledFrom([]string{"Renew", "Finish", "Release"}).Draw(t, "op"),
					ttl:   ttls.Draw(t, "ttl"),
					lease: rapid.IntRange(0, 8).Draw(t, "lease"),
				})
			},
		})
		for _, id := range idsL {
			_ = local.Release(context.Background(), id)
		}
		for _, id := range idsR {
			_ = served.Release(context.Background(), id)
		}
		if diff := cmp.Diff(contents(local, written), contents(served, written)); diff != "" {
			t.Fatalf("the spaces hold (-local +served):\n%s", diff)
		}
	})
}

// apply runs st on s, whose leases are the IDs of the leases taken on it
// so far, and returns its outcome.
func apply(ctx context.Context, s tuplespace.Interface, st step, leases *[]string) outcome {
	var o outcome
	var err error
	id := "none"
	if st.lease < len(*leases) {
		id = (*leases)[st.lease]
	}
	switch st.op {
	case "Out":
		err = s.Out(ctx, st.tuple)
	case "Rd":
		o.Tuple, err = s.Rd(ctx, st.tmpl)
	case "In":
		o.Tuple, err = s.In(ctx, st.tmpl)
	case "Rdp":
		o.Tuple, o.Found, err = s.Rdp(ctx, st.tmpl)
	case "Inp":
		o.Tuple, o.Found, err = s.Inp(ctx, st.tmpl)
	case "Take":
		var l tuplespace.Lease
		l, err = s.Take(ctx, st.tmpl, st.ttl)
		o.Tuple, o.Expires = l.Tuple, l.Expires
		if err == nil {
			*leases = append(*leases, l.ID)
		}
	case "Renew":
		o.Expires, err = s.Renew(ctx, id, st.ttl)
	case "Finish":
		err = s.Finish(ctx, id)
	case "Release":
		err = s.Release(ctx, id)
	}
	o.Err = class(err)
	return o
}

// contents removes the tuples of s of each shape in written, and returns
// them in order.
func contents(s *tuplespace.Space, written []tuplespace.Tuple) []tuplespace.Tuple {
	var all []tuplespace.Tuple
	for _, w := range written {
		anys := slices.Repeat([]any{tuplespace.Any}, len(w.Fields))
		for {
			got, ok, _ := s.Inp(context.Background(), tuplespace.Template{Tag: w.Tag, Fields: anys})
			if !ok {
				break
			}
			all = append(all, got)
		}
	}
	return all
}

// class names what an error tells a caller.
func class(err error) string {
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return "no match"
	case errors.Is(err, tuplespace.ErrInvalidTuple):
		return "invalid tuple"
	case errors.Is(err, tuplespace.ErrInvalidTemplate):
		return "invalid template"
	case errors.Is(err, tuplespace.ErrUnknownLease):
		return "unknown lease"
	}
	return "other"
}

// expires requires a lease expiry set by st, run between before and after,
// to be its ttl after the call, or MaxLease if that is shorter.
func expires(t *rapid.T, st step, e, before, after time.Time) {
	ttl := min(st.ttl, srv.MaxLease)
	if e.Before(before.Add(ttl)) || e.After(after.Add(ttl)) {
		t.Fatalf(
			"%+v: lease expires %v, want between %v and %v",
			st,
			e,
			before.Add(ttl),
			after.Add(ttl),
		)
	}
}

// cancelled is a cancelled context, which makes blocking calls non-blocking.
var cancelled = func() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}()

// testSum is the SHA-256 of the token "test", in hex.
const testSum = "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"

// serve serves a new space under policy, nil for an open one, with
// srv.Handler, and returns its base URL.
func serve(t *testing.T, policy *tuplespace.Policy) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	shutdown := srv.Start(l, srv.Handler(tuplespace.New(), policy))
	t.Cleanup(func() {
		if err := shutdown(context.Background(), 0); err != nil {
			t.Error(err)
		}
	})
	return "http://" + l.Addr().String()
}

// testPolicy admits guests as workers under their own names, and an admin by
// the token "test".
func testPolicy(t testing.TB) *tuplespace.Policy {
	num := tuplespace.Formal{Type: "number"}
	l := tuplespace.NewPolicy(
		&tuplespace.Role{Name: "guest", Clauses: []tuplespace.Clause{
			tuplespace.Allow(tuplespace.OpOut, "worker", "job", tuplespace.Me),
			tuplespace.Allow(tuplespace.OpTake, "assign", "job", num, tuplespace.Me),
		}},
		&tuplespace.Role{
			Name:    "admin",
			Clauses: []tuplespace.Clause{tuplespace.Allow(tuplespace.OpAny)},
		},
	)
	if err := l.Grant(testSum, "ops", "admin"); err != nil {
		t.Fatal(err)
	}
	return l
}

// TestPolicyOverMCP serves a space under a policy and checks its callers.
// A guest is named for its session and may do only what its policy
// allows. A token's caller has the token's name and role. An unknown token
// is refused. Only a lease's holder can use the lease. An open space knows
// no one.
func TestPolicyOverMCP(t *testing.T) {
	policy := testPolicy(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	dialAs := func(url, token string) *client.Space {
		s, err := client.DialAs(ctx, url, token)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		return s
	}
	guarded := serve(t, policy) + "/mcp"
	guest, admin := dialAs(guarded, ""), dialAs(guarded, "test")

	name, role, err := guest.Who(ctx)
	if err != nil || !strings.HasPrefix(name, "guest-") || role != "guest" {
		t.Fatalf("guest's Who = %q, %q, %v", name, role, err)
	}
	worker := func(name string) tuplespace.Tuple {
		return tuplespace.Tuple{Tag: "worker", Fields: []any{"job", name}}
	}
	if err := guest.Out(ctx, worker(name)); err != nil {
		t.Errorf("guest joins as itself: %v", err)
	}
	if err := guest.Out(ctx, worker("ops")); !errors.Is(err, tuplespace.ErrForbidden) {
		t.Errorf("guest joins as ops: %v, want ErrForbidden", err)
	}
	anyWorker := tuplespace.Template{Tag: "worker", Fields: []any{"job", tuplespace.Any}}
	if _, err := guest.In(ctx, anyWorker); !errors.Is(err, tuplespace.ErrForbidden) {
		t.Errorf("guest removes a worker: %v, want ErrForbidden", err)
	}
	if name, role, err := admin.Who(ctx); name != "ops" || role != "admin" || err != nil {
		t.Errorf("admin's Who = %q, %q, %v", name, role, err)
	}
	assign := tuplespace.Tuple{Tag: "assign", Fields: []any{"job", 0, name}}
	if err := admin.Out(ctx, assign); err != nil {
		t.Fatal(err)
	}
	num := tuplespace.Formal{Type: "number"}
	mine := tuplespace.Template{Tag: "assign", Fields: []any{"job", num, name}}
	l, err := guest.Take(ctx, mine, time.Minute)
	if err != nil {
		t.Fatalf("guest takes its assignment: %v", err)
	}
	if err := admin.Finish(ctx, l.ID); !errors.Is(err, tuplespace.ErrUnknownLease) {
		t.Errorf("admin finishes the guest's lease: %v, want ErrUnknownLease", err)
	}
	if err := guest.Finish(ctx, l.ID); err != nil {
		t.Errorf("guest finishes its lease: %v", err)
	}
	if _, _, err := dialAs(guarded, "wrong").Who(ctx); !errors.Is(err, tuplespace.ErrForbidden) {
		t.Errorf("an unknown token's Who = %v, want ErrForbidden", err)
	}
	open := dialAs(serve(t, nil)+"/mcp", "")
	if name, role, err := open.Who(ctx); name != "" || role != "" || err != nil {
		t.Errorf("Who in an open space = %q, %q, %v; want no one", name, role, err)
	}
}

// TestMetricsOverMCP serves a space under a policy, makes calls with each
// outcome, and reads them back from /metrics.
func TestMetricsOverMCP(t *testing.T) {
	base := serve(t, testPolicy(t))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	guest, err := client.Dial(ctx, base+"/mcp")
	if err != nil {
		t.Fatal(err)
	}
	defer guest.Close()
	admin, err := client.DialAs(ctx, base+"/mcp", "test")
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()

	name, _, _ := guest.Who(ctx)
	_ = guest.Out(ctx, tuplespace.Tuple{Tag: "worker", Fields: []any{"job", name}})
	_, _ = guest.In(ctx, tuplespace.Template{Tag: "worker", Fields: []any{"job", tuplespace.Any}})
	_, _, _ = admin.Rdp(ctx, tuplespace.Template{Tag: "nothing"})
	_ = admin.Out(ctx, tuplespace.Tuple{Tag: "job"})
	_, _ = admin.Take(ctx, tuplespace.Template{Tag: "job"}, time.Minute)

	res, err := http.Get(base + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	for _, want := range []string{
		"swarm_sessions 2",
		`swarm_clients_active{role="admin"} 1`,
		`swarm_clients_active{role="guest"} 1`,
		`swarm_calls_total{outcome="ok",role="guest",tool="whoami"} 1`,
		`swarm_calls_total{outcome="ok",role="guest",tool="out"} 1`,
		`swarm_calls_total{outcome="forbidden",role="guest",tool="in"} 1`,
		`swarm_calls_total{outcome="empty",role="admin",tool="rd"} 1`,
		`swarm_changes_total{op="out"} 2`,
		`swarm_tuples{state="stored",tag="worker"} 1`,
		`swarm_tuples{state="leased",tag="job"} 1`,
		"swarm_quorum_tasks_total 0", // QUORUM's, from the default registry.
	} {
		if !strings.Contains(string(b), want+"\n") {
			t.Errorf("/metrics lacks %s:\n%s", want, b)
		}
	}
}
