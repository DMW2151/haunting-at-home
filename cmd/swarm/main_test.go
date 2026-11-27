package main

import (
	"context"
	"encoding/json"
	"net"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/dmw2151/haunting-at-home/client"
	"github.com/dmw2151/haunting-at-home/tuplespace"
)

// TestServe requires serve to serve a tuple space at /mcp, and to shut down
// cleanly when its context is done, with a client connected and a call
// waiting for a match.
func TestServe(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	served := make(chan error, 1)
	go func() { served <- serve(ctx, l) }()

	sp, err := client.Dial(context.Background(), "http://"+l.Addr().String()+"/mcp")
	if err != nil {
		t.Fatal(err)
	}
	want := tuplespace.Tuple{Tag: "p", Fields: []any{1.0}}
	if err := sp.Out(context.Background(), want); err != nil {
		t.Fatal(err)
	}
	tmpl := tuplespace.Template{Tag: "p", Fields: []any{tuplespace.Any}}
	got, err := sp.Rd(context.Background(), tmpl)
	if diff := cmp.Diff(want, got); err != nil || diff != "" {
		t.Fatalf("Rd = %v (-want +got):\n%s", err, diff)
	}

	waiting := make(chan error, 1)
	go func() {
		_, err := sp.In(context.Background(), tuplespace.Template{Tag: "never"})
		waiting <- err
	}()
	time.Sleep(100 * time.Millisecond) // Let In start waiting.
	cancel()
	if err := <-served; err != nil {
		t.Errorf("serve = %v, want a clean shutdown", err)
	}
	if err := <-waiting; err == nil {
		t.Error("In on a stopped server succeeded")
	}
	// The server has gone, so closing the session may fail, but it must not
	// hang.
	_ = sp.Close()
}

// TestServeSilentConn requires serve to shut down promptly and cleanly while
// a client holds a connection on which it has sent nothing, as a pooling
// HTTP client's spare connection or a TCP health check does.
func TestServeSilentConn(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	served := make(chan error, 1)
	go func() { served <- serve(ctx, l) }()

	c, err := net.Dial("tcp", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	time.Sleep(100 * time.Millisecond) // Let the server accept it.
	start := time.Now()
	cancel()
	if err := <-served; err != nil {
		t.Errorf("serve = %v, want a clean shutdown", err)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("shutdown took %v with a silent connection open, "+
			"want well under net/http's 5s grace for new connections", d)
	}
}

// TestServeSweeps requires the served space to be swept. An in waits 1.9s
// while its tuple's 0.5s lease runs out. The 1s sweep must wake it before
// its wait ends. Every call expires leases first, so only a blocked caller
// shows the sweep.
func TestServeSweeps(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- serve(ctx, l) }()
	defer func() {
		cancel()
		if err := <-served; err != nil {
			t.Errorf("serve = %v", err)
		}
	}()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "v0"}, nil)
	transport := &mcp.StreamableClientTransport{Endpoint: "http://" + l.Addr().String() + "/mcp"}
	cs, err := client.Connect(context.Background(), transport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	tool := func(name, args string) map[string]any {
		t.Helper()
		params := &mcp.CallToolParams{Name: name, Arguments: json.RawMessage(args)}
		res, err := cs.CallTool(context.Background(), params)
		if err != nil || res.IsError {
			t.Fatalf("%s %s = %v, %v", name, args, err, res)
		}
		out, _ := res.StructuredContent.(map[string]any)
		return out
	}
	tool("out", `{"tuple": ["p", 1]}`)
	took := tool("take", `{"template": ["p", {"?": ""}], "lease_ms": 500}`)
	if took["found"] != true {
		t.Fatalf("take = %v, want the tuple", took)
	}
	if got := tool("in", `{"template": ["p", {"?": ""}], "wait_ms": 1900}`); got["found"] != true {
		t.Errorf("in, blocked while the lease ran out = %v, "+
			"want the tuple, which only a sweep returns before the wait ends", got)
	}
}
