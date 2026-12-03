package tuplespace

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"
)

// fill writes n tuples ("p", i), none of which ("p", -1) matches.
func fill(b *testing.B, s *Space, n int) {
	b.Helper()
	for i := range n {
		if err := s.Out(context.Background(), Tuple{"p", []any{i}}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkOut(b *testing.B) {
	for name, tup := range map[string]Tuple{
		"simple": {"p", []any{42, "resize"}},
		"nested": {"p", []any{point{Y: 1, X: 2}, []any{1, "x"}, map[string]any{"k": 7.0}}},
	} {
		b.Run(name, func(b *testing.B) {
			s := New()
			b.ReportAllocs()
			for b.Loop() {
				if err := s.Out(context.Background(), tup); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkRd reads a tuple found after scanning scan others of its shape.
func BenchmarkRd(b *testing.B) {
	for _, scan := range []int{1, 8192} {
		b.Run(fmt.Sprintf("scan=%d", scan), func(b *testing.B) {
			s := New()
			fill(b, s, scan)
			if err := s.Out(context.Background(), Tuple{"p", []any{-1}}); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			for b.Loop() {
				if _, err := s.Rd(done, Template{"p", []any{-1}}); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkTakeFinish runs a worker's cycle. It writes a tuple, takes it
// after scanning scan others, and finishes it.
func BenchmarkTakeFinish(b *testing.B) {
	for _, scan := range []int{1, 8192} {
		b.Run(fmt.Sprintf("scan=%d", scan), func(b *testing.B) {
			s := New()
			fill(b, s, scan)
			b.ReportAllocs()
			for b.Loop() {
				if err := s.Out(context.Background(), Tuple{"p", []any{-1}}); err != nil {
					b.Fatal(err)
				}
				l, err := s.Take(done, Template{"p", []any{-1}}, time.Minute)
				if err != nil {
					b.Fatal(err)
				}
				if err := s.Finish(context.Background(), l.ID); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkRenew renews one lease among leases live ones. The expiry tree
// keeps the cost nearly flat as leases grows.
func BenchmarkRenew(b *testing.B) {
	for _, leases := range []int{1, 65536} {
		b.Run(fmt.Sprintf("leases=%d", leases), func(b *testing.B) {
			s := New()
			fill(b, s, leases)
			var id string
			for range leases {
				l, err := s.Take(done, Template{"p", []any{Any}}, time.Hour)
				if err != nil {
					b.Fatal(err)
				}
				id = l.ID
			}
			b.ReportAllocs()
			for b.Loop() {
				if _, err := s.Renew(context.Background(), id, time.Hour); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkParallelPipeline writes and removes unique tuples from parallel
// goroutines. It measures the contention for the lock and for wakeups.
func BenchmarkParallelPipeline(b *testing.B) {
	s := New()
	var id atomic.Int64
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			n := id.Add(1)
			if err := s.Out(context.Background(), Tuple{"p", []any{n}}); err != nil {
				b.Fatal(err)
			}
			if _, err := s.In(done, Template{"p", []any{n}}); err != nil {
				b.Fatal(err)
			}
		}
	})
}
