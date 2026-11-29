package srv

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dmw2151/haunting-at-home/tuplespace"
	"github.com/google/go-cmp/cmp"
	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// QuorumCounts exports quorumCounts to quorum_test.go, which is in package
// srv_test because it imports client, and client imports srv.
var QuorumCounts = &quorumCounts

// session connects a client over in-memory transports to a server on a new
// space, so that tests can send tool arguments the Go client never sends.
func session(t *testing.T) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	ct, st := mcp.NewInMemoryTransports()
	ss, err := New(tuplespace.New(), nil).Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "v0"}, nil)
	cs, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

// call calls tool with raw JSON arguments and decodes its structured result
// into out, failing t if the call fails or reports an error.
func call(t *testing.T, cs *mcp.ClientSession, tool, args string, out any) {
	t.Helper()
	params := &mcp.CallToolParams{Name: tool, Arguments: json.RawMessage(args)}
	res, err := cs.CallTool(context.Background(), params)
	if err != nil {
		t.Fatalf("%s %s: %v", tool, args, err)
	}
	if res.IsError {
		t.Fatalf("%s %s: tool error %v", tool, args, res.Content)
	}
	b, err := json.Marshal(res.StructuredContent)
	if err == nil {
		err = json.Unmarshal(b, out)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// A waitCase is a call of tool with wait_ms, which must wait want.
type waitCase struct {
	tool, waitMS string
	want         time.Duration
}

// TestWaitCapped requires a call that asks to wait longer than MaxWait, even
// longer than a time.Duration holds, to wait MaxWait. A rd may wait longer.
func TestWaitCapped(t *testing.T) {
	cs := session(t)
	for _, tc := range []waitCase{
		{"in", "9300000000000", MaxWait},
		{"rd", strconv.FormatInt((MaxWait + time.Second).Milliseconds(), 10), MaxWait + time.Second},
	} {
		start := time.Now()
		var out MatchOutput
		call(t, cs, tc.tool, `{"template": ["nothing"], "wait_ms": `+tc.waitMS+`}`, &out)
		if d := time.Since(start); out.Found || d < tc.want || d > tc.want+time.Second {
			t.Errorf("%s waiting %s ms for nothing = found %v after %v, want not found after %v",
				tc.tool, tc.waitMS, out.Found, d, tc.want)
		}
	}
}

// TestDefaultLease requires take and renew without lease_ms to lease for
// DefaultLease, and with a lease past what a time.Duration holds, for
// MaxLease.
func TestDefaultLease(t *testing.T) {
	cs := session(t)
	call(t, cs, "out", `{"tuple": ["p", 1]}`, new(Empty))
	before := time.Now()
	var took TakeOutput
	call(t, cs, "take", `{"template": ["p", {"?": ""}]}`, &took)
	lo, hi := before.Add(DefaultLease), time.Now().Add(DefaultLease)
	if !took.Found || took.Expires.Before(lo) || took.Expires.After(hi) {
		t.Errorf("take without lease_ms = %+v, "+
			"want a lease expiring %v after it, between %v and %v", took, DefaultLease, lo, hi)
	}
	before = time.Now()
	var renewed RenewOutput
	call(t, cs, "renew", `{"lease_id": "`+took.LeaseID+`"}`, &renewed)
	lo, hi = before.Add(DefaultLease), time.Now().Add(DefaultLease)
	if renewed.Expires.Before(lo) || renewed.Expires.After(hi) {
		t.Errorf(
			"renew without lease_ms = %v, want %v from now, between %v and %v",
			renewed.Expires,
			DefaultLease,
			lo,
			hi,
		)
	}
	call(t, cs, "renew", `{"lease_id": "`+took.LeaseID+`", "lease_ms": 9300000000000}`, &renewed)
	if d := time.Until(renewed.Expires); d < MaxLease-time.Minute || d > MaxLease {
		t.Errorf("renew for 300 years expires in %v, want MaxLease (%v)", d, MaxLease)
	}
}

// A limitedArg is an argument of a tool that a limit of the server bounds.
type limitedArg struct {
	tool, arg string
	limit     time.Duration
}

// TestLimitsDescribed requires the description of each wait_ms and lease_ms
// that a client reads to state the limit that bounds it, in milliseconds.
func TestLimitsDescribed(t *testing.T) {
	cs := session(t)
	for _, tc := range []limitedArg{
		{"rd", "wait_ms", MaxReadWait},
		{"in", "wait_ms", MaxWait},
		{"take", "wait_ms", MaxWait},
		{"take", "lease_ms", MaxLease},
		{"renew", "lease_ms", MaxLease},
	} {
		var schema jsonschema.Schema
		for tool, err := range cs.Tools(context.Background(), nil) {
			if err != nil {
				t.Fatal(err)
			}
			if tool.Name != tc.tool {
				continue
			}
			b, err := json.Marshal(tool.InputSchema)
			if err == nil {
				err = json.Unmarshal(b, &schema)
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		want := "capped at " + strconv.FormatInt(tc.limit.Milliseconds(), 10)
		if got := schema.Properties[tc.arg].Description; !strings.Contains(got, want) {
			t.Errorf("%s %s is described as %q, want it to say %q", tc.tool, tc.arg, got, want)
		}
	}
}

// A badCall is a tool's name and arguments it must refuse, as JSON.
type badCall struct{ tool, args string }

// TestBadArguments requires arguments with an unknown field, or of the
// wrong type, to fail as tool errors rather than be ignored or coerced.
func TestBadArguments(t *testing.T) {
	cs := session(t)
	for _, tc := range []badCall{
		{"out", `{"tuple": ["p", 1], "tupel": ["p", 2]}`},
		{"out", `{"tuple": "p"}`},
		{"rd", `{"template": ["p"], "wait_ms": "soon"}`},
		{"in", `{"template": ["p"], "wait": 10}`},
		{"take", `{"template": ["p"], "lease_ms": 1.5}`},
		{"renew", `{"lease_id": 7}`},
		{"finish", `{"lease_id": "x", "force": true}`},
		{"release", `[]`},
	} {
		params := &mcp.CallToolParams{Name: tc.tool, Arguments: json.RawMessage(tc.args)}
		res, err := cs.CallTool(context.Background(), params)
		if err == nil && !res.IsError {
			t.Errorf("%s %s succeeded, want a tool error", tc.tool, tc.args)
		}
	}
}

// A hint is what a tool's annotations tell a client: whether it only reads
// the space, and whether it can discard a tuple for good.
type hint struct{ ReadOnly, Destructive bool }

// TestAdvertised requires the server to advertise only the tools
// capability, and each tool to carry a title and the hints that match what
// it does to the space. No tool is open-world.
func TestAdvertised(t *testing.T) {
	cs := session(t)
	only := &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{}}
	if diff := cmp.Diff(only, cs.InitializeResult().Capabilities); diff != "" {
		t.Errorf("capabilities (-want +got):\n%s", diff)
	}
	want := map[string]hint{
		"out": {}, "rd": {ReadOnly: true}, "in": {Destructive: true}, "take": {},
		"renew": {}, "finish": {Destructive: true}, "release": {}, "whoami": {ReadOnly: true},
	}
	got := map[string]hint{}
	for tool, err := range cs.Tools(context.Background(), nil) {
		if err != nil {
			t.Fatal(err)
		}
		a := tool.Annotations
		if tool.Title == "" || a == nil || a.OpenWorldHint == nil || *a.OpenWorldHint {
			t.Errorf("%s has title %q and annotations %+v, want a title and a closed world",
				tool.Name, tool.Title, a)
			continue
		}
		// The protocol's default for a tool that writes is destructive.
		got[tool.Name] = hint{
			a.ReadOnlyHint,
			!a.ReadOnlyHint && (a.DestructiveHint == nil || *a.DestructiveHint),
		}
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("tool hints (-want +got):\n%s", diff)
	}
}

// TestCrossOrigin requires /mcp to refuse a request from a browser page of
// another origin, and to serve one from a client that sends no Origin.
func TestCrossOrigin(t *testing.T) {
	ts := httptest.NewServer(Handler(tuplespace.New(), nil))
	defer ts.Close()
	const initialize = `{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": ` +
		`{"protocolVersion": "2025-11-25", "capabilities": {}, "clientInfo": {"name": "t", "version": "0"}}}`
	for origin, want := range map[string]int{"https://elsewhere.example": http.StatusForbidden, "": http.StatusOK} {
		req, err := http.NewRequest(http.MethodPost, ts.URL+"/mcp", strings.NewReader(initialize))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if res.StatusCode != want {
			t.Errorf("initialize with Origin %q = %d, want %d", origin, res.StatusCode, want)
		}
	}
}
