// Command swarm serves an open tuple space over MCP at /mcp.
//
// Usage:
//
//	swarm [-addr localhost:7777]
//
// It stops on SIGINT or SIGTERM and ends any calls in progress. A space
// under a policy belongs to an app, which writes its policy in Go. See
// tuplespace.Policy and apps/archive.
package main

import (
	"context"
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
		fmt.Fprintln(os.Stderr, "usage: swarm [-addr host:port]")
		os.Exit(2)
	}
	if err := run(*addr); err != nil {
		log.Fatal(err)
	}
}

// run serves a tuple space on addr until the process is interrupted.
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

// serve serves a new tuple space at /mcp on l and sweeps it every second
// until ctx is done. Then it shuts down as [srv.Serve] does.
func serve(ctx context.Context, l net.Listener) error {
	space := tuplespace.New()
	return space.Sweeping(ctx, time.Second, func(ctx context.Context) error {
		return srv.Serve(ctx, l, space, nil)
	})
}
