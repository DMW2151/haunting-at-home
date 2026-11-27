# Requirements Document

## Introduction

The package `tuplespace` holds the Space, its wire form and the policy of a
served space. The rest of the project builds on these guarantees. Each acceptance
criterion is a guarantee of the code, traced in the design to the tests that
prove it. The package doc states the same guarantees in prose. A change to
one changes the other.

The policy follows Law-Governed Linda (Minsky and Leichter). In it, each
operation of a process passes through a controller that enforces the policy
of the space. The
Space keeps the semantics of Linda. The policy applies at the boundary, through
a Guard. Code in the process of the Space is trusted.

## Glossary

- **Space**: a tuple space, `tuplespace.Space`, safe for concurrent use.
- **Tuple**: a non-empty string tag and an ordered list of JSON values, its
  fields.
- **Template**: a tag and a list of fields, each a Formal or a literal, that
  selects Tuples.
- **Formal**: a typed wildcard in a Template. Its type is a JSON type name
  (null, boolean, number, string, array or object), or "" for any value.
- **Lease**: a hold on one Tuple, made by Take, named by an ID, and ended by
  Finish, Release or expiry.
- **Live Lease**: a Lease that has not ended and has not expired.
- **Stored**, **Leased**, **Gone**: the states of a written Tuple. A Stored
  Tuple is visible to Rd, In, Rdp, Inp and Take. A Leased Tuple is held under
  one Live Lease. A Gone Tuple was returned by In or Inp, or ended by Finish.
- **Wire_Form**: the JSON form of a Tuple or Template. It is an array whose
  first element is the tag and whose other elements are the fields. Each
  Formal is written as {"?": type}.
- **Done context**: a context that is cancelled or past its deadline.
- **Policy**: the Roles of a served Space, written in Go, and the grants of its
  Tokens.
- **Caller**: the maker of a request over the wire. A Caller has a Name and
  a Role.
- **Token**: a bearer secret that a Policy maps to a Name and a Role. The Policy
  holds only its SHA-256.
- **Role**: an ordered list of Clauses and a set of limits. The limits are a
  rate of calls a second with a burst, a longest Lease and a largest Tuple
  in bytes.
- **Clause**: an operation (out, rd, in, take or any), a Pattern (or any)
  and a verdict of allow or deny.
- **Pattern**: a Template whose fields may also be `tuplespace.Me`, which
  stands for the Name of the Caller.
- **Applies**: a Clause Applies to a request if its operation is the
  operation of the request or any, and its Pattern, with Me as the Name of
  the Caller, Overlaps the Template of the request. A Tuple is a Template of
  literals.
- **Overlap**: two Templates Overlap if some Tuple matches both.
- **Cover**: a Template Covers another if it matches every Tuple that the
  other matches.
- **Guard**: a Space as a Policy lets its Callers use it.
- **Holder**: the Caller that took a Lease.

## Requirements

### Requirement 1: Writing tuples

**User Story:** As an agent, I want to write tuples that mean the same in every process, so that any other agent can match them.

#### Acceptance Criteria

1. WHEN Out is called with a Tuple whose tag is non-empty and whose fields encode as JSON, THE Space SHALL store a copy of the Tuple.
2. THE Space SHALL store each field as encoding/json decodes the JSON of the field, so that a Go value and its JSON are the same field.
3. IF Out is called with a Tuple whose tag is empty, THEN THE Space SHALL reject the Tuple with ErrInvalidTuple.
4. IF Out is called with a Tuple that has a field that is a Formal or an object of the form {"?": string}, THEN THE Space SHALL reject the Tuple with ErrInvalidTuple.
5. IF Out is called with a Tuple that has a field that does not encode as JSON, THEN THE Space SHALL reject the Tuple with ErrInvalidTuple.

### Requirement 2: Matching

**User Story:** As an agent, I want templates with typed wildcards in any position, so that I can select tuples as Linda does.

#### Acceptance Criteria

1. THE Space SHALL match a Template to a Tuple if and only if the tags are equal, the numbers of fields are equal, and each field of the Template matches the field of the Tuple at the same position.
2. THE Space SHALL match a Formal field to each value of the JSON type of the Formal, and a Formal of type "" to each value.
3. THE Space SHALL match a literal field to each value that is equal to the literal as JSON, so that 1 matches 1.0 and a struct matches the equal object.
4. IF the tag of a Template is empty, THEN THE Space SHALL reject the Template with ErrInvalidTemplate.
5. IF the type of a Formal is neither a JSON type name nor "", THEN THE Space SHALL reject the Template with ErrInvalidTemplate.
6. IF a literal field of a Template contains a Formal or an object of the form {"?": string} at any depth, THEN THE Space SHALL reject the Template with ErrInvalidTemplate.

### Requirement 3: Wire form

**User Story:** As an agent written in any language, I want tuples and templates to mean the same as JSON as they do in Go, so that the wire adds nothing and loses nothing.

#### Acceptance Criteria

1. THE package SHALL encode each Tuple, and each Template that has a Wire_Form, as its Wire_Form.
2. WHEN a Template is decoded from its Wire_Form, THE Space SHALL accept the decoded Template if and only if it accepts the original, and SHALL compile both to the same Template.
3. WHEN a Tuple is decoded from its Wire_Form, THE Space SHALL accept the decoded Tuple if and only if it accepts the original, and SHALL store the same Tuple for both.
4. IF a JSON value is not an array whose first element is a string, THEN THE package SHALL fail to decode it as a Tuple with ErrInvalidTuple, and as a Template with ErrInvalidTemplate.
5. IF a Template has a literal field that would encode as the Wire_Form of a Formal, THEN THE package SHALL fail to encode the Template with ErrInvalidTemplate.

### Requirement 4: Reading and removing

**User Story:** As an agent, I want to read or remove the oldest matching tuple, and to wait for one if necessary, so that I can coordinate without polling.

#### Acceptance Criteria

1. WHEN Rd is called with a Template that matches a Stored Tuple, THE Space SHALL return a copy of the oldest matching Stored Tuple and leave the Tuple Stored.
2. WHEN In is called with a Template that matches a Stored Tuple, THE Space SHALL remove the oldest matching Stored Tuple and return it.
3. WHILE no Stored Tuple matches the Template of a caller, THE Space SHALL block the caller's Rd, In or Take until a matching Tuple is Stored or the context is done. If the context is done first, THE Space SHALL return the error of the context.
4. WHEN Rd, In or Take is called with a Done context, THE Space SHALL check for a match once and return without blocking.
5. THE Space SHALL keep its Tuples apart from the values of callers, so that a change a caller makes to a value it wrote or received changes no Stored or Leased Tuple.
6. WHEN Rdp or Inp is called, THE Space SHALL return at once with the oldest matching Stored Tuple and whether one matched. Inp SHALL remove the Tuple, and Rdp SHALL leave it Stored.

### Requirement 5: Leases

**User Story:** As a worker, I want to take a tuple under a lease, so that my work returns to the space if I crash.

#### Acceptance Criteria

1. WHEN Take is called with a Template that matches a Stored Tuple and a positive duration, THE Space SHALL make the oldest matching Stored Tuple Leased. The new Lease SHALL have a new ID and expire after the duration. THE Space SHALL return the Lease.
2. WHEN Renew is called with the ID of a Live Lease and a positive duration, THE Space SHALL set the Lease to expire the duration from now and SHALL return the new expiry.
3. WHEN Finish is called with the ID of a Live Lease, THE Space SHALL end the Lease and make its Tuple Gone.
4. WHEN Release is called with the ID of a Live Lease, THE Space SHALL end the Lease and make its Tuple Stored.
5. IF Renew, Finish or Release is called with an ID that is not the ID of a Live Lease, THEN THE Space SHALL return ErrUnknownLease.
6. IF Take or Renew is called with a duration that is not positive, THEN THE Space SHALL return an error.
7. IF a Lease expires before its holder calls Finish, THEN THE Space SHALL make the Tuple of the Lease Stored and reject the later Finish of the holder with ErrUnknownLease. This gives at-least-once processing.

### Requirement 6: Conservation and order

**User Story:** As an agent, I want each tuple to be in one place and to be found oldest first, so that no work is lost, duplicated or starved.

#### Acceptance Criteria

1. THE Space SHALL keep each written Tuple in exactly one state at each moment: Stored, Leased or Gone.
2. WHILE many callers Take at once, THE Space SHALL hold each Tuple under at most one Live Lease.
3. THE Space SHALL order Stored Tuples by first arrival, and SHALL return the oldest match from Rd, In, Rdp, Inp and Take.
4. WHEN a Tuple becomes Stored again by Release or by expiry, THE Space SHALL keep its position of first arrival.

### Requirement 7: Expiry and wakeups

**User Story:** As an agent, I want expired leases to return their work and waiting callers to wake, so that a crashed worker delays work by at most its lease.

#### Acceptance Criteria

1. WHEN an operation runs, THE Space SHALL first make the Tuples of expired Leases Stored, so that an expired Lease is never visible.
2. WHEN Out, Release or Sweep makes a Tuple Stored, THE Space SHALL wake each blocked caller, so that each caller whose Template matches the Tuple checks again.
3. WHILE Run is active, THE Space SHALL call Sweep at the interval of Run, and SHALL stop when the context of Run is done.

### Requirement 8: Observing

**User Story:** As an operator, I want several observers to watch a space change, so that the viewer and the metrics both see a job run and see work return when a worker dies.

#### Acceptance Criteria

1. THE Space SHALL call each observer with each change, in order. The changes are each Out, In, Take, renewal, Finish, Release and expiry. Each change SHALL carry its Tuple, and its Lease if it has one. THE Space SHALL call observers with nothing else.

### Requirement 9: Template algebra

**User Story:** As the author of a policy, I want templates compared as the space matches tuples, so that the policy means what the space does.

#### Acceptance Criteria

1. THE package SHALL report whether one Template Covers another, and whether two Templates Overlap, as its matching decides.
2. IF either Template is invalid, THEN it SHALL Cover and Overlap nothing.

### Requirement 10: The policy decides like a match

**User Story:** As the operator of a public space, I want to write who may do what as a short list of clauses, read top to bottom, so that I can read the policy at a glance.

#### Acceptance Criteria

1. WHEN a Caller writes a Tuple, THE Guard SHALL allow it if and only if the first Clause that Applies to the Tuple allows it.
2. WHEN a Caller reads, removes or takes with a Template, THE Guard SHALL find the first Clause that Covers the Template. It SHALL allow the request only if that Clause allows it and every earlier Clause that Applies to the Template also allows it. Otherwise it SHALL deny the request.
3. WHEN a Caller may read, remove or take with a Template, THE Caller SHALL also be allowed the same operation on each Tuple that the Template matches.
4. IF no Clause Applies, THEN THE Guard SHALL deny the request.
5. WHEN the Guard denies a request, THE Guard SHALL return ErrForbidden and change nothing.
6. IF a Clause's pattern is not a Template, THEN Allow and Deny SHALL panic, so that no malformed Deny fails open.

### Requirement 11: Leases belong to their holders

**User Story:** As a worker, I want no one else to renew, finish or release my lease, so that no one can steal or drop my work.

#### Acceptance Criteria

1. WHEN a Caller renews, finishes or releases a Lease that it does not hold, THE Guard SHALL return ErrUnknownLease and change nothing, as for a Lease that does not exist.
2. THE Guard SHALL cap a Lease that a Caller takes or renews at the longest Lease of its Role.

### Requirement 12: Limits

**User Story:** As the operator of a public space, I want the calls and writes of each caller bounded, so that no one can flood the space.

#### Acceptance Criteria

1. Of a Caller's calls, THE Guard SHALL admit at most the burst of its Role plus the Role's rate times the elapsed seconds. For each other call, it SHALL return ErrRateLimited with the wait until it admits the next call.
2. IF a Caller writes a Tuple whose JSON is larger than the largest Tuple of its Role, THEN THE Guard SHALL return ErrForbidden.

### Requirement 13: A policy in Go

**User Story:** As the author of an app, I want to write its policy in Go, so that the compiler checks it and no file can drift from the code.

#### Acceptance Criteria

1. THE Policy SHALL give each limit that a Role leaves zero its default. The defaults are 10 calls a second, a burst of twice the rate and at least 1, Leases of a minute, and Tuples of 64 KiB.
2. THE Policy SHALL refuse to grant a Token whose sum is not a SHA-256 in hex, or whose Role the Policy lacks.
3. WHEN a request carries a Token that the Policy grants, THE Policy SHALL admit it as the Name and Role of the Token.
