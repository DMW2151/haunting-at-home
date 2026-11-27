package main

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sync/errgroup"

	"github.com/dmw2151/haunting-at-home/client"
	"github.com/dmw2151/haunting-at-home/srv"
	"github.com/dmw2151/haunting-at-home/tuplespace"
)

// prefixes returns every placement of non-attacking queens on the first
// depth rows of an n×n board, in lexicographic order. Each placement lists
// the queens' columns row by row. depth must be at most n.
func prefixes(n, depth int) [][]int {
	var all [][]int
	var place func(prefix []int)
	place = func(prefix []int) {
		if len(prefix) == depth {
			all = append(all, prefix)
			return
		}
		for c := range n {
			if safe(prefix, c) {
				place(append(slices.Clip(prefix), c))
			}
		}
	}
	place(nil)
	return all
}

// safe reports whether a queen in the next row at column c is safe from
// every queen in prefix.
func safe(prefix []int, c int) bool {
	row := len(prefix)
	for r, pc := range prefix {
		if pc == c || row-r == c-pc || row-r == pc-c {
			return false
		}
	}
	return true
}

// count returns the number of ways to complete prefix with queens on the
// remaining rows. prefix is a placement of non-attacking queens on the
// first rows of an n×n board. count backtracks over bitmasks of the
// attacked columns and diagonals.
func count(n int, prefix []int) int {
	var cols, left, right uint64 // Attacked in the next row.
	for _, c := range prefix {
		bit := uint64(1) << c
		cols, left, right = cols|bit, (left|bit)<<1, (right|bit)>>1
	}
	all := uint64(1)<<n - 1
	var complete func(cols, left, right uint64) int
	complete = func(cols, left, right uint64) int {
		if cols == all {
			return 1
		}
		total := 0
		for free := all &^ (cols | left | right); free != 0; free &= free - 1 {
			bit := free & -free
			total += complete(cols|bit, (left|bit)<<1, (right|bit)>>1)
		}
		return total
	}
	return complete(cols, left&all, right)
}

// A placement is a task. It places queens on the first rows of an n×n
// board, at the columns in Prefix, row by row. It carries N so that a
// worker needs nothing but the task.
type placement struct {
	N      int   `json:"n"`
	Prefix []int `json:"prefix"`
}

// lease is how long a worker holds a task before it renews the lease.
// linger is how long a served space outlives its job, so that joined
// workers take their pills.
const (
	lease  = 30 * time.Second
	linger = 30 * time.Second
)

// countTask is the workers' function. It counts the solutions that
// complete p.
func countTask(_ context.Context, _ string, p placement) (int, error) {
	return count(p.N, p.Prefix), nil
}

// solve counts the solutions for an n×n board on the farm on s. Each task
// is one placement of the first depth rows. workers goroutines here do the
// tasks, beside any workers that join s over the network. solve returns the
// solutions and the number of tasks.
func solve(
	ctx context.Context, s *tuplespace.Space, n, depth, workers int,
) (solutions, tasks int, err error) {
	if n < 1 || n > 18 || depth < 0 || depth > n {
		return 0, 0, fmt.Errorf(
			"queens(n=%d, depth=%d): want 1 <= n <= 18, 0 <= depth <= n",
			n,
			depth,
		)
	}
	var inputs []placement
	for _, p := range prefixes(n, depth) {
		inputs = append(inputs, placement{N: n, Prefix: p})
	}
	// Sweep, so that an abandoned task returns when its lease lapses.
	err = s.Sweeping(ctx, time.Second, func(ctx context.Context) error {
		// The first to fail stops the other, which would wait for it.
		g, ctx := errgroup.WithContext(ctx)
		g.Go(func() error { return fm().Workers(ctx, s, "queens", "local", workers, countTask) })
		g.Go(func() error {
			counts, err := fm().Run(ctx, s, "queens", inputs)
			for _, c := range counts {
				solutions += c
			}
			return err
		})
		return g.Wait()
	})
	return solutions, len(inputs), err
}

// fm returns the farm, which leases each task for lease. A task whose
// worker dies returns to the space within that time.
func fm() srv.Quorum[placement, int] {
	f := srv.Farm[placement, int]()
	f.Lease = lease
	return f
}

// join connects to the space served at url. It retries for ten minutes
// while the coordinator starts. Then it runs workers workers on the space
// until they take their pills.
func join(ctx context.Context, url string, workers int) error {
	sp, err := client.DialWait(ctx, url, 10*time.Minute)
	if err != nil {
		return fmt.Errorf("join %s: %w", url, err)
	}
	defer sp.Close()
	prefix := "queens-" + uuid.NewString() // Unique among pods and processes.
	return fm().Workers(ctx, sp, "queens", prefix, workers, countTask)
}
