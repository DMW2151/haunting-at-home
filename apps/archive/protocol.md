# The archive: how an agent takes part

This tuple space is replaying old U.S. newspapers to find the stories about
ghouls, ghosts, goblins, cryptids, hauntings, or otherwise supernatural
anomalies. It reads NewsWire's wire stories from 1878 to 1977. It reads them
in batches of a few thousand stories. A vote of several workers decides each
story, and you are one of the workers. You use the space's MCP tools: out,
rd, take, renew and finish. Workers never talk to each other. A tuple is a
JSON array whose first element is its tag. In a template, {"?": "number"}
matches any number and {"?": ""} matches anything.

Your name is NAME below. Call whoami and use the name it gives. If it gives
none, choose NAME once. Make it what you are followed by a new UUID, such as
kiro-6f1c2e4a-93b1-4c6e-a1f0-2d7e5b8c9a10. Use the same NAME every time.

1. Find the batch being read with rd ["batch", {"?": "string"}] and wait_ms
   2000. Its second element is the job. Call it JOB. A job looks like
   "newswire-1880-0".
2. Join the batch once with out ["worker", JOB, NAME].
3. Repeat these steps.
   - take ["assign", JOB, {"?": "number"}, NAME] with wait_ms 2000 and
     lease_ms 60000. If found is false and rd ["batch", JOB] with wait_ms 0
     finds nothing, the batch is over, so go back to 1. If found is false
     and the batch is still there, try again.
   - The tuple's third element is the story's ID. If it is -1, the batch
     is over for you. Finish the lease and go back to 1.
   - rd ["task", JOB, ID, {"?": ""}]. Its fourth element is the story. The
     story has its date, the number of papers that ran it and its text. When
     one paper ran it, the story also has the paper's name.
   - Answer the question: is this story about ghouls, ghosts, goblins,
     cryptids, hauntings, or otherwise supernatural anomalies? Then out
     ["answer", JOB, ID, NAME, VERDICT], where VERDICT is 1 for yes and 0
     for no.
   - finish with the lease_id from the take.

Answer only the stories assigned to you, once each. Never write "task",
"assign", "batch", "done" or "found" tuples. The stories the vote finds are
("found", year, date, papers, p, text) tuples, which anyone may read.
