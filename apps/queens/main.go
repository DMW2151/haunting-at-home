// Command queens counts the solutions of the N-Queens puzzle on the farm.
// It is the first app built on the swarm's skeleton. Each task is one
// placement of queens on the first rows. Workers count the solutions for
// each task, and the coordinator sums them.
//
// By default, the space, the coordinator and the workers are in one
// process. With -serve, the process holds the space, serves it over MCP and
// runs the coordinator. With -join, a process runs workers against a served
// space. So one pod can hold the space while worker pods on other machines
// do the work.
//
// Usage:
//
//	queens [-n 14] [-depth 3] [-workers 8]
//	queens -serve :7777 [-n 18] [-depth 3] [-workers 0]
//	queens -join http://space:7777/mcp [-workers 8]
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"runtime"
	"syscall"
	"time"

	"github.com/dmw2151/haunting-at-home/srv"
	"github.com/dmw2151/haunting-at-home/tuplespace"
)

func init() {
	log.SetFlags(0)
	log.SetPrefix("queens: ")
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	n := flag.Int("n", 14, "board size, 1 to 18")
	depth := flag.Int("depth", 3, "rows placed per task")
	workers := flag.Int("workers", runtime.GOMAXPROCS(0), "workers in this process")
	addr := flag.String(
		"serve",
		"",
		"serve the space over MCP on this address and run the coordinator",
	)
	url := flag.String("join", "", "run workers against the space served at this URL")
	flag.Parse()
	if flag.NArg() != 0 || *addr != "" && *url != "" || *addr == "" && *workers < 1 {
		flag.Usage()
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if *url != "" {
		return join(ctx, *url, *workers)
	}
	s := tuplespace.New()
	shutdown := func(context.Context, time.Duration) error { return nil }
	if *addr != "" {
		l, err := net.Listen("tcp", *addr)
		if err != nil {
			return err
		}
		shutdown = srv.Start(l, srv.Handler(s, nil))
		fmt.Printf("serving the space at http://%s/mcp, and its view at http://%[1]s/\n", l.Addr())
	}
	start := time.Now()
	solutions, tasks, err := solve(ctx, s, *n, *depth, *workers)
	if err != nil {
		return err
	}
	fmt.Printf(
		"%d-queens: %d solutions, %d tasks, %.3fs wall\n",
		*n,
		solutions,
		tasks,
		time.Since(start).Seconds(),
	)
	return shutdown(ctx, linger)
}
