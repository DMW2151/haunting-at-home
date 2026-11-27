# Requirements Document

## Introduction

The archive replays old U.S. newspapers through a public tuple space. It
reads NewsWire's 2.7 million wire stories (1878–1977), which come from
Hugging Face.
Always-on workers ask a model whether each story is about ghouls, ghosts,
goblins, cryptids, hauntings or other supernatural anomalies. QUORUM(n, m)
decides each story. The archive runs on one Kubernetes cluster with a
storage shim, Prometheus and Grafana. Anyone may watch and work.

## Glossary

- **Archive**: the command in `apps/archive`. It runs the space, its policy
  and the Coordinator (`-serve`), a Worker (`-join`) or the Store
  (`-store`).
- **Collection**: NewsWire, the dataset of Stories on Hugging Face that the
  Archive reads one year at a time.
- **Coordinator**: the part of the Archive that replays each year of the
  Collection in chunks. Each chunk is the QUORUM(n, m) job
  newswire-YEAR-CHUNK.
- **Store**: the storage shim. It serves the years of the Collection as
  Stories. The first time a client asks for a year, it gets the year from
  Hugging Face and converts it.
- **Story**: a task. It holds the date of an article, the number of papers
  that ran it, the name of the paper if there is one, and the text.
- **Batch**: the tuple ("batch", job). It is present while the job runs.
- **Worker**: a client that asks h2o-lightning-4b for the verdict on each
  Story. llama-server serves the model. The verdict is 1 if the Story is
  supernatural, 0 if it is not, and -1 if the model cannot judge it.
- **Find**: a Story whose decision is at or over the threshold. It is kept
  as ("found", year, date, papers, p, text).

## Requirements

### Requirement 1: Replay

**User Story:** As the operator, I want the newspapers replayed in order with each story decided by a vote, so that the Archive runs always on and one model's mistake is outvoted.

#### Acceptance Criteria

1. THE Coordinator SHALL replay the years of the Collection in order. It SHALL split each year into chunks of the Stories it reads from the Store. It SHALL run each chunk as a QUORUM(n, m) job, with the job's Batch present while the job runs.
2. THE Coordinator SHALL treat a year that the Store lacks as a year with no Stories.
3. WHEN a chunk is done, THE Coordinator SHALL remove the tasks and the Batch of its job, keep its Finds, and record the chunk as done. WHEN a year is done, THE Coordinator SHALL record the year as done. After a restart, THE Coordinator SHALL resume at the first chunk that is not done, with the Finds from before it.

### Requirement 2: Finds

**User Story:** As a viewer, I want the supernatural stories kept and shown, so that the Archive grows.

#### Acceptance Criteria

1. WHEN a Story is decided at or over the threshold, THE Coordinator SHALL at once write it as a Find to the space, and write it with its votes to found.jsonl. It SHALL not keep a Story twice when a year is replayed after a restart.
2. THE Archive SHALL serve the Finds at /stories, newest first, with their date, and with their text escaped. It SHALL show at most `?n=` Finds, and only those whose text contains `?q=` in any case. It SHALL serve the same Finds as JSON at /stories.json.

### Requirement 3: The Store

**User Story:** As the operator, I want each year fetched from Hugging Face once and served from my own storage, with only its Stories kept.

#### Acceptance Criteria

1. THE Store SHALL serve a year of the Collection as its Stories. It SHALL get the year from its source and convert it the first time a client asks for it, and serve its own copy after that.
2. THE Store SHALL serve only the years of the Collection. It SHALL serve a year that its source lacks as a year with no Stories.

### Requirement 4: Workers

**User Story:** As the operator, I want workers that wait for their model, survive its faults, and never share a name.

#### Acceptance Criteria

1. THE Worker SHALL work under the name that `whoami` gives it, which is the name of its token or a guest name for its session. In an open space, it SHALL use the name h2o-lightning-4b followed by a new UUID.
2. THE Worker SHALL wait for llama-server to serve the model before it judges a Story. It SHALL answer -1 for a Story that the model fails to judge three times.

### Requirement 5: The policy

**User Story:** As the operator of a public space, I want anyone to watch and work, each only as itself, so that strangers can join and cannot vote as someone else.

#### Acceptance Criteria

1. THE policy of the Archive SHALL let a guest read any tuple. It SHALL let a guest join, take its own assignments and answer them, but only under its own name.
2. THE policy SHALL let the coordinator Role do any operation.
3. WHERE `-tokens` is given, THE Archive SHALL grant each token in the file its name and Role. It SHALL refuse a file that does not parse.
