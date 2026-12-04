package tuplespace

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

var (
	// ErrForbidden reports a request that the Caller's Role does not allow.
	ErrForbidden = errors.New("forbidden")
	// ErrRateLimited reports a call over the Caller's rate.
	ErrRateLimited = errors.New("rate limited")
)

// A Policy says who may do what in a served space, as in Law-Governed
// Linda. It holds its Roles by name, written in Go, and each token's grant
// by the token's SHA-256 in hex. [Policy.Admit] names a request's [Caller],
// and a [Guard] checks the Caller's calls. The space's own process calls
// the space directly. A request with no token comes from a guest named for
// its session, in the Role "guest" if there is one. This guest may read
// anything and work only as itself.
//
//	guest := &tuplespace.Role{
//		Name: "guest",
//		Clauses: []tuplespace.Clause{
//			tuplespace.Allow(tuplespace.OpOut, "worker", tuplespace.Any, tuplespace.Me),
//			tuplespace.Allow(tuplespace.OpTake, "assign", tuplespace.Any, tuplespace.Formal{Type: "number"}, tuplespace.Me),
//			tuplespace.Allow(tuplespace.OpRd),
//		},
//	}
type Policy struct {
	Roles  map[string]*Role
	tokens map[string]grant
}

// A grant is the name and Role of whoever presents a token.
type grant struct {
	name, role string
}

// A Role holds a Caller's limits and the Clauses that judge its requests.
// The Caller may make Rate calls a second, up to Burst at once. Its leases
// last at most Lease, and its tuples are at most Bytes as JSON. A zero
// limit takes its default. The defaults are 10 calls a second, a burst of
// twice the rate and at least 1, leases of a minute, and tuples of 64 KiB.
type Role struct {
	Name    string
	Rate    float64
	Burst   int
	Lease   time.Duration
	Bytes   int
	Clauses []Clause
}

// A Clause is an arm of a Role's policy. Op is OpOut, OpRd, OpIn, OpTake
// or OpAny. Pattern is the template the Clause applies to, and its fields
// may be Me. A nil Pattern applies to any tuple. Allow is the verdict.
type Clause struct {
	Op      Op
	Pattern *Template
	Allow   bool
}

// Me is the pattern field that stands for the Caller's name. Its type is
// unexported, so no value a caller sends equals it.
var Me any = me{}

type me struct{}

// Allow returns a Clause that allows op with tuples of pattern's tag and
// fields, or with any tuple if pattern is empty. It panics if pattern is
// not a template. A policy is written in Go, so the panic shows at once,
// and a Deny that matched nothing would fail open.
func Allow(op Op, pattern ...any) Clause {
	return clause(op, true, pattern)
}

// Deny returns a Clause that denies op as Allow allows it.
func Deny(op Op, pattern ...any) Clause {
	return clause(op, false, pattern)
}

func clause(op Op, allow bool, pattern []any) Clause {
	c := Clause{Op: op, Allow: allow}
	if len(pattern) > 0 {
		tag, _ := pattern[0].(string)
		c.Pattern = &Template{Tag: tag, Fields: pattern[1:]}
		if _, err := compile(bind(*c.Pattern, "")); err != nil {
			panic(fmt.Sprintf("tuplespace: clause pattern %v: %v", pattern, err))
		}
	}
	return c
}

// NewPolicy returns the policy of roles, with no tokens, and sets their
// zero limits to the defaults.
func NewPolicy(roles ...*Role) *Policy {
	l := &Policy{Roles: map[string]*Role{}, tokens: map[string]grant{}}
	for _, r := range roles {
		r.Rate = cmp.Or(r.Rate, 10)
		r.Burst = cmp.Or(r.Burst, max(int(2*r.Rate), 1))
		r.Lease = cmp.Or(r.Lease, time.Minute)
		r.Bytes = cmp.Or(r.Bytes, 64<<10)
		l.Roles[r.Name] = r
	}
	return l
}

// Grant lets whoever presents the token whose SHA-256 in hex is sum act as
// name in role.
func (l *Policy) Grant(sum, name, role string) error {
	if len(sum) != 64 {
		return fmt.Errorf("token for %s: want its SHA-256 in hex", name)
	}
	if l.Roles[role] == nil {
		return fmt.Errorf("token for %s: no role %s", name, role)
	}
	l.tokens[strings.ToLower(sum)] = grant{name, role}
	return nil
}

// A Caller is the maker of a request. It has a name and a Role.
type Caller struct {
	Name string
	Role *Role
}

// Allows reports whether c's Role lets c do op with tmpl. For OpOut, tmpl
// is the tuple written. The Clauses are read in order, like the arms of a
// match expression. A Clause applies if its Op is op or OpAny and its
// Pattern, with Me as c's name, overlaps tmpl. If the first Clause that
// applies denies, Allows returns false. A Clause that applies, allows and
// covers tmpl makes Allows return true. A Clause that allows only part of
// tmpl is passed over, and later Clauses judge the rest. What no Clause
// allows is denied. So a template is allowed only if every tuple it
// matches would be.
func (c Caller) Allows(op Op, tmpl Template) bool {
	return allows(c.Role.Clauses, op, c.Name, tmpl)
}

type callerKey struct{}

// Admit returns ctx with the request's Caller, which [CallerOf] reads. The
// Caller has the name and Role of the token, or else is a guest named for
// its session.
func (l *Policy) Admit(ctx context.Context, token, session string) (context.Context, error) {
	c, err := l.caller(token, session)
	if err != nil {
		return ctx, err
	}
	return withCaller(ctx, c), nil
}

func (l *Policy) caller(token, session string) (Caller, error) {
	if token == "" {
		guest, ok := l.Roles["guest"]
		if !ok {
			return Caller{}, fmt.Errorf("%w: no guests here; present a token", ErrForbidden)
		}
		// 48 bits of a hash keep guests distinct and reveal nothing about
		// the session.
		sum := sha256.Sum256([]byte(session))
		return Caller{Name: "guest-" + hex.EncodeToString(sum[:6]), Role: guest}, nil
	}
	sum := sha256.Sum256([]byte(token))
	g, ok := l.tokens[hex.EncodeToString(sum[:])]
	if !ok {
		return Caller{}, fmt.Errorf("%w: unknown token", ErrForbidden)
	}
	return Caller{Name: g.name, Role: l.Roles[g.role]}, nil
}

func withCaller(ctx context.Context, c Caller) context.Context {
	return context.WithValue(ctx, callerKey{}, c)
}

// CallerOf returns the Caller of ctx, if [Policy.Admit] gave it one.
func CallerOf(ctx context.Context) (Caller, bool) {
	c, ok := ctx.Value(callerKey{}).(Caller)
	return c, ok
}

// allows decides as [Caller.Allows] does, for the Caller named name.
func allows(cs []Clause, op Op, name string, tmpl Template) bool {
	for _, c := range cs {
		switch {
		case c.Op != OpAny && c.Op != op:
		case c.Pattern == nil:
			return c.Allow
		default:
			p := bind(*c.Pattern, name)
			if !p.Overlaps(tmpl) {
				continue
			}
			if !c.Allow {
				return false
			}
			if p.Covers(tmpl) {
				return true
			}
		}
	}
	return false
}

// bind returns p with name in place of Me.
func bind(p Template, name string) Template {
	fields := make([]any, len(p.Fields))
	for i, f := range p.Fields {
		if f == Me {
			f = name
		}
		fields[i] = f
	}
	return Template{Tag: p.Tag, Fields: fields}
}

// A Guard is a space that checks every call against its Caller's Role. It
// checks the rate first, then the Clauses and the limits. The Caller comes
// from the call's context, as [Policy.Admit] sets it, and a call without
// one is forbidden. A lease is unknown to all but the Caller that took it.
//
// The Guard keeps a [rate.Limiter] for each Caller by name and the holder
// of each lease by ID. It prunes both maps once they have doubled since
// the last prune.
type Guard struct {
	space    Interface
	mu       sync.Mutex
	limiters map[string]*rate.Limiter
	holders  map[string]holder
	pruned   int
}

// A holder records the name of the Caller that took a lease and when the
// lease lapses.
type holder struct {
	name    string
	expires time.Time
}

var _ Interface = (*Guard)(nil)

// NewGuard returns a Guard of space.
func NewGuard(space Interface) *Guard {
	return &Guard{space: space, limiters: map[string]*rate.Limiter{}, holders: map[string]holder{}}
}

// Out writes t if the Caller may and t is within its Role's size.
func (g *Guard) Out(ctx context.Context, t Tuple) error {
	c, err := g.admit(ctx, OpOut, Template(t))
	if err != nil {
		return err
	}
	if b, err := json.Marshal(t); err == nil && len(b) > c.Role.Bytes {
		return fmt.Errorf("%w: a tuple of %d bytes, over %d", ErrForbidden, len(b), c.Role.Bytes)
	}
	return g.space.Out(ctx, t)
}

// Rd reads with tmpl if the Caller may.
func (g *Guard) Rd(ctx context.Context, tmpl Template) (Tuple, error) {
	if _, err := g.admit(ctx, OpRd, tmpl); err != nil {
		return Tuple{}, err
	}
	return g.space.Rd(ctx, tmpl)
}

// In removes with tmpl if the Caller may.
func (g *Guard) In(ctx context.Context, tmpl Template) (Tuple, error) {
	if _, err := g.admit(ctx, OpIn, tmpl); err != nil {
		return Tuple{}, err
	}
	return g.space.In(ctx, tmpl)
}

// Rdp reads with tmpl at once if the Caller may read.
func (g *Guard) Rdp(ctx context.Context, tmpl Template) (Tuple, bool, error) {
	if _, err := g.admit(ctx, OpRd, tmpl); err != nil {
		return Tuple{}, false, err
	}
	return g.space.Rdp(ctx, tmpl)
}

// Inp removes with tmpl at once if the Caller may remove.
func (g *Guard) Inp(ctx context.Context, tmpl Template) (Tuple, bool, error) {
	if _, err := g.admit(ctx, OpIn, tmpl); err != nil {
		return Tuple{}, false, err
	}
	return g.space.Inp(ctx, tmpl)
}

// Take takes with tmpl if the Caller may, for at most its Role's lease, and
// records the Caller as the lease's holder.
func (g *Guard) Take(
	ctx context.Context, tmpl Template, ttl time.Duration,
) (Lease, error) {
	c, err := g.admit(ctx, OpTake, tmpl)
	if err != nil {
		return Lease{}, err
	}
	l, err := g.space.Take(ctx, tmpl, min(ttl, c.Role.Lease))
	if err == nil {
		g.hold(l.ID, holder{c.Name, l.Expires})
	}
	return l, err
}

// Renew renews a lease the Caller holds, for at most its Role's lease.
func (g *Guard) Renew(ctx context.Context, id string, ttl time.Duration) (time.Time, error) {
	c, err := g.holds(ctx, id)
	if err != nil {
		return time.Time{}, err
	}
	expires, err := g.space.Renew(ctx, id, min(ttl, c.Role.Lease))
	if err == nil {
		g.hold(id, holder{c.Name, expires})
	}
	return expires, err
}

// Finish finishes a lease the Caller holds.
func (g *Guard) Finish(ctx context.Context, id string) error {
	return g.end(ctx, id, g.space.Finish)
}

// Release releases a lease the Caller holds.
func (g *Guard) Release(ctx context.Context, id string) error {
	return g.end(ctx, id, g.space.Release)
}

func (g *Guard) end(ctx context.Context, id string, f func(context.Context, string) error) error {
	if _, err := g.holds(ctx, id); err != nil {
		return err
	}
	err := f(ctx, id)
	g.mu.Lock()
	delete(g.holders, id)
	g.mu.Unlock()
	return err
}

// admit charges the Caller of ctx for a call, and checks that it may do op
// with tmpl.
func (g *Guard) admit(ctx context.Context, op Op, tmpl Template) (Caller, error) {
	c, err := g.charge(ctx)
	if err == nil && !c.Allows(op, tmpl) {
		err = fmt.Errorf("%w: %s may not %s %v", ErrForbidden, c.Name, op, tmpl)
	}
	return c, err
}

// holds charges the Caller of ctx for a call on lease id, which it must
// hold.
func (g *Guard) holds(ctx context.Context, id string) (Caller, error) {
	c, err := g.charge(ctx)
	if err != nil {
		return c, err
	}
	g.mu.Lock()
	h, ok := g.holders[id]
	g.mu.Unlock()
	if !ok || h.name != c.Name {
		return c, fmt.Errorf("%w %s", ErrUnknownLease, id)
	}
	return c, nil
}

// charge admits a call of the Caller of ctx at its Role's rate. If the
// call is over the rate, charge returns the wait until it would be
// admitted.
func (g *Guard) charge(ctx context.Context) (Caller, error) {
	c, ok := CallerOf(ctx)
	if !ok || c.Role == nil {
		return c, fmt.Errorf("%w: no caller", ErrForbidden)
	}
	now := time.Now()
	g.mu.Lock()
	defer g.mu.Unlock()
	l := g.limiters[c.Name]
	if l == nil {
		l = rate.NewLimiter(rate.Limit(c.Role.Rate), c.Role.Burst)
		g.limiters[c.Name] = l
		g.prune(now)
	}
	l.SetLimitAt(now, rate.Limit(c.Role.Rate)) // Its Role may have changed.
	l.SetBurstAt(now, c.Role.Burst)
	if r := l.ReserveN(now, 1); r.DelayFrom(now) > 0 {
		wait := r.DelayFrom(now).Round(time.Millisecond) + time.Millisecond
		r.CancelAt(now)
		return c, fmt.Errorf("%w: retry in %v", ErrRateLimited, wait)
	}
	return c, nil
}

func (g *Guard) hold(id string, h holder) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.holders[id] = h
	g.prune(time.Now())
}

// prune forgets full limiters and lapsed holders once the maps have
// doubled since the last prune. g.mu must be held.
func (g *Guard) prune(now time.Time) {
	if len(g.limiters)+len(g.holders) < 2*max(g.pruned, 512) {
		return
	}
	for name, l := range g.limiters {
		if l.TokensAt(now) >= float64(l.Burst()) {
			delete(g.limiters, name)
		}
	}
	for id, h := range g.holders {
		if !now.Before(h.expires) {
			delete(g.holders, id)
		}
	}
	g.pruned = len(g.limiters) + len(g.holders)
}
