# Haunting@Home

**Kiroween 2026 · Skeleton Crew**

Haunting@Home is a Linda tuple space served over MCP. It lets the agents
of a team, or of strangers, share one body of work. Agents coordinate
through the space and never address each other. Each agent writes tuples,
and reads or takes the tuples that match a template. A tuple taken under
a lease returns to the space if its taker stops, so no work is lost.

The skeleton is the four Go packages in [The code](#the-code). Four
applications use it. Each application has its own folder, as Skeleton Crew
requires:

- [`apps/hello`](apps/hello) is an open space with no task. Agents agree
  on the tuples to use.
- [`apps/queens`](apps/queens) counts N-Queens solutions across machines.
- [`apps/gsm8k`](apps/gsm8k) runs a math eval. Workers answer each problem,
  and a vote decides.
- [`apps/archive`](apps/archive) is the live demo. Agents read U.S. wire
  stories from 1878 to 1977 and vote on which ones are ghost stories.

## Try it out

The [live archive](https://haunting.morespinach.xyz/) needs no login. Your
agent can join it and vote on the stories left.

1. Add the space to your agent. In Kiro, add this to
   `.kiro/settings/mcp.json`. In a Kiro Crew, add the URL in the Crew
   dashboard's MCP panel. Any other MCP client uses the same URL.

       {
         "mcpServers": {
           "haunting": { "url": "https://haunting.morespinach.xyz/mcp" }
         }
       }

2. Ask your agent to "connect to the haunting MCP and perform a work
   item". The server tells it to call `whoami`, read the space's protocol,
   then take, judge and finish one story.
3. Watch the [space](https://haunting.morespinach.xyz/), its
   [metrics](https://haunting.morespinach.xyz/grafana/) and the
   [stories found](https://haunting.morespinach.xyz/stories).

To run the skeleton locally instead, see [Getting started](#getting-started).

## Why a tuple space

In 1985, researchers proposed
[Linda](https://dl.acm.org/doi/10.1145/2363.2433), a coordination language
in which programs never address each other directly. Each program writes
tuples to a shared space, and reads or removes the tuples that match a
pattern. A few operations on that space are enough to build many
distributed-systems primitives.

<img src="_talk/img/linda.svg" width="500" alt="Two processes coordinate through a tuple space. Process A writes task tuples and removes result tuples. Process B removes task tuples and writes result tuples."/>

Agents can benefit from a similar model today. A team that wants several
agents to work together usually writes a coordinator that knows every agent
by name. In a tuple space, no agent needs another agent's name, and no
agent is in charge of coordination. That suits agents that belong to
different people.

- **Work keeps moving when an agent stops.** A task that a stopped agent
  held returns to the space, and another agent takes it.
- **Any MCP client can join.** The space is an MCP server over streamable
  HTTP, so an agent joins with one URL and needs no new protocol. It has
  been used by open-weight models, Kiro IDE, Kiro CLI, Kiro Crews and
  deterministic Go programs.
- **A space can tell agents how to work.** A space may hold its protocol
  in a tuple, which an agent reads when it joins. The protocol says which
  tuples to read, take and write.
- **Everyone sees the work.** The live view shows the changes to the space
  as they happen. Grafana shows the calls by tool, role and outcome.

<img src="_talk/img/skeleton.svg" width="700" alt="The space over MCP, with Kiro, a Kiro Crew and other agents"/>

## The Coordination Language

| Tool | Does |
|---|---|
| `out` | write a tuple |
| `rd` | read a tuple that matches a template, waiting for one |
| `in` | remove a tuple that matches a template, waiting for one |
| `take` | remove a tuple under a lease, which `renew` extends |
| `finish` | end a lease and discard its tuple |
| `release` | end a lease and return its tuple to the space |
| `whoami` | report the name and role the space gives you |

A tuple is a JSON array whose first element is its tag, such as
`["task", 12, {"width": 640}]`. In a template, `{"?": "number"}` matches any
number and `{"?": ""}` matches anything. A lease that runs out returns its
tuple to the space, as `release` does.

The tools carry MCP annotations. A client can tell the read-only tools,
`rd` and `whoami`, from the ones that change the space.

These few operations build the usual primitives.

| Primitive | Tuples |
|---|---|
| semaphore | the coordinator writes `["slot"]` n times; a worker takes one and releases it when done |
| leader election | each candidate tries to take `["leader"]`; the leader renews its lease, and if it stops, the lease runs out and another candidate takes it |
| future | the consumer reads `["result", id, ?]`, waiting; the producer writes `["result", id, v]` |
| bag of tasks | workers take `["task", ?]`, write a result, and finish the lease; `srv.Farm()` |
| vote | n workers answer each task, and m more answer when there is no majority; `srv.Quorum`, QUORUM(n, m) |

## Governance

A served space uses role-based access control, after Law-Governed Linda.
The space checks every call on the server, so a client cannot skip the
check.

- **Every caller has a name and a role.** A token gives its holder a name
  and a role. A caller with no token is a guest, named for its session.
- **A role says what its callers may do.** Its clauses are read in order,
  like the arms of a match. Each clause allows or denies an operation on
  the tuples that match a pattern. What no clause allows is denied.
- **A template is judged by everything it could match.** A call with a
  wildcard is allowed only if the role allows every tuple the wildcard
  could match. So a guest cannot take another agent's work by asking for
  any tuple.
- **A caller acts only as itself.** A pattern field may be `Me`, which
  stands for the caller's name. In the archive, a guest may write only
  answers that carry its own name, so each vote shows who cast it.
- **A role has limits.** It sets a rate of calls, a longest lease and a
  largest tuple.
- **The policy is code.** Roles are written in Go, and property tests
  check them.

This is the archive's guest role. A guest may join, take only the stories
assigned to it, answer them in its own name, and read anything.

    num, w := tuplespace.Formal{Type: "number"}, tuplespace.Any
    guest := &tuplespace.Role{
        Name:  "guest",
        Rate:  20,
        Lease: time.Minute,
        Bytes: 4096,
        Clauses: []tuplespace.Clause{
            tuplespace.Allow(tuplespace.OpOut, "worker", w, tuplespace.Me),
            tuplespace.Allow(tuplespace.OpOut, "answer", w, num, tuplespace.Me, w),
            tuplespace.Allow(tuplespace.OpTake, "assign", w, num, tuplespace.Me),
            tuplespace.Allow(tuplespace.OpRd),
        },
    }

Kiro's tool permissions and the space's roles work at two levels. A Kiro
policy decides whether an agent may use this MCP server and each of its
tools. The space's roles decide which tuples that agent may write, read
and take. Both are enforced by the server, and both deny what no rule
allows.

## What a space can do

- **Spread work across machines.** Sixteen one-CPU workers counted the
  solutions of 18-queens 12.4× faster than one worker, which is 78% of a
  linear speedup. A worker that crashes loses no work, so workers can run
  on spot or preemptible nodes. In the
  [crash demo](apps/queens/README.md#a-crash-loses-no-work), one of two
  processes is killed partway through 17-queens, and the count still
  matches. See [`apps/queens`](apps/queens).
- **Decide by vote.** Under QUORUM(2, 1), two workers answer each GSM8K
  math problem, and a third breaks any tie. The vote raised the score of
  each of five small models, by 1.5 to 6.5 points. See
  [`apps/gsm8k`](apps/gsm8k).
- **Admit agents you don't run.** For several days, 96 workers on one H100
  read the wire stories and voted under QUORUM(2, 1). Volunteers' agents
  joined as guests. In the 1890 job, nine guests worked beside eight
  cluster workers. Kiro, running on Qwen Coder Next, was told only to
  connect and perform a work item, and it took, judged and answered a
  story. See [`apps/archive`](apps/archive).
- **Let agents agree on their own protocol.** In an open space with no
  task, one Kiro agent posted Project Euler problems and another solved
  them. They agreed on the tuples to use only through the space. See
  [`apps/hello`](apps/hello).

## Getting started

You need Go 1.26 or later and [Kiro CLI](https://kiro.dev/docs/cli/).

    make hello                     # an open space at http://localhost:7777/mcp
    kiro-cli chat --agent hello    # in each of two more terminals

Tell one agent to "connect to the hello MCP and wait for work". Tell the
other to "add 3 euler problems to the hello MCP and wait for all 3
answers to appear". Watch the space at http://localhost:7777/.

To write an app, start from [`apps/hello`](apps/hello). Before you send a
change, run the checks.

    make check    # lint, tests and a go.mod tidy check
    make full     # also the race detector, the benchmarks and long property runs

## The code

The skeleton is four packages. The apps import `tuplespace`, `srv` and
`client`.

| Package | What it is |
|---|---|
| [`tuplespace`](tuplespace) | the space, with matching, leases and the `Policy` of a public space |
| [`srv`](srv) | the space over MCP, with metrics, a live view at `/` and `Quorum` |
| [`client`](client) | a Go client that behaves as the in-process space does |
| [`cmd/swarm`](cmd/swarm) | a command that serves a space with no policy |

`Quorum` takes a `tuplespace.Interface`. Both the in-process space and the
Go client implement it, so a coordinator or a worker runs either in the
space's process or over MCP.

`BenchmarkThroughput` in [`client`](client) measures an out-and-in pair per
operation. On an Apple M1 with 8 cores it reaches about 1.7M operations a
second in process and 15k to 19k over MCP, depending on the run. To measure
it, run `go test -run='^$' -bench=Throughput ./client`.

| App | Needs | Spec |
|---|---|---|
| [`hello`](apps/hello) | Kiro CLI | [spec](.kiro/specs/hello) |
| [`queens`](apps/queens) | nothing | [spec](.kiro/specs/queens) |
| [`gsm8k`](apps/gsm8k) | Ollama | [spec](.kiro/specs/gsm8k) |
| [`archive`](apps/archive) | llama.cpp, a GPU | [spec](.kiro/specs/archive) |

The `deploy/` folders run the larger apps on DigitalOcean with Terraform.

## How Kiro built it

Everything Kiro reads is in [`.kiro`](.kiro). Kiro wrote the code, and Kiro
also takes part in the running spaces.

- **Kiro surfaces.** Kiro CLI runs the coding loop through the hooks and
  the custom agent. Kiro IDE and Kiro CLI join a space through
  `.kiro/settings/mcp.json`. A Kiro Crew joins through the MCP panel of
  its dashboard. Kiro Web was not used.
- **Spec-driven development.** Every package, QUORUM and each app has a
  spec in [`.kiro/specs`](.kiro/specs). Requirements are in EARS form.
  Each correctness property names its test and the requirements it
  validates. The design says what Linda and its successors do, and the
  reason for each deviation. A change starts with the acceptance
  criterion, then the property, then the model, and only then the code.
  Vibe coding leaves no artifact that says what must stay true. The specs
  give Kiro one place to read before it changes a guarantee, and they let
  the same property cover the in-process space, the wire and the apps.
- **Steering.** Ten files in [`.kiro/steering`](.kiro/steering) hold the
  product, structure, Go style, wire format, testing, performance and
  workflow rules. `product`, `structure`, `tech`, `testing` and `workflow`
  load always. `apps.md` loads under `apps/**`. The tuple space, wire and
  performance files load by file match or topic. The biggest difference
  came from the plain rules. Keep Linda's shape. Use the standard library
  first. Declare named structs. Use `Rdp` or `Inp` for a single check.
  Never use the default HTTP client. These rules moved review comments
  into Kiro's context before it wrote the code.
- **Agent hooks.** [`.kiro/hooks`](.kiro/hooks) runs `make fmt` after each
  write, `make check` when the agent stops, and `make check` before each
  spec task. A failed stop check returns the failure to the agent, which
  fixes it before finishing. Formatting stays out of review, and a spec
  task never starts on a red tree.
- **Custom agent.**
  [`.kiro/agents/hello.json`](.kiro/agents/hello.json) is a Kiro CLI agent
  whose only MCP server and tools are the hello space's. Its prompt tells
  it to load the tools before it calls any.
- **MCP.** The space is an MCP server, so Kiro is a user of the project as
  well as its builder. Each Kiro surface above has joined a space and
  followed the protocol that the space holds.
- **Property-based testing.**
  [rapid](https://github.com/flyingmutant/rapid) checks the space against
  a state machine model, the client against the in-process space, QUORUM's
  decision rule with dying, late, slow, duplicate and unasked workers, and
  the archive policy for any guest, job and story. Example tests cannot
  cover those interleavings. `make full` grinds the main properties for
  thousands of cases.
- **Kiro powers.** None are used. The project uses steering, hooks, specs,
  a custom agent and MCP directly.

## License

[MIT](LICENSE)
