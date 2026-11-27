package main

import (
	"context"
	"fmt"
	"net"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dmw2151/haunting-at-home/srv"
	"github.com/dmw2151/haunting-at-home/tuplespace"
	"pgregory.net/rapid"
)

// TestCount requires the completions of every placement of the first depth
// rows to sum to OEIS A000170, for boards up to 10 and every depth.
func TestCount(t *testing.T) {
	for n := 1; n <= 10; n++ {
		for depth := range n + 1 {
			total := 0
			for _, p := range prefixes(n, depth) {
				total += count(n, p)
			}
			if total != a000170[n] {
				t.Errorf("n=%d, depth=%d: %d solutions, want %d", n, depth, total, a000170[n])
			}
		}
	}
}

// A joinCase is a board, a depth and the number of workers that join.
type joinCase struct{ n, depth, joined int }

// TestServeAndJoin requires a coordinator on a served space, with no local
// workers, to sum to OEIS A000170 using only joined workers, and each joined
// worker to return when it takes its pill. It uses examples, because each
// run waits about a second for the workers to take their pills.
func TestServeAndJoin(t *testing.T) {
	for _, tc := range []joinCase{{1, 0, 1}, {6, 2, 2}, {8, 3, 3}} {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		s := tuplespace.New()
		shutdown := srv.Start(l, srv.Handler(s, nil))
		defer func() { _ = shutdown(ctx, time.Second) }()
		returned := make(chan error, tc.joined)
		for range tc.joined {
			go func() { returned <- join(ctx, "http://"+l.Addr().String()+"/mcp", 1) }()
		}
		got, _, err := solve(ctx, s, tc.n, tc.depth, 0)
		if err != nil || got != a000170[tc.n] {
			t.Fatalf("%+v: solve = %d, %v; want %d", tc, got, err, a000170[tc.n])
		}
		for range tc.joined {
			if err := <-returned; err != nil {
				t.Fatalf("%+v: a joined worker returned %v at its pill, want nil", tc, err)
			}
		}
	}
}

// TestSolveRefuses requires solve to refuse an n outside 1 to 18 or a depth
// outside 0 to n with an error that names both, and to write no task.
func TestSolveRefuses(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(-2, 22).Draw(t, "n")
		depth := rapid.IntRange(-2, 24).Draw(t, "depth")
		if n >= 1 && n <= 18 && depth >= 0 && depth <= n {
			t.Skip("a valid request")
		}
		s := tuplespace.New()
		_, _, err := solve(context.Background(), s, n, depth, 1)
		want := fmt.Sprintf("n=%d, depth=%d", n, depth)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf(
				"solve(n=%d, depth=%d) error = %v, want one that holds %q",
				n,
				depth,
				err,
				want,
			)
		}
		task := tuplespace.Template{
			Tag:    "task",
			Fields: []any{tuplespace.Any, tuplespace.Any, tuplespace.Any},
		}
		if _, found, err := s.Rdp(context.Background(), task); found || err != nil {
			t.Fatalf("after a refused request, Rdp of a task = %v, %v; want none", found, err)
		}
	})
}

// TestDeadWorkerLosesNothing requires the sum to stay right when a worker
// joins, takes a task and never answers or renews it. The lease and the
// deadline of the farm pass at once in the bubble.
func TestDeadWorkerLosesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		s := tuplespace.New()
		const n, depth = 6, 3
		took := make(chan bool, 1)
		go func() {
			num := tuplespace.Formal{Type: "number"}
			if err := s.Out(ctx, tuplespace.Tuple{
				Tag:    "worker",
				Fields: []any{"queens", "dead"},
			}); err != nil {
				t.Error(err)
			}
			l, err := s.Take(ctx, tuplespace.Template{
				Tag:    "assign",
				Fields: []any{"queens", num, "dead"},
			}, lease)
			if err != nil {
				t.Error(err)
			}
			took <- fmt.Sprint(l.Tuple.Fields[1]) != "-1" // Not the pill.
		}()
		got, _, err := solve(ctx, s, n, depth, 2)
		if err != nil || got != a000170[n] {
			t.Fatalf("solve(%d, %d) = %d, %v; want %d", n, depth, got, err, a000170[n])
		}
		if !<-took {
			t.Fatal("the dead worker took no task, so the test did not test a loss")
		}
	})
}

// TestSolveWaitsForWorkers requires a coordinator with no worker to wait
// until its context is cancelled, and to report a sum of 0 then.
func TestSolveWaitsForWorkers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		type result struct {
			sum int
			err error
		}
		done := make(chan result, 1)
		go func() {
			sum, _, err := solve(ctx, tuplespace.New(), 6, 2, 0)
			done <- result{sum, err}
		}()
		time.Sleep(time.Hour)
		synctest.Wait()
		select {
		case r := <-done:
			t.Fatalf("solve returned %+v after an hour with no worker", r)
		default:
		}
		cancel()
		if r := <-done; r.err == nil || r.sum != 0 {
			t.Fatalf("after cancel, solve = %d, %v; want 0 and an error", r.sum, r.err)
		}
	})
}

// a000170 is OEIS A000170, the number of ways to place n non-attacking
// queens on an n×n board, indexed by n.
var a000170 = []int{
	1, 1, 0, 0, 2, 10, 4, 40, 92, 352, 724, 2680, 14200, 73712, 365596, 2279184,
	14772512, 95815104, 666090624,
}
