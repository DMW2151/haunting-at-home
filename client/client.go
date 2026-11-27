// Package client is a Go client for a tuple space that package srv serves.
//
// An agent that speaks MCP, such as Kiro, needs no client.
// It calls the tools at the server's URL. This package is a typed Go
// interface to the same tools, and its tests check that it behaves as an
// in-process [tuplespace.Space] does.
//
// For example:
//
//	sp, err := client.Dial(ctx, "http://localhost:7777/mcp")
//	if err != nil {
//		return err
//	}
//	defer sp.Close()
//	task := tuplespace.Template{Tag: "task", Fields: []any{tuplespace.Any}}
//	l, err := sp.Take(ctx, task, time.Minute)
//
// A Space implements [tuplespace.Interface]. It asks each MCP call to wait
// at most [srv.MaxWait], even rd, so a blocking call repeats bounded waits. Each wait leaves
// a second of the deadline for the reply, so a deadline under a second
// gives one non-blocking check.
//
// The space's errors match its sentinels, such as
// [tuplespace.ErrUnknownLease] and [tuplespace.ErrForbidden], with
// errors.Is. The server caps leases at [srv.MaxLease].
package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/oauth2"

	"github.com/dmw2151/haunting-at-home/srv"
	"github.com/dmw2151/haunting-at-home/tuplespace"
)

// A Space is a connection to a served tuple space. It is safe for
// concurrent use.
type Space struct {
	session *mcp.ClientSession
}

var _ tuplespace.Interface = (*Space)(nil)

// httpClient is shared by every Space. [http.DefaultTransport] keeps two
// idle connections a host. With it, many Spaces on one server would open a
// connection for nearly every call and run out of ports. This client keeps
// as many idle connections a host as in all.
var httpClient *http.Client

func init() {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.MaxIdleConnsPerHost = t.MaxIdleConns
	httpClient = &http.Client{Transport: t}
}

// Dial connects to the tuple space served at url, such as
// http://localhost:7777/mcp. If the space has a policy, Dial connects as a
// guest.
func Dial(ctx context.Context, url string) (*Space, error) {
	return DialAs(ctx, url, "")
}

// DialAs connects as Dial does. If token is not empty, DialAs presents it
// to the space's policy.
func DialAs(ctx context.Context, url, token string) (*Space, error) {
	client := mcp.NewClient(&mcp.Implementation{Name: "haunting-at-home", Version: "v0.1.0"}, nil)
	hc := httpClient
	if token != "" {
		src := oauth2.StaticTokenSource(&oauth2.Token{AccessToken: token})
		hc = &http.Client{Transport: &oauth2.Transport{Source: src, Base: httpClient.Transport}}
	}
	transport := &mcp.StreamableClientTransport{Endpoint: url, HTTPClient: hc}
	session, err := client.Connect(ctx, transport, nil)
	if err != nil {
		return nil, err
	}
	return &Space{session: session}, nil
}

// DialWait dials url each second for up to wait, while the server starts.
func DialWait(ctx context.Context, url string, wait time.Duration) (*Space, error) {
	for deadline := time.Now().Add(wait); ; {
		// A session outlives the context it connects with.
		attempt, cancel := context.WithTimeout(ctx, 5*time.Second)
		s, err := Dial(attempt, url)
		cancel()
		if err == nil || time.Now().After(deadline) || ctx.Err() != nil {
			return s, err
		}
		select {
		case <-time.After(time.Second):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// Who returns the name and role the space's policy gives s. Both are empty
// in an open space.
func (s *Space) Who(ctx context.Context) (name, role string, err error) {
	out, err := call[srv.WhoOutput](ctx, s, "whoami", srv.Empty{})
	return out.Name, out.Role, err
}

// Close closes the connection.
func (s *Space) Close() error {
	return s.session.Close()
}

// Out writes a tuple. See [tuplespace.Space.Out].
func (s *Space) Out(ctx context.Context, t tuplespace.Tuple) error {
	_, err := call[srv.Empty](ctx, s, "out", srv.OutInput{Tuple: t})
	return err
}

// Rd reads a tuple matching tmpl, blocking until one exists or ctx is done.
// See [tuplespace.Space.Rd].
func (s *Space) Rd(ctx context.Context, tmpl tuplespace.Template) (tuplespace.Tuple, error) {
	return s.match(ctx, "rd", tmpl)
}

// In removes a tuple matching tmpl, blocking as [Space.Rd] does. See
// [tuplespace.Space.In].
func (s *Space) In(ctx context.Context, tmpl tuplespace.Template) (tuplespace.Tuple, error) {
	return s.match(ctx, "in", tmpl)
}

// Rdp reads a tuple matching tmpl at once, if there is one. See
// [tuplespace.Space.Rdp].
func (s *Space) Rdp(ctx context.Context, tmpl tuplespace.Template) (tuplespace.Tuple, bool, error) {
	return s.poll(ctx, "rd", tmpl)
}

// Inp removes a tuple matching tmpl at once, if there is one. See
// [tuplespace.Space.Inp].
func (s *Space) Inp(ctx context.Context, tmpl tuplespace.Template) (tuplespace.Tuple, bool, error) {
	return s.poll(ctx, "in", tmpl)
}

// poll calls tool once, asking it not to wait.
func (s *Space) poll(
	ctx context.Context, tool string, tmpl tuplespace.Template,
) (tuplespace.Tuple, bool, error) {
	out, err := call[srv.MatchOutput](ctx, s, tool, srv.MatchInput{Template: tmpl})
	switch {
	case err != nil || !out.Found:
		return tuplespace.Tuple{}, false, err
	case out.Tuple == nil:
		return tuplespace.Tuple{}, false, errNoTuple
	}
	return *out.Tuple, true, nil
}

func (s *Space) match(
	ctx context.Context, tool string, tmpl tuplespace.Template,
) (tuplespace.Tuple, error) {
	return await(ctx, func(in srv.MatchInput) (srv.MatchOutput, error) {
		in.Template = tmpl
		return call[srv.MatchOutput](ctx, s, tool, in)
	})
}

// Take removes a tuple matching tmpl under a lease, blocking as [Space.Rd]
// does. See [tuplespace.Space.Take].
func (s *Space) Take(
	ctx context.Context, tmpl tuplespace.Template, ttl time.Duration,
) (tuplespace.Lease, error) {
	var out srv.TakeOutput
	t, err := await(ctx, func(in srv.MatchInput) (srv.MatchOutput, error) {
		in.Template = tmpl
		var err error
		take := srv.TakeInput{MatchInput: in, LeaseMS: leaseMS(ttl)}
		out, err = call[srv.TakeOutput](ctx, s, "take", take)
		return out.MatchOutput, err
	})
	return tuplespace.Lease{ID: out.LeaseID, Tuple: t, Expires: out.Expires}, err
}

// Renew extends a lease. See [tuplespace.Space.Renew].
func (s *Space) Renew(ctx context.Context, id string, ttl time.Duration) (time.Time, error) {
	in := srv.RenewInput{LeaseInput: srv.LeaseInput{LeaseID: id}, LeaseMS: leaseMS(ttl)}
	out, err := call[srv.RenewOutput](ctx, s, "renew", in)
	return out.Expires, err
}

// Finish ends a lease and discards its tuple. See [tuplespace.Space.Finish].
func (s *Space) Finish(ctx context.Context, id string) error {
	_, err := call[srv.Empty](ctx, s, "finish", srv.LeaseInput{LeaseID: id})
	return err
}

// Release ends a lease and returns its tuple. See [tuplespace.Space.Release].
func (s *Space) Release(ctx context.Context, id string) error {
	_, err := call[srv.Empty](ctx, s, "release", srv.LeaseInput{LeaseID: id})
	return err
}

// leaseMS returns ttl in milliseconds, rounded up.
func leaseMS(ttl time.Duration) *int {
	ms := int(ttl.Milliseconds())
	if ttl > 0 && ttl%time.Millisecond != 0 {
		ms++
	}
	return &ms
}

// await calls try with bounded waits until it finds a match or ctx's
// deadline leaves no time for another.
func await(
	ctx context.Context, try func(srv.MatchInput) (srv.MatchOutput, error),
) (tuplespace.Tuple, error) {
	for {
		wait := srv.MaxWait
		if d, ok := ctx.Deadline(); ok {
			wait = min(wait, time.Until(d)-time.Second)
		}
		out, err := try(srv.MatchInput{WaitMS: int(max(wait, 0).Milliseconds())})
		switch {
		case err != nil:
			return tuplespace.Tuple{}, err
		case out.Found && out.Tuple == nil:
			return tuplespace.Tuple{}, errNoTuple
		case out.Found:
			return *out.Tuple, nil
		case wait <= 0:
			return tuplespace.Tuple{}, context.DeadlineExceeded
		}
	}
}

// errNoTuple is a server's report of a match without the tuple.
var errNoTuple = errors.New("the server reported a match but sent no tuple")

// sentinels are the space's errors. Each one's text begins the text of the
// errors that wrap it.
var sentinels = []error{
	tuplespace.ErrInvalidTuple, tuplespace.ErrInvalidTemplate, tuplespace.ErrUnknownLease,
	tuplespace.ErrForbidden, tuplespace.ErrRateLimited,
}

// call calls tool with in and decodes its structured result.
func call[Out any](ctx context.Context, s *Space, tool string, in any) (Out, error) {
	var out Out
	// Encode here instead of in the SDK, so that an argument with no wire
	// form fails with its tuplespace error.
	args, err := json.Marshal(in)
	if err != nil {
		return out, fmt.Errorf("%s: %w", tool, err)
	}
	params := &mcp.CallToolParams{Name: tool, Arguments: json.RawMessage(args)}
	res, err := s.session.CallTool(ctx, params)
	if err != nil {
		return out, err
	}
	if res.IsError {
		var msgs []string
		for _, c := range res.Content {
			if t, ok := c.(*mcp.TextContent); ok {
				msgs = append(msgs, t.Text)
			}
		}
		msg := strings.Join(msgs, "; ")
		for _, sentinel := range sentinels {
			if rest, ok := strings.CutPrefix(msg, sentinel.Error()); ok {
				return out, fmt.Errorf("%s: %w%s", tool, sentinel, rest)
			}
		}
		return out, fmt.Errorf("%s: %s", tool, msg)
	}
	b, err := json.Marshal(res.StructuredContent)
	if err != nil {
		return out, err
	}
	return out, json.Unmarshal(b, &out)
}
