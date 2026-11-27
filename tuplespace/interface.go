package tuplespace

import (
	"context"
	"sync"
	"time"
)

// Interface lists a space's operations, each with a context. A protocol
// written against it runs unchanged on a [Space], on a [Guard], or on a
// space over the network such as client.Space.
type Interface interface {
	Out(ctx context.Context, t Tuple) error
	Rd(ctx context.Context, tmpl Template) (Tuple, error)
	In(ctx context.Context, tmpl Template) (Tuple, error)
	Rdp(ctx context.Context, tmpl Template) (Tuple, bool, error)
	Inp(ctx context.Context, tmpl Template) (Tuple, bool, error)
	Take(ctx context.Context, tmpl Template, ttl time.Duration) (Lease, error)
	Renew(ctx context.Context, id string, ttl time.Duration) (time.Time, error)
	Finish(ctx context.Context, id string) error
	Release(ctx context.Context, id string) error
}

var _ Interface = (*Space)(nil)

// Renewing calls do and, while do runs, renews lease id for ttl every third
// of ttl until a renewal fails. Jini's LeaseRenewalManager works the same
// way. No renewal is in flight once Renewing returns.
func Renewing[T any](
	ctx context.Context, s Interface, id string, ttl time.Duration, do func() (T, error),
) (T, error) {
	ctx, cancel := context.WithCancel(ctx)
	var renewer sync.WaitGroup
	renewer.Go(func() {
		t := time.NewTicker(max(ttl/3, time.Nanosecond))
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if _, err := s.Renew(ctx, id, ttl); err != nil {
					return
				}
			}
		}
	})
	defer renewer.Wait()
	defer cancel()
	return do()
}
