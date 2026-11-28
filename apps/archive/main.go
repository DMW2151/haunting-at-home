// Command archive replays old American newspapers through a tuple space.
// In the space, a language model finds the stories about ghouls, ghosts,
// goblins, cryptids, hauntings and other supernatural anomalies. It reads
// NewsWire's wire stories from 1878 to 1977, which come from Hugging Face.
// The command runs in three modes, one process each.
//
//   - archive -serve runs the space and its coordinator. The space is under
//     the archive's policy in policy.go and the tokens in -tokens. It serves
//     the stories found at /stories and /stories.json. It reads each year
//     from the store at -source, or from Hugging Face, and decides it in
//     chunks of -chunk stories. Each chunk is a QUORUM(n, m) job named
//     newswire-YEAR-CHUNK. A worker's verdict is 1 if the story is
//     supernatural, 0 if it is not, and -1 if the worker cannot judge it. A
//     story decided at or over the threshold is kept in the space as
//
//     ("found", year, date, papers, p, text)
//
//     It is also kept in the data directory as a line of found.jsonl. A
//     marker beside it records each chunk and year done, so that a restart
//     resumes. When every year is done, the space keeps serving until it is
//     interrupted.
//
//   - archive -join runs a worker, which asks h2o-lightning-4b for each
//     verdict. llama.cpp's llama-server serves the model. The space's
//     policy names the worker, from its token or as a guest.
//
//   - archive -store runs the storage shim. It serves each year at
//     /newswire/YEAR.jsonl.gz as gzipped JSON lines of stories, which it
//     fetches from Hugging Face once.
//
// Workers follow QUORUM's tuples. The coordinator also writes ("batch",
// job) while a job runs, so that a worker finds the next job. It also
// writes protocol.md, which tells an agent how to take part, as
// ("protocol", "archive", text).
//
// Usage:
//
//	archive [-serve :7777] [-data data] [-source url] [-n 2] [-m 1] [-chunk 5000]
//	        [-from 1878] [-to 1977] [-tokens file]
//	archive -join http://space:7777/mcp [-token-file f] [-llama url] [-timeout 90s]
//	archive -store :8080 [-data store]
package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"

	"github.com/dmw2151/haunting-at-home/client"
	"github.com/dmw2151/haunting-at-home/srv"
	"github.com/dmw2151/haunting-at-home/tuplespace"
)

func init() {
	log.SetFlags(0)
	log.SetPrefix("archive: ")
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	addr := flag.String("serve", ":7777", "serve the space over MCP on this address")
	dir := flag.String(
		"data",
		"data",
		"keep progress and found.jsonl, or with -store the year files, here",
	)
	src := flag.String(
		"source",
		"",
		"read the years from the store at this URL; without one, from Hugging Face",
	)
	n := flag.Int("n", 2, "QUORUM(n, m): verdicts asked for first")
	m := flag.Int("m", 1, "QUORUM(n, m): tiebreak verdicts, when the first n disagree")
	chunk := flag.Int("chunk", 5000, "stories in each job")
	from := flag.Int("from", 1878, "the first year")
	to := flag.Int("to", 1977, "the last year")
	threshold := flag.Float64("threshold", 0.5, "keep stories decided at or over this")
	tokens := flag.String(
		"tokens",
		"",
		"grant the tokens in this file, one a line: its SHA-256, a name and a role",
	)
	join := flag.String("join", "", "work for the space served at this URL")
	tokenFile := flag.String("token-file", "", "with -join: present the token in this file")
	llama := flag.String(
		"llama",
		"http://localhost:8080",
		"with -join: the URL of llama-server, serving h2o-lightning-4b",
	)
	timeout := flag.Duration(
		"timeout",
		90*time.Second,
		"with -join: how long the model may take over one story",
	)
	storeAddr := flag.String(
		"store",
		"",
		"serve the year files on this address, as the storage shim",
	)
	flag.Parse()
	if flag.NArg() != 0 || *from > *to {
		flag.Usage()
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := os.MkdirAll(*dir, 0o755); err != nil {
		return err
	}
	switch {
	case *storeAddr != "":
		return serveStore(ctx, *storeAddr, *dir)
	case *join != "":
		token := ""
		if *tokenFile != "" {
			b, err := os.ReadFile(*tokenFile)
			if err != nil {
				return err
			}
			token = strings.TrimSpace(string(b))
		}
		lm := model{url: strings.TrimSuffix(*llama, "/"), timeout: *timeout}
		return joined(ctx, *join, token, lm)
	}
	policy := newPolicy()
	if *tokens != "" {
		if err := grant(policy, *tokens); err != nil {
			return err
		}
	}
	l, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	s := tuplespace.New()
	// Sweep, so that an abandoned assignment returns when its lease lapses.
	return s.Sweeping(ctx, time.Second, func(ctx context.Context) error {
		a := &archive{
			space:      s,
			q:          srv.NewQuorum[story, float64](*n, *m),
			collection: newsWire,
			dir:        *dir,
			src:        *src,
			size:       *chunk,
			threshold:  *threshold,
			log:        log.Default(),
		}
		mux := http.NewServeMux()
		mux.Handle("/", srv.Handler(s, policy))
		mux.HandleFunc("GET /stories", a.stories)
		mux.HandleFunc("GET /stories.json", a.stories)
		shutdown := srv.Start(l, mux)
		log.Printf("serving the space at http://%s/mcp, its view at http://%[1]s/ "+
			"and the stories found at http://%[1]s/stories", l.Addr())
		a.register()
		if err := a.run(ctx, *from, *to); ctx.Err() != nil {
			return shutdown(ctx, 0)
		} else if err != nil {
			return err
		}
		log.Print("every year is done; serving until interrupted")
		return shutdown(ctx, time.Duration(1<<62))
	})
}

// serveStore serves NewsWire's years from dir on addr until ctx is done.
func serveStore(ctx context.Context, addr, dir string) error {
	srv := &http.Server{
		Addr: addr, Handler: store(dir, newsWire), ReadHeaderTimeout: 10 * time.Second,
	}
	shut := make(chan error, 1)
	go func() {
		<-ctx.Done()
		shut <- srv.Shutdown(context.Background())
	}()
	log.Printf("serving NewsWire's years from %s on %s", dir, addr)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return <-shut
}

// joined waits for llama-server to serve the model. Then it works for the
// space at url until it is interrupted, and it connects again if the space
// goes away.
func joined(ctx context.Context, url, token string, lm model) error {
	if !lm.wait(ctx) {
		return nil // Interrupted.
	}
	name := modelName + "-" + uuid.NewString()
	for ctx.Err() == nil {
		if err := workAt(ctx, url, token, name, lm); ctx.Err() == nil {
			log.Printf("%v; again in 10s", err)
			select {
			case <-time.After(10 * time.Second):
			case <-ctx.Done():
			}
		}
	}
	return nil
}

func workAt(ctx context.Context, url, token, name string, lm model) error {
	s, err := client.DialAs(ctx, url, token)
	if err != nil {
		return err
	}
	defer s.Close() // The space may have gone.
	given, _, err := s.Who(ctx)
	if err != nil {
		return err
	}
	name = cmp.Or(given, name)
	log.Printf("working for %s as %s, asking %s", url, name, lm.url)
	return work(ctx, s, lm, name)
}
