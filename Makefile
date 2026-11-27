# Checks and measurements.
#
#   make fmt      gofmt, goimports, and golines (splits lines over 100 columns)
#   make check    ast-grep, golangci-lint, go test and a go.mod tidy check
#   make hello    serves hello, an open space, on localhost:7777
#   make full     make check, the race detector, each benchmark once and the
#                 property grinds, in about two minutes
#   make bench LABEL=base [RUN=regex]     -count=6, to .perf/LABEL/bench.txt
#   make compare OLD=base NEW=after       benchstat; trust p < 0.05 only
#   make prof LABEL=x PKG=./tuplespace RUN=regex
#                                         CPU and heap profiles, separate runs
#
# .kiro/steering/performance.md says how to read the results.

SHELL := bash
.SHELLFLAGS := -eu -o pipefail -c
export PATH := $(PATH):/opt/homebrew/bin:/usr/local/bin:/usr/local/go/bin:$(HOME)/go/bin

.PHONY: hello fmt check lint test tidy full race bench-once grind bench compare prof

hello:
	go run ./apps/hello

fmt:
	golangci-lint fmt

check: lint test tidy

lint:
	ast-grep scan
	golangci-lint run ./...

test:
	go test ./...

tidy:
	@test -z "$$(go mod tidy -diff 2>&1)" || { echo "go.mod is not tidy: run go mod tidy"; exit 1; }

full: check race bench-once grind

race:
	go test -race ./...

bench-once:
	go test -run='^$$' -bench=. -benchtime=1x ./...

grind:
	go test ./tuplespace -rapid.checks=20000
	go test ./client -run TestClientIsFaithful -rapid.checks=3000
	go test ./srv -run TestDecisionsFollowRules -rapid.checks=3000

# -count=6 is the least that gives benchstat a confidence interval.
bench:
	@test -n "$(LABEL)" || { echo "usage: make bench LABEL=name [RUN=regex]"; exit 2; }
	mkdir -p .perf/$(LABEL)
	go test -run='^$$' -bench='$(or $(RUN),.)' -benchmem -count=6 ./... | tee .perf/$(LABEL)/bench.txt

compare:
	@test -n "$(OLD)" -a -n "$(NEW)" || { echo "usage: make compare OLD=name NEW=name"; exit 2; }
	benchstat .perf/$(OLD)/bench.txt .perf/$(NEW)/bench.txt

# The heap profile gets its own run. -test.memprofilerate=1 records every
# allocation, and its stack walks would skew a CPU profile.
prof:
	@test -n "$(LABEL)" -a -n "$(PKG)" -a -n "$(RUN)" || \
		{ echo "usage: make prof LABEL=name PKG=./pkg RUN=regex"; exit 2; }
	mkdir -p .perf/$(LABEL)
	go test -c -o .perf/$(LABEL)/pkg.test $(PKG)
	.perf/$(LABEL)/pkg.test -test.run='^$$' -test.bench='$(RUN)' -test.benchtime=3s \
		-test.cpuprofile=.perf/$(LABEL)/cpu.pprof | grep -E '^(Benchmark|FAIL|---)'
	.perf/$(LABEL)/pkg.test -test.run='^$$' -test.bench='$(RUN)' -test.benchtime=1s \
		-test.memprofile=.perf/$(LABEL)/mem.pprof -test.memprofilerate=1 >/dev/null
	go tool pprof -top -cum -focus='github.com/dmw2151/haunting-at-home/' -nodecount=25 \
		.perf/$(LABEL)/pkg.test .perf/$(LABEL)/cpu.pprof 2>/dev/null | sed -n '/flat%/,$$p'
	go tool pprof -sample_index=alloc_space -top -nodecount=15 \
		.perf/$(LABEL)/pkg.test .perf/$(LABEL)/mem.pprof 2>/dev/null | sed -n '/flat%/,$$p'
	@echo "Drill in: go tool pprof -peek 'regex' .perf/$(LABEL)/pkg.test .perf/$(LABEL)/cpu.pprof"
