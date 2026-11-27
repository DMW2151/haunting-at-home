// Command gsm8k runs GSM8K under QUORUM(n, m), with workers that ask
// language models. It is the second app built on the skeleton. n
// workers answer each problem. If most of them agree, their answer is the
// decision. Otherwise m more workers answer to break the tie. QUORUM(1, 0)
// is the farm, where one worker's answer is the decision. The command
// reports the accuracy of the decided answers and of the first answer
// alone.
//
// By default, the space, the coordinator and the workers are in one
// process. They ask one local Ollama, one request at a time. With -serve,
// the process holds the space, serves it over MCP and runs the
// coordinator. With -join, a process runs workers against a served space,
// and they ask their own Ollama. So one pod can hold the space while GPU
// pods do the work.
//
// Usage:
//
//	gsm8k [-problems 50] [-n 2] [-m 1] [-workers 3] [-model smollm2:1.7b]
//	gsm8k -serve :7777 [-problems 50] [-n 2] [-m 1] [-workers 0]
//	gsm8k -join http://space:7777/mcp [-workers 4] [-model smollm2:1.7b]
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/google/uuid"

	"github.com/dmw2151/haunting-at-home/client"
	"github.com/dmw2151/haunting-at-home/srv"
	"github.com/dmw2151/haunting-at-home/tuplespace"
)

// linger is how long a served space outlives its job, so that joined
// workers take their pills.
const linger = 30 * time.Second

func init() {
	log.SetFlags(0)
	log.SetPrefix("gsm8k: ")
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	problemsN := flag.Int("problems", 50, "problems, from the start of the test set")
	n := flag.Int("n", 2, "answers asked for first")
	m := flag.Int("m", 1, "tiebreak answers, when the first n have no majority")
	workers := flag.Int("workers", 3, "workers in this process")
	name := flag.String("model", "smollm2:1.7b", "the Ollama model the workers use")
	temperature := flag.Float64(
		"temperature",
		0.7,
		"the sampling temperature; above 0, so workers' samples differ",
	)
	url := flag.String("ollama", "http://localhost:11434", "Ollama's URL")
	addr := flag.String(
		"serve",
		"",
		"serve the space over MCP on this address and run the coordinator",
	)
	space := flag.String("join", "", "run workers against the space served at this URL")
	flag.Parse()
	both, alone := *addr != "" && *space != "", *addr == "" && *space == ""
	if flag.NArg() != 0 || both || alone && *workers < *n+*m {
		flag.Usage()
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	lm, err := newModel(*url, *name, *temperature)
	if err != nil {
		return err
	}
	q := srv.NewQuorum[attempt, string](*n, *m)
	start := time.Now()
	lm.heard = func(w string, j int, out string) {
		elapsed := time.Since(start).Round(time.Second)
		fmt.Printf("%s %s answered problem %d: %q\n", elapsed, w, j, out)
	}

	if *space != "" {
		sp, err := client.DialWait(ctx, *space, 10*time.Minute)
		if err != nil {
			return err
		}
		defer sp.Close()
		return work(ctx, sp, lm, q, "gsm8k-"+uuid.NewString(), *workers)
	}

	ps, err := problems(*problemsN)
	if err != nil {
		return err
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
	fmt.Printf(
		"GSM8K: %d problems, %s at temperature %g, QUORUM(%d, %d), %d local workers\n",
		len(ps),
		*name,
		*temperature,
		*n,
		*m,
		*workers,
	)
	t, err := eval(ctx, s, lm, ps, q, *workers)
	if err != nil {
		return err
	}
	fmt.Printf(
		"QUORUM(%d, %d): %d of %d right (%.0f%%); decided by the first %d: %d\n",
		*n,
		*m,
		t.Right,
		t.Problems,
		pct(t.Right, t.Problems),
		*n,
		t.Agreed,
	)
	fmt.Printf(
		"first answer alone: %d of %d right (%.0f%%)\n",
		t.FirstRight,
		t.Problems,
		pct(t.FirstRight, t.Problems),
	)
	fmt.Printf("%s wall\n", time.Since(start).Round(time.Second))
	return shutdown(ctx, linger)
}

func pct(a, b int) float64 {
	if b == 0 {
		return 0
	}
	return 100 * float64(a) / float64(b)
}
