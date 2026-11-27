---
inclusion: always
---

# Tech and style

- Write Go as the Google Go style guide and Effective Go describe. `go.mod`
  gives the version.
- Correctness first. Simplicity serves correctness. There is no line budget.
- Do not write a small helper where a standard call, a known package or
  inline code does the job.
- Do not ignore an error. `.golangci.yml` excludes only closes and removals
  with nothing to act on. Do not add `//nolint`.
- Declare each struct as a named type at package level, with a doc
  comment. This includes test cases and decoded JSON. `struct{}` alone is
  permitted. ast-grep enforces this (`named-structs-only`).
- A doc comment says what the code does and why. It does not restate the
  name.
- Write plain sentences everywhere: in comments, docs, specs, the talk and
  the UI. Each sentence has one idea, a subject and a verb. Do not join two
  ideas with a comma or a colon ("the space: a smarter queue"), write
  taglines ("popped, not slopped"), or add asides the reader does not need.
  Split two complex ideas into two sentences. Headings are plain noun
  phrases. A plain list of names is fine.
- Keep lines to 100 columns. `make fmt` runs gofmt, goimports and golines,
  which split longer lines, and a hook runs it after each write. Prefer
  whitespace to dense lines. A call or literal that does not fit on one
  line usually reads best with one element a line. A struct literal of many
  fields reads best with one field a line. Use judgment. A call such as
  `addTool(s, g, "out",` reads better with its short leading arguments
  together.
- Use the primitives of a library. Read `go doc -all` before you write
  scaffolding.
- Use an `http.Client` with a timeout, never `http.DefaultClient`. To check
  once, use `Rdp` or `Inp`, not a cancelled context. ast-grep enforces both.
- Use the standard library first. Use a known package before code of your
  own. The skeleton uses the MCP Go SDK, `google/uuid`, `google/btree`,
  `google/jsonschema-go`, `prometheus/client_golang`, `gammazero/deque`,
  `golang.org/x/sync`, `x/time` and `x/oauth2`. gsm8k also uses
  `ollama/ollama/api`, and archive uses `x/text`. The tests use
  `google/go-cmp` and `pgregory.net/rapid`. Ask before you add a dependency
  to production code.

## Commands

    make fmt     # gofmt, goimports, golines (the format hook runs it)
    make check   # ast-grep, golangci-lint, go test, go.mod tidy
    make full    # check, -race, each benchmark once, property grinds (about 2 min)
    make bench   # and compare, prof: see performance.md

Change a command in the Makefile, not in a document.
