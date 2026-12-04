package main

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/dmw2151/haunting-at-home/client"
	"github.com/dmw2151/haunting-at-home/tuplespace"
)

// TestGuestsCollaborate requires each guest to have a name of its own, and
// to read, remove and take the tuples of another guest. Only the taker of
// a lease may finish it.
func TestGuestsCollaborate(t *testing.T) {
	ctx := t.Context()
	url := start(t)
	a, b := join(t, url), join(t, url)

	nameA, role, err := a.Who(ctx)
	if err != nil || role != "guest" {
		t.Fatalf("Who = %q, %q, %v, want a guest", nameA, role, err)
	}
	nameB, _, err := b.Who(ctx)
	if err != nil || nameB == nameA {
		t.Fatalf("Who = %q, %v, want a name other than %q", nameB, err, nameA)
	}

	note := tuplespace.Tuple{Tag: "note", Fields: []any{nameA, "hello"}}
	task := tuplespace.Tuple{Tag: "task", Fields: []any{1.0}}
	for _, tup := range []tuplespace.Tuple{note, task} {
		if err := a.Out(ctx, tup); err != nil {
			t.Fatal(err)
		}
	}
	tmpl := tuplespace.Template{Tag: "note", Fields: []any{tuplespace.Any, tuplespace.Any}}
	got, err := b.Rd(ctx, tmpl)
	if diff := cmp.Diff(note, got); err != nil || diff != "" {
		t.Fatalf("Rd = %v (-want +got):\n%s", err, diff)
	}
	got, err = b.In(ctx, tmpl)
	if diff := cmp.Diff(note, got); err != nil || diff != "" {
		t.Fatalf("In = %v (-want +got):\n%s", err, diff)
	}

	lease, err := b.Take(
		ctx,
		tuplespace.Template{Tag: "task", Fields: []any{tuplespace.Any}},
		time.Minute,
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Finish(ctx, lease.ID); !errors.Is(err, tuplespace.ErrUnknownLease) {
		t.Errorf("Finish of another guest's lease = %v, want ErrUnknownLease", err)
	}
	if err := b.Finish(ctx, lease.ID); err != nil {
		t.Errorf("Finish = %v", err)
	}
}

// TestProtocol requires the space to start with the protocol and an empty
// directory. A guest may read the protocol but not write, remove or take
// one. It may take the directory and write the next one, but not remove it
// with in.
func TestProtocol(t *testing.T) {
	ctx := t.Context()
	g := join(t, start(t))
	w := tuplespace.Any

	got, err := g.Rd(ctx, tuplespace.Template{Tag: "protocol", Fields: []any{"hello", w}})
	want := tuplespace.Tuple{Tag: "protocol", Fields: []any{"hello", protocol}}
	if diff := cmp.Diff(want, got); err != nil || diff != "" {
		t.Fatalf("Rd protocol = %v (-want +got):\n%s", err, diff)
	}
	protocolTmpl := tuplespace.Template{Tag: "protocol", Fields: []any{w, w}}
	_, _, inProtocol := g.Inp(ctx, protocolTmpl)
	_, takeProtocol := g.Take(ctx, protocolTmpl, time.Minute)
	_, _, inTags := g.Inp(ctx, tuplespace.Template{Tag: "tags", Fields: []any{w, w}})
	for name, err := range map[string]error{
		"Out protocol":  g.Out(ctx, want),
		"Inp protocol":  inProtocol,
		"Take protocol": takeProtocol,
		"Inp tags":      inTags,
	} {
		if !errors.Is(err, tuplespace.ErrForbidden) {
			t.Errorf("%s = %v, want ErrForbidden", name, err)
		}
	}

	waited := make(chan tuplespace.Tuple, 1)
	go func() { // Wait for the next directory before it is written.
		got, _ := g.Rd(ctx, tuplespace.Template{Tag: "tags", Fields: []any{1, w}})
		waited <- got
	}()
	time.Sleep(100 * time.Millisecond) // Let the rd start waiting.
	lease, err := g.Take(ctx, tuplespace.Template{Tag: "tags", Fields: []any{w, w}}, time.Minute)
	if diff := cmp.Diff([]any{0.0, []any{}}, lease.Tuple.Fields); err != nil || diff != "" {
		t.Fatalf("Take tags = %v (-want +got):\n%s", err, diff)
	}
	entry := map[string]any{"tag": "note", "shape": []any{"note", "TEXT"}, "about": "a note"}
	next := tuplespace.Tuple{Tag: "tags", Fields: []any{1.0, []any{entry}}}
	if err := g.Out(ctx, next); err != nil {
		t.Fatal(err)
	}
	if err := g.Finish(ctx, lease.ID); err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(next, <-waited); diff != "" {
		t.Fatalf("Rd of the next directory (-want +got):\n%s", diff)
	}
}

// start serves hello until the test ends, and returns its MCP URL. The
// space must then shut down cleanly.
func start(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- serve(ctx, l) }()
	t.Cleanup(func() {
		cancel()
		if err := <-served; err != nil {
			t.Errorf("serve = %v, want a clean shutdown", err)
		}
	})
	return "http://" + l.Addr().String() + "/mcp"
}

// join returns a guest of the space at url, which leaves when the test ends.
func join(t *testing.T, url string) *client.Space {
	t.Helper()
	g, err := client.Dial(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = g.Close() })
	return g
}
