// Command hello is the smallest app on the skeleton. A coordinator serves
// a tuple space over MCP. Four workers join it as any agent would, and
// they square the numbers 1 to 10 on the farm.
package main

import (
	"context"
	"fmt"
	"log"
	"net"

	"github.com/dmw2151/haunting-at-home/client"
	"github.com/dmw2151/haunting-at-home/srv"
	"github.com/dmw2151/haunting-at-home/tuplespace"
)

func main() {
	ctx := context.Background()

	l, err := net.Listen("tcp", "127.0.0.1:4302")
	if err != nil {
		log.Fatal(err)
	}

	tupSpace := tuplespace.New()
	go func() { // Serve the space over MCP.
		_ = srv.Serve(ctx, l, tupSpace, nil)
	}()

	mcpAddr := fmt.Sprint("http://", l.Addr().String(), "/mcp")
	remote, err := client.Dial(ctx, mcpAddr) // Workers join over MCP.
	if err != nil {
		log.Fatal(err)
	}

	job := srv.Farm[int, int]()
	working := make(chan error, 1)
	go func() {
		working <- job.Workers(
			ctx,
			remote,
			"squares",
			"worker",
			4,
			func(_ context.Context, _ string, n int) (int, error) {
				return n * n, nil
			},
		)
	}()

	// The coordinator runs the job on the space.
	out, err := job.Run(ctx, tupSpace, "squares", []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10})
	if err != nil {
		log.Fatal(err)
	}
	if err := <-working; err != nil {
		log.Fatal(err)
	}
	fmt.Println(out)
}
