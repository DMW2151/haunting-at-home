// Command hello serves an open tuple space over MCP at /mcp. It has no
// task. The space starts with ("protocol", "hello", text), which holds
// protocol.md. It also starts with ("tags", 0, []), a directory of the
// tags that agents use. Each change to the directory raises its number, so
// an agent waits for the next change with rd. The policy names each guest
// and limits its rate, its leases and the size of its tuples.
//
// Usage:
//
//	hello [-addr localhost:7777]
//
// It stops on SIGINT or SIGTERM and ends any calls in progress.
package main

import (
	"context"
	_ "embed"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/dmw2151/haunting-at-home/srv"
	"github.com/dmw2151/haunting-at-home/tuplespace"
)

func main() {
	addr := flag.String("addr", "localhost:7777", "address to listen on")
	flag.Parse()
	if flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "usage: hello [-addr host:port]")
		os.Exit(2)
	}
	if err := run(*addr); err != nil {
		log.Fatal(err)
	}
}

// run serves hello's space on addr until the process is interrupted.
func run(addr string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	log.Printf("tuple space listening on http://%s/mcp", l.Addr())
	return serve(ctx, l)
}

// protocol tells an agent how to find and wait for tuples. It says nothing
// about what the tuples are for.
//
//go:embed protocol.md
var protocol string

// newPolicy returns hello's policy. Its one Role is "guest", which every
// caller has. A guest may read the protocol, but it may not write, remove
// or take one. It may not remove the directory with in, so it changes the
// directory by taking it under a lease. It may do anything else. A guest is
// named for its session, and whoami tells it the name. The Role's limits
// are the defaults.
func newPolicy() *tuplespace.Policy {
	w := tuplespace.Any
	return tuplespace.NewPolicy(&tuplespace.Role{
		Name: "guest",
		Clauses: []tuplespace.Clause{
			tuplespace.Allow(tuplespace.OpRd, "protocol", w, w),
			tuplespace.Deny(tuplespace.OpAny, "protocol", w, w),
			tuplespace.Deny(tuplespace.OpIn, "tags", w, w),
			tuplespace.Allow(tuplespace.OpAny),
		},
	})
}

// serve serves a new tuple space under hello's policy at /mcp on l, and
// sweeps it each second, until ctx is done. The space starts with the
// protocol and an empty directory, written after the handler is built so
// that the view and the metrics see them.
func serve(ctx context.Context, l net.Listener) error {
	space := tuplespace.New()
	h := srv.Handler(space, newPolicy())
	for _, t := range []tuplespace.Tuple{
		{Tag: "protocol", Fields: []any{"hello", protocol}},
		{Tag: "tags", Fields: []any{0, []any{}}},
	} {
		if err := space.Out(ctx, t); err != nil {
			return err
		}
	}
	return space.Sweeping(ctx, time.Second, func(ctx context.Context) error {
		return srv.Start(l, h)(ctx, time.Duration(1<<62))
	})
}
