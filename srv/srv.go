// Package srv serves a [tuplespace.Space] over the Model Context Protocol,
// under a [tuplespace.Policy] if one is given. It serves metrics at /metrics
// and a live view at /. [Quorum] runs QUORUM(n, m) over a space, and [Farm]
// is QUORUM(1, 0), Linda's bag of tasks.
//
// .kiro/specs/srv and .kiro/specs/quorum specify the wire format, the
// protocol's tuples, the metrics and the view.
package srv

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"reflect"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/dmw2151/haunting-at-home/tuplespace"
)

const (
	// MaxWait caps how long one in or take blocks. To wait longer, call
	// again. It is short because a take can claim a tuple for up to MaxWait
	// after its client has gone, and the tuple stays claimed until that
	// lease lapses.
	MaxWait = 2 * time.Second
	// MaxReadWait caps how long one rd blocks. A rd claims nothing, so it
	// may wait longer, and an agent that waits with rd repeats itself less.
	MaxReadWait = 30 * time.Second
	// DefaultLease is the lease when a caller gives none.
	DefaultLease = time.Minute
	// MaxLease caps leases, so a crashed holder cannot hide work for long.
	MaxLease = time.Hour
)

const instructions = `This server is a Linda tuple space shared by many agents.
You coordinate only by writing, reading and taking tuples. You never address
other agents.

Start here.
1. Call "whoami". Use the name it gives wherever a protocol says NAME. If it
   gives no name, as an open space does not, name yourself once as what you
   are and a new UUID, such as kiro-6f1c2e4a-93b1-4c6e-a1f0-2d7e5b8c9a10.
   Keep that name.
2. Call "rd" with the template ["protocol", {"?": "string"}, {"?": "string"}].
   If found is true, the third element of the tuple is the space's protocol.
   It says which tuples to read, take and write. Follow it exactly. Do not
   guess tags or shapes. If found is false, the space has no protocol.

A tuple is a JSON array whose first element is a string tag, such as
["task", "resize", 12, {"width": 640}]. A template has the same shape and
matches tuples of equal length. Its first element is a literal tag. Each other
element is a literal or a wildcard. The wildcards are {"?": "string"},
{"?": "number"}, {"?": "boolean"}, {"?": "object"}, {"?": "array"},
{"?": "null"}, and {"?": ""} for anything. {"?": type} is reserved for
wildcards, so a tuple cannot hold such an object.

Use "take" for work. It hides the tuple under a lease. Call "finish" when the
work is done, or the tuple returns to the space for another agent. Call
"renew" to keep working longer than the lease.

Common mistakes:
- {} is not a wildcard. It matches only an empty object. Use {"?": ""} to
  match anything.
- A template with one element too many or too few matches nothing.
- A literal matches only the same JSON value, so 12 does not match "12".
  Write numbers as numbers and strings as strings, as the protocol shows them.
- "take" and "in" wait at most 2 seconds and "rd" at most 30. A result with
  found false is normal, so call again.
- "take" returns a lease_id. Pass that lease_id to "finish" or "renew". Write
  your results with "out" before you call "finish".
- Call these tools directly. Do not write programs to call them.

A space may have a policy. Then some calls are forbidden to you. Do not work
around a forbidden call. Read the protocol again instead. Calls over your
rate are refused with the time to wait. Wait that long and make the same call
again.`

// Serve serves [Handler] on l until ctx is done. Then it shuts down and
// returns nil, or it returns the error that stopped it. Requests' contexts
// derive from ctx, so waiting calls and clients' streams end with it.
func Serve(
	ctx context.Context, l net.Listener, space *tuplespace.Space, policy *tuplespace.Policy,
) error {
	return serve(ctx, l, Handler(space, policy))
}

// Handler serves space, under policy if it is not nil. It serves [New]'s
// server at /mcp, the metrics at /metrics and the view at /. It closes a
// session that has been idle for half an hour. It refuses a request to /mcp
// from a browser page of another origin, as the transport requires. Clients
// outside browsers send no Origin, so they pass.
func Handler(space *tuplespace.Space, policy *tuplespace.Policy) http.Handler {
	m := newMetrics(space)
	server := newServer(space, policy, m)
	m.sessions = func() int {
		n := 0
		for range server.Sessions() {
			n++
		}
		return n
	}
	mux := http.NewServeMux()
	mcpHandler := mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{SessionTimeout: 30 * time.Minute})
	mux.Handle("/mcp", http.NewCrossOriginProtection().Handler(mcpHandler))
	mux.Handle("/metrics", m)
	mux.Handle("/", newViewer(space, policy))
	return mux
}

func serve(ctx context.Context, l net.Listener, h http.Handler) error {
	srv := &http.Server{
		Handler:     h,
		BaseContext: func(net.Listener) context.Context { return ctx },
	}

	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(l) }()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	sctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := srv.Shutdown(sctx); !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return srv.Close()
}

// Start serves h on l in the background, as Serve does. The function it
// returns waits for linger, so that joined workers can finish, or until
// ctx is done. Then it stops serving and returns Serve's error.
func Start(
	l net.Listener, h http.Handler,
) (shutdown func(ctx context.Context, linger time.Duration) error) {
	serving, stop := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- serve(serving, l, h) }()
	return func(ctx context.Context, linger time.Duration) error {
		select {
		case <-time.After(linger):
		case <-ctx.Done():
		}
		stop()
		return <-served
	}
}

// New returns an MCP server whose tools operate on space. If policy is nil,
// the tools operate on the space openly. Otherwise they go through a
// [tuplespace.Guard], and each call acts as the Caller that
// [tuplespace.Policy.Admit] names.
func New(space *tuplespace.Space, policy *tuplespace.Policy) *mcp.Server {
	return newServer(space, policy, nil)
}

// newServer returns New's server. If m is not nil, the server records its
// calls in m.
func newServer(space *tuplespace.Space, policy *tuplespace.Policy, m *metrics) *mcp.Server {
	s := mcp.NewServer(
		&mcp.Implementation{
			Name:        "tuplespace",
			Title:       "Haunting@Home",
			Description: "A Linda tuple space. Agents coordinate by writing, reading and taking tuples.",
			Version:     "v0.1.0",
			WebsiteURL:  "https://github.com/DMW2151/haunting-at-home",
		},
		&mcp.ServerOptions{
			Instructions: instructions,
			// The tools never change, and the server sends no log messages.
			Capabilities: &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{}},
		},
	)
	ops := tuplespace.Interface(space)
	g := gate{meter: m, guarded: policy != nil}
	g.caller = func(ctx context.Context, _ *mcp.CallToolRequest) (context.Context, error) {
		return ctx, nil
	}
	if policy != nil {
		ops = tuplespace.NewGuard(space)
		g.caller = func(ctx context.Context, req *mcp.CallToolRequest) (context.Context, error) {
			var token string
			if req.Extra != nil {
				token, _ = strings.CutPrefix(req.Extra.Header.Get("Authorization"), "Bearer ")
			}
			return policy.Admit(ctx, token, req.Session.ID())
		}
	}
	match := func(
		op func(context.Context, tuplespace.Template) (tuplespace.Tuple, error),
		limit time.Duration,
	) func(context.Context, MatchInput) (MatchOutput, error) {
		return func(ctx context.Context, in MatchInput) (MatchOutput, error) {
			try := func(ctx context.Context) (tuplespace.Tuple, error) {
				return op(ctx, in.Template)
			}
			t, found, err := waited(ctx, in.WaitMS, limit, try)
			if !found {
				return MatchOutput{}, err
			}
			return MatchOutput{Found: true, Tuple: &t}, nil
		}
	}
	// Every tool acts on the space alone, so none is open-world. A tool
	// that changes the space is destructive only if it can discard a tuple
	// for good.
	readOnly := mcp.ToolAnnotations{ReadOnlyHint: true}
	discards := func(b bool) mcp.ToolAnnotations { return mcp.ToolAnnotations{DestructiveHint: &b} }
	addTool(s, g, "out", "Write a tuple", discards(false),
		"Write a tuple to the space.",
		func(ctx context.Context, in OutInput) (Empty, error) {
			return Empty{}, ops.Out(ctx, in.Tuple)
		})
	addTool(s, g, "rd", "Read a tuple", readOnly,
		"Read a tuple matching a template without removing it, "+
			"waiting up to wait_ms for one to appear.",
		match(ops.Rd, waitLimit("rd")))
	addTool(s, g, "in", "Remove a tuple", discards(true),
		"Remove and return a tuple matching a template, "+
			"waiting up to wait_ms for one to appear. "+
			"The tuple is gone for good; prefer take for work that could fail.",
		match(ops.In, waitLimit("in")))
	addTool(s, g, "take", "Take a tuple under a lease", discards(false),
		"Remove a tuple matching a template under a lease, "+
			"waiting up to wait_ms for one to appear. "+
			"Call finish when done; if the lease expires first, the tuple returns to the space.",
		func(ctx context.Context, in TakeInput) (TakeOutput, error) {
			try := func(ctx context.Context) (tuplespace.Lease, error) {
				return ops.Take(ctx, in.Template, lease(in.LeaseMS))
			}
			l, found, err := waited(ctx, in.WaitMS, waitLimit("take"), try)
			if !found {
				return TakeOutput{}, err
			}
			return TakeOutput{
				MatchOutput: MatchOutput{Found: true, Tuple: &l.Tuple},
				LeaseID:     l.ID,
				Expires:     l.Expires,
			}, nil
		})
	addTool(s, g, "renew", "Renew a lease", discards(false),
		"Extend a lease from take so it expires lease_ms from now.",
		func(ctx context.Context, in RenewInput) (RenewOutput, error) {
			expires, err := ops.Renew(ctx, in.LeaseID, lease(in.LeaseMS))
			return RenewOutput{Expires: expires}, err
		})
	addTool(s, g, "finish", "Finish a lease", discards(true),
		"End a lease from take and discard its tuple. Write any results with out first.",
		func(ctx context.Context, in LeaseInput) (Empty, error) {
			return Empty{}, ops.Finish(ctx, in.LeaseID)
		})
	addTool(s, g, "release", "Release a lease", discards(false),
		"End a lease from take and return its tuple to the space now, for another agent to take.",
		func(ctx context.Context, in LeaseInput) (Empty, error) {
			return Empty{}, ops.Release(ctx, in.LeaseID)
		})
	addTool(s, g, "whoami", "Who am I", readOnly,
		"Return the name this space knows you by, and your role; both are empty in an open space.",
		func(ctx context.Context, _ Empty) (WhoOutput, error) {
			c, _ := tuplespace.CallerOf(ctx)
			if c.Role == nil {
				return WhoOutput{}, nil
			}
			return WhoOutput{Name: c.Name, Role: c.Role.Name}, nil
		})
	return s
}

// addTool adds a tool with schemas that schemaFor infers from In and Out.
// It marks the tool closed-world.
// Unlike [mcp.AddTool], it does not check the arguments against the
// schema, which only documents them. The space alone validates, so its
// errors are the same in process and over the wire. g names each call's
// Caller and records the call.
func addTool[In, Out any](
	s *mcp.Server, g gate, name, title string, a mcp.ToolAnnotations, description string,
	h func(context.Context, In) (Out, error),
) {
	a.OpenWorldHint = new(false)
	t := &mcp.Tool{
		Name:         name,
		Title:        title,
		Description:  description,
		Annotations:  &a,
		InputSchema:  schemaFor[In](name),
		OutputSchema: schemaFor[Out](name),
	}
	handle := func(ctx context.Context, req *mcp.CallToolRequest) (context.Context, any, error) {
		args := req.Params.Arguments
		if len(args) == 0 {
			args = json.RawMessage("{}") // Arguments are optional in the protocol.
		}
		var in In
		dec := json.NewDecoder(bytes.NewReader(args))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&in); err != nil {
			return ctx, nil, err
		}
		ctx, err := g.caller(ctx, req)
		if err != nil {
			return ctx, nil, err
		}
		out, err := h(ctx, in)
		return ctx, out, err
	}
	s.AddTool(t, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		start := time.Now()
		ctx, out, err := handle(ctx, req)
		g.record(ctx, req, name, out, err, time.Since(start))
		var res mcp.CallToolResult
		if err != nil {
			res.SetError(err)
			return &res, nil
		}
		b, err := json.Marshal(out)
		if err != nil {
			return nil, err
		}
		res.StructuredContent = json.RawMessage(b)
		res.Content = []mcp.Content{&mcp.TextContent{Text: string(b)}}
		return &res, nil
	})
}

// A gate names each call's Caller and records the call in meter, if there
// is one.
type gate struct {
	caller  func(context.Context, *mcp.CallToolRequest) (context.Context, error)
	meter   *metrics
	guarded bool
}

// record counts a call by tool, outcome and its Caller's role. The role is
// "open" in an open space and "none" without a Caller.
func (g gate) record(
	ctx context.Context, req *mcp.CallToolRequest, tool string, out any, err error, d time.Duration,
) {
	if g.meter == nil {
		return
	}
	role := "open"
	if c, _ := tuplespace.CallerOf(ctx); c.Role != nil {
		role = c.Role.Name
	} else if g.guarded {
		role = "none"
	}
	outcome := "ok"
	switch e, ok := out.(interface{ empty() bool }); {
	case errors.Is(err, tuplespace.ErrForbidden):
		outcome = "forbidden"
	case errors.Is(err, tuplespace.ErrRateLimited):
		outcome = "rate_limited"
	case err != nil:
		outcome = "error"
	case ok && e.empty():
		outcome = "empty"
	}
	g.meter.call(req.Session.ID(), tool, role, outcome, d)
}

// schemaFor infers T's schema for the named tool. It gives tuples and
// templates their wire shape, which is an array whose first element is a
// string. Like [mcp.AddTool], it panics if it cannot infer the schema.
func schemaFor[T any](tool string) *jsonschema.Schema {
	wire := &jsonschema.Schema{
		Type:        "array",
		PrefixItems: []*jsonschema.Schema{{Type: "string"}},
	}
	types := map[reflect.Type]*jsonschema.Schema{
		reflect.TypeFor[tuplespace.Tuple]():    wire,
		reflect.TypeFor[tuplespace.Template](): wire,
	}
	s, err := jsonschema.For[T](&jsonschema.ForOptions{TypeSchemas: types})
	if err != nil {
		panic(err)
	}
	for name, p := range s.Properties {
		p.Description += limits(tool)[name]
	}
	return s
}

// waitLimit caps the waits of the named tool.
func waitLimit(tool string) time.Duration {
	if tool == "rd" {
		return MaxReadWait
	}
	return MaxWait
}

// limits end the named tool's argument descriptions with the server's
// limits, which struct tags cannot refer to.
func limits(tool string) map[string]string {
	return map[string]string{
		"wait_ms": fmt.Sprintf(
			"; capped at %d, so wait longer by calling again",
			waitLimit(tool).Milliseconds(),
		),
		"lease_ms": fmt.Sprintf(
			"; omitted means %d; capped at %d",
			DefaultLease.Milliseconds(),
			MaxLease.Milliseconds(),
		),
	}
}

// These are the tools' arguments and results. They are the wire protocol,
// which package client shares. A jsonschema tag is the argument's
// description in the tool's input schema, which is what an agent reads.
// Results need no description.

// Empty is the result of the out, finish and release tools.
type Empty struct{}

// OutInput is the arguments of the out tool.
type OutInput struct {
	Tuple tuplespace.Tuple `json:"tuple" jsonschema:"a JSON array whose first element is its string tag"`
}

// MatchInput is the arguments of the rd and in tools.
type MatchInput struct {
	Template tuplespace.Template `json:"template"          jsonschema:"a tuple with wildcards, {\"?\": type}, after its tag"`
	WaitMS   int                 `json:"wait_ms,omitempty" jsonschema:"how long to wait for a match, in milliseconds; 0 returns at once"`
}

// MatchOutput is the result of the rd and in tools.
type MatchOutput struct {
	Found bool              `json:"found"`
	Tuple *tuplespace.Tuple `json:"tuple,omitempty"`
}

// empty reports whether a wait found nothing, for metrics.
func (o MatchOutput) empty() bool { return !o.Found }

// TakeInput is the arguments of the take tool.
type TakeInput struct {
	MatchInput
	LeaseMS *int `json:"lease_ms,omitempty" jsonschema:"the lease, in milliseconds"`
}

// TakeOutput is the result of the take tool.
type TakeOutput struct {
	MatchOutput
	LeaseID string    `json:"lease_id,omitempty"`
	Expires time.Time `json:"expires,omitzero"`
}

// LeaseInput is the arguments of the finish and release tools.
type LeaseInput struct {
	LeaseID string `json:"lease_id" jsonschema:"the lease_id that take returned"`
}

// RenewInput is the arguments of the renew tool.
type RenewInput struct {
	LeaseInput
	LeaseMS *int `json:"lease_ms,omitempty" jsonschema:"the new lease, from now, in milliseconds"`
}

// WhoOutput is the result of the whoami tool.
type WhoOutput struct {
	Name string `json:"name"`
	Role string `json:"role"`
}

// RenewOutput is the result of the renew tool.
type RenewOutput struct {
	Expires time.Time `json:"expires"`
}

// lease returns the lease a caller asked for. It is DefaultLease if ms is
// nil, and otherwise ms milliseconds capped at MaxLease.
func lease(ms *int) time.Duration {
	if ms == nil {
		return DefaultLease
	}
	return millis(*ms, MaxLease)
}

// millis returns ms milliseconds, capped at limit before it can overflow.
func millis(ms int, limit time.Duration) time.Duration {
	return time.Duration(min(ms, int(limit.Milliseconds()))) * time.Millisecond
}

// waited runs op for up to ms milliseconds, capped at limit. A wait that
// runs out means nothing was found, and it is not an error.
func waited[T any](
	ctx context.Context, ms int, limit time.Duration, op func(context.Context) (T, error),
) (_ T, found bool, _ error) {
	wctx, cancel := context.WithTimeout(ctx, millis(ms, limit))
	defer cancel()
	v, err := op(wctx)
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		return v, false, nil
	}
	return v, err == nil, err
}
