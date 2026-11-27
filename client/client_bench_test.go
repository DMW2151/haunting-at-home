package client_test

import (
	"context"
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/dmw2151/haunting-at-home/client"
	"github.com/dmw2151/haunting-at-home/srv"
	"github.com/dmw2151/haunting-at-home/tuplespace"
)

// BenchmarkThroughput reports the operations per second of clients that
// each write a tuple of their own and take it back. The raw clients call
// the space in process. Over MCP, each client has its own session to a
// server on localhost.
func BenchmarkThroughput(b *testing.B) {
	for _, n := range []int{1, 4, 16, 64} {
		b.Run(fmt.Sprintf("raw/clients=%d", n), func(b *testing.B) {
			s := tuplespace.New()
			throughput(b, func(int) tuplespace.Interface { return s }, n)
		})
		b.Run(fmt.Sprintf("mcp/clients=%d", n), func(b *testing.B) {
			l, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				b.Fatal(err)
			}
			shutdown := srv.Start(l, srv.Handler(tuplespace.New(), nil))
			defer func() {
				if err := shutdown(context.Background(), 0); err != nil {
					b.Error(err)
				}
			}()
			url := "http://" + l.Addr().String() + "/mcp"
			throughput(b, func(int) tuplespace.Interface {
				c, err := client.Dial(context.Background(), url)
				if err != nil {
					b.Fatal(err)
				}
				b.Cleanup(func() { _ = c.Close() })
				return c
			}, n)
		})
	}
}

// throughput runs b.N out-and-in pairs across n clients made by dial.
func throughput(b *testing.B, dial func(int) tuplespace.Interface, n int) {
	ctx := context.Background()
	clients := make([]tuplespace.Interface, n)
	for i := range n {
		clients[i] = dial(i)
	}
	var next atomic.Int64
	var wg sync.WaitGroup
	b.ResetTimer()
	for i, c := range clients {
		wg.Go(func() {
			for k := next.Add(1); k <= int64(b.N); k = next.Add(1) {
				t := tuplespace.Tuple{Tag: "p", Fields: []any{i, k}}
				if err := c.Out(ctx, t); err != nil {
					b.Error(err)
					return
				}
				tmpl := tuplespace.Template{Tag: "p", Fields: []any{i, k}}
				if _, err := c.In(ctx, tmpl); err != nil {
					b.Error(err)
					return
				}
			}
		})
	}
	wg.Wait()
	b.ReportMetric(float64(2*b.N)/b.Elapsed().Seconds(), "ops/s")
}
