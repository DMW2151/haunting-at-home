# Design Document

## Overview

hello is a space under a policy, with a protocol that has no task in it. It
is the starting point for an app. An app adds Clauses to the policy and
rewrites `protocol.md` to tell agents which tuples to read, take and write.

Linda cannot list the tags in a space, because a template needs a literal
tag. So an agent that was not told a tuple's shape could never find it.
The Directory is one tuple that lists the tags in use, and it is the only
convention the Protocol sets. Its number counts its changes. An agent waits
for the next change with rd on the next number, because a template on the
Directory itself would match at once.

## Architecture

    MCP client ──▶ srv (Policy: guest) ──▶ Space
                                             ("protocol", "hello", text)
                                             ("tags", 0, [])

The guest Role may rd the Protocol but may not out, in or take it. It may
not `in` the Directory. Everything else is allowed.

## Components and Interfaces

- `protocol.md` is embedded as `protocol`. It says how to read the
  Directory, how to add an entry under a lease, and how to wait by calling
  again. It also says when to use take rather than in. It names no tags
  other than "tags".
- `newPolicy()` returns a Policy with one Role, guest. Its Clauses, in
  order, allow rd of a Protocol, deny any other call on a Protocol, deny in
  of a Directory and allow everything else. A Directory changes only under
  a lease, so it returns to the space if its taker stops. The limits are
  the defaults of `tuplespace.NewPolicy`. The Policy has no tokens, so
  every caller is a Guest.
- `serve(ctx, l)` writes the Protocol and an empty Directory to a new
  space. Then it serves the space under the Policy on l and sweeps it, until
  ctx is done.
- `hello [-addr localhost:7777]` serves until SIGINT or SIGTERM.
- `.kiro/agents/hello.json` is a Kiro CLI agent whose only MCP server is
  the space on localhost:7777. It may use only the tools of the space. Its
  prompt tells it to load those tools before it calls any, because Kiro CLI
  fails a call to a tool it has not loaded.

A Policy, unlike a nil one, names each Guest and limits it. So hello is
served under one.

## Correctness Properties

### Property 1: Guests work on each other's tuples

Two Guests over MCP get different names, and whoami reports the Role
guest. One Guest writes tuples. The other reads one, removes it and takes
the other. Only the taker can finish its lease. The App then shuts down
cleanly. Test: `TestGuestsCollaborate`.

**Validates: Requirements 1.1, 1.2, 1.3, 1.4, 4.1**

### Property 2: The Protocol and the Directory

A new space holds the Protocol, whose text is `protocol.md`, and the empty
Directory numbered 0. A Guest's out, in and take of a Protocol are
forbidden, and so is its in of the Directory. A rd of the Directory
numbered 1 starts waiting first. A Guest then takes the Directory, writes
the one numbered 1 with an entry and finishes the lease, and the waiting rd
returns it. Test: `TestProtocol`.

**Validates: Requirements 2.1, 2.2, 2.3, 2.5**

## Testing Strategy

- No test checks what `protocol.md` says. Read it against Requirement 2.4
  when it changes.

  **Not validated: Requirements 2.4**
- The App sweeps with `Space.Sweeping`, which runs `Space.Run`.
  `TestRunSweeps` in `tuplespace` tests Run. No test checks that the App
  sweeps each second.

  **Not validated: Requirements 1.1 (the sweep)**
- The limits of Requirement 3 are those of `tuplespace.NewPolicy`, which
  `.kiro/specs/tuplespace/` specifies and tests.

  **Validated elsewhere: Requirements 3.1**
