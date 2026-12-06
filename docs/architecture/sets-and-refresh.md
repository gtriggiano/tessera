---
description: "How tessera holds sets and databases in memory, checks their files, swaps new copies in atomically, and bounds the user-agent cache."
---

# Sets, databases and refresh

**tessera** decides from memory while its sets and databases change on disk. This page explains how it checks their files in the background and replaces a copy without stopping a decision, and how it bounds the user-agent cache.

## Copies in use and snapshots

tessera reads each set and each database into memory, as an immutable copy: the copy in use. It never changes a copy. A check that finds new valid content builds a new copy beside it, and replaces the old one in one atomic step.

A decision takes one snapshot when it starts: the copies in use at that moment, of the sets and of the databases. Every expression of the decision reads that snapshot, from the first rule to the last custom metric. The workers of the custom metrics read it too, after the response.

The diagram shows a set replaced while a decision is in progress.

```mermaid
sequenceDiagram
  accTitle: A copy replaced during a decision
  accDescr: Decision A takes a snapshot that holds copy 1 of a set. A refresher reads a new valid file into copy 2, and publishes it in one atomic step. Decision A goes on with copy 1 until it ends. Decision B, which starts after the swap, takes the new snapshot and reads copy 2. Copy 1 is freed once no decision holds it.
  participant A as Decision A
  participant S as Copies in use
  participant R as Refresher
  participant B as Decision B
  A->>S: Take a snapshot
  S-->>A: Copy 1
  R->>R: Read and parse the file
  R->>S: Publish copy 2, atomically
  B->>S: Take a snapshot
  S-->>B: Copy 2
  Note over A: Ends with copy 1
  Note over S: Copy 1 is freed once<br/>no decision holds it
```

This gives three properties:

- A decision never sees half of a change. Two rules, or a rule and an upstream header, never read two versions of a set.
- A decision never waits for a check, and a check never waits for a decision. Taking a snapshot is one read of memory, without a lock.
- A copy that a decision holds stays valid until the decision ends. The memory of an old copy is freed once no decision holds it.

## All or nothing

tessera reads a file whole, and uses it only when all of it is valid. One invalid value, or one ceiling exceeded, such as more entries than [`sets.<name>.max_entries`](../reference/configuration.md#sets-name-max-entries), rejects the whole file. tessera never uses part of a file.

Using the valid part of a file would lose entries, and a block list that loses entries allows what it should deny. Rejecting the file keeps the copy in use, and the denials it makes. A list cut at the end of a line is still valid, though: tessera cannot tell it from a shorter list.

tessera opens a file without waiting, and reads only a regular file, or a symbolic link to one. A named pipe could make a read wait forever. tessera reads the content through the descriptor that it opened, so the content and the identity it records belong to the same file. A failure inside tessera while it parses a file is recovered: tessera rejects the file as invalid.

At startup, a file that tessera cannot use is a configuration error, and tessera does not start ([Startup](./lifecycle.md#startup)). After startup, it changes nothing: the copy in use stays.

## Checks

Each set file and each database file has a refresher of its own, which checks the file every [`sets.<name>.refresh`](../reference/configuration.md#sets-name-refresh), [`enrichment.geo.refresh`](../reference/configuration.md#enrichment-geo-refresh) or [`enrichment.asn.refresh`](../reference/configuration.md#enrichment-asn-refresh). The interval counts from the end of the previous check, so two checks of one file never overlap. The refreshers start once tessera is ready.

Each check starts with the file identity. tessera reads the file when its identity is new or cannot be trusted. A failed, unchanged, or rejected check keeps the copy in use.

```mermaid
---
config:
  layout: grid
  flowchart:
    wrappingWidth: 260
  grid:
    columnGap: 52
    placements:
      stat: { row: 1, column: 1 }
      fromIdentity: { row: 1, column: 2 }
      read: { row: 2, column: 1 }
      fromContent: { row: 2, column: 2 }
      swap: { row: 3, column: 1 }
---
flowchart TD
  accTitle: One check of a set file or a database file
  accDescr: Each check starts with the identity of the file. A missing file, an error while checking or reading it, or a file that is not regular fails the check. Without reading the file, tessera reports unchanged when its trusted identity matches the copy in use. It reports rejected when the trusted identity matches the last rejected version. Otherwise, tessera reads and parses the file. Identical content is unchanged. Content that is invalid or exceeds a ceiling is rejected. Only valid, different content replaces the copy in use, in one atomic step.
  stat[Check the file identity] --> fromIdentity["Cannot check file → Failed<br/>Trusted current identity → Unchanged<br/>Trusted rejected identity → Rejected"]
  stat -->|no trusted match| read[Read and parse the file]
  read --> fromContent["Read error → Failed<br/>Same content → Unchanged<br/>Invalid content → Rejected"]
  read -->|new valid content| swap[Replace the copy atomically]
```

### File identity

A check first reads the state of the file, following symbolic links: its device, inode, size and modification time. These four values are the identity of a version of the file. A file replaced, renamed over or rewritten has another identity. When the identity is that of the copy in use, the check reads nothing.

When the identity differs, tessera reads the file, and computes the SHA-256 of its content as it reads. Content equal to that of the copy in use changes nothing. A Kubernetes ConfigMap volume gives every file a new identity when any of them changes: the files whose content is the same keep their copy.

tessera also remembers the identity of the last version that it rejected. A check that finds it again rejects it at once, without reading it. A large invalid file is then read once, not at every check.

### The 2-second margin

A file system records a modification time with its own precision: a nanosecond on ext4, XFS or APFS, a second on ext3 or HFS+, two seconds on FAT. A file rewritten in place, with the same size, within that precision keeps the identity of the version before. A check would then take the new content for the old.

tessera trusts an identity only once its modification time is at least 2 seconds older than the start of the read that found it. Until then, each check reads the file again, and content equal to that of the copy in use changes nothing. Git treats the files that it calls racily clean the same way. A modification time in the future, from a clock ahead, keeps the file read at each check until tessera's clock passes it. [`sets.<name>.refresh`](../reference/configuration.md#sets-name-refresh) states the rule.

### What a check reports

Each check counts in [`tessera_set_refreshes_total`](../reference/metrics.md#tessera-set-refreshes-total) or [`tessera_enrichment_database_refreshes_total`](../reference/metrics.md#tessera-enrichment-database-refreshes-total), with its result. A new copy writes a [`set_loaded`](../reference/logs.md#set-loaded) or [`database_loaded`](../reference/logs.md#database-loaded) event. A failure writes a [`set_load_failed`](../reference/logs.md#set-load-failed) or [`database_load_failed`](../reference/logs.md#database-load-failed) event once, not at every check: the next event comes with another version of the file, or another problem.

A file written in place can be read while it is half written. Renaming a complete file over the old one avoids it ([Update the file of a set](../guide/sets.md#update-the-file-of-a-set)).

## Staleness and availability

A check that fails keeps the copy in use, which then grows older. [`sets.<name>.max_staleness`](../reference/configuration.md#sets-name-max-staleness) bounds the age of the copy of a set read from a file: the time since its last successful check. A successful check finds the file unchanged, or replaces the copy.

```mermaid
stateDiagram-v2
  accTitle: Availability of a set read from a file
  accDescr: A set read from a file is available once tessera has loaded it at startup. A failed or rejected check keeps it available while its last successful check is recent. With max_staleness, the set becomes unavailable as soon as its last successful check is older than max_staleness, and contains then answers what on_unavailable says. The next successful check makes it available again.
  [*] --> Available: loaded at startup
  Available --> Available: check, successful or not
  Available --> Unavailable: last success older than max_staleness
  Unavailable --> Available: successful check
```

A timer of its own marks the set unavailable as soon as its age passes the limit, even while a check is in progress. A check stuck on a slow volume cannot keep a stale set available. Before the first check, the age counts from when the checks start, once tessera is ready, not from the read at startup.

`contains` on an unavailable set answers what [`sets.<name>.on_unavailable`](../reference/configuration.md#sets-name-on-unavailable) says. With `fail`, the default, the condition is indeterminate and counts against allowing ([Fail closed](./rule-evaluation.md#fail-closed)). `match` and `no_match` give a definite answer instead. You declare the answer on the set, once, for every rule that reads it.

An unavailable set does not change readiness ([Readiness](./lifecycle.md#readiness)). A set of `values` never changes, and is always available.

## Databases

The databases of `geo` and `asn` follow the same checks, and the same rule of all or nothing.

A database has no `max_staleness`: it is always available. A file that tessera cannot read keeps the copy in use, however old it gets. [`tessera_enrichment_database_build_timestamp_seconds`](../reference/metrics.md#tessera-enrichment-database-build-timestamp-seconds) tells its age.

tessera reads a database whole into memory, from the content that it read, and never maps the file. A lookup reads memory only. A mapped file could make a decision wait for the disk, and a file truncated in place could stop the process.

Reading a database checks its metadata and decodes its first records, not every record ([Database files](../reference/configuration.md#database-files)). A decision decodes the record of its client address at the first read of `geo` or `asn`. A record that tessera cannot decode makes the condition indeterminate, with the cause `database_error`.

## Memory during a refresh

A new copy is built beside the copy in use, and both are in memory until the swap. The old copy is freed once no decision holds it. Plan memory for a second copy of every set file and every database: [Size the memory](../guide/kubernetes.md#size-the-memory) shows how.

## The user-agent cache

The analysis of the `user-agent` header gives the record that `ua` reads. tessera keeps the records of recent headers in a cache that every decision shares, so that a header seen again is not analyzed again.

A client chooses its `user-agent` header, so the cache is bounded in two ways:

- **The key.** tessera analyzes the first 512 bytes of the header only, and they are the key of the cache. A long header cannot make a large key.
- **The entries.** The cache holds at most [`enrichment.user_agent.cache_entries`](../reference/configuration.md#enrichment-user-agent-cache-entries) entries, however many different headers clients send. `0` disables the cache.

The cache is split into up to 16 shards, each with its own lock and its own share of the entries. The shares add up to the configured number, so the entries never exceed it. A hash of the key, with a seed that the process chooses when it starts, picks the shard. A client cannot predict which shard a header lands in.

Each shard evicts with SIEVE. A lookup that finds an entry marks it as visited. To make room, a hand moves from the oldest entry towards the newest, clears the marks it passes, and evicts the first entry without one. It passes a bounded number of entries per insertion: when it reaches the bound, it evicts the entry where it stops. The entries that decisions keep finding stay, and the others make room.

A decision never waits to store its record. It stores the record only when the lock of its shard is free at once. Otherwise the record is not kept, and a later decision analyzes the header again. The analysis reads memory only and never fails.

## Related pages

- [Use sets](../guide/sets.md): declare sets and update their files.
- [Enrich requests](../guide/enrichments.md): get the databases and keep them up to date.
- [Configuration reference](../reference/configuration.md#sets): every key of `sets` and `enrichment`, with its default.
