---
description: "How tessera is built: its components, the principles behind them, and the pages that explain each mechanism."
---

# Architecture overview

These pages explain how **tessera** works inside, and why, so that you can predict what it does where the guides do not show it. Start from [How tessera works](../guide/how-tessera-works.md), the overview of a decision.

## Components

tessera is one process. The diagram shows the components that a check request meets, and those that run beside it in the background.

```mermaid
---
config:
  layout: grid
  grid:
    placements:
      envoy: { row: 1, column: 1 }
      adapter: { row: 2, column: 1 }
      engine: { row: 3, column: 1 }
      decision: { row: 4, column: 1 }
      admin: { row: 5, column: 1 }
      files: { row: 1, column: 2 }
      refreshers: { row: 2, column: 2 }
      memory: { row: 3, column: 2 }
      record: { row: 4, column: 2 }
      workers: { row: 5, column: 2 }
---
flowchart TD
  accTitle: The components of tessera
  accDescr: Envoy sends a check request to the gRPC listener, where the adapter turns it into a normalized request with its client address. The engine evaluates the rules in order to make a decision. It reads one snapshot of the sets and databases, and the user-agent cache, all in memory. The decision determines the response to Envoy. Before sending the response, tessera counts the decision in the built-in metrics and queues its decision event and custom metrics. In the background, a writer sends the queued events to standard output, and workers count the custom metrics. Refreshers check the set files and the database files, and swap a new copy in atomically. The admin listener serves the probes and the metrics.
  envoy([Envoy]) -->|check request| adapter[gRPC listener and adapter]
  adapter --> engine[Engine: rules in order]
  memory[(Memory: sets, databases, user-agent cache)] -->|one snapshot| engine
  engine --> decision[Decision]
  decision -->|response| envoy
  decision --> record[Built-in metrics and queues]
  record -.-> workers[Background: event writer, custom metric workers]
  files[/Set files and database files/] -.-> refreshers[Background: refreshers]
  refreshers -.->|atomic swap| memory
  record -.-> admin[Admin listener: /livez, /readyz, /metrics]
```

The solid arrows show the request and response path, which reads memory only. tessera records the decision before it answers Envoy. The dotted arrows show background work and the metrics exposed by the admin listener.

## The pages

| Page | What it explains |
| --- | --- |
| [Request flow](./request-flow.md) | How a check request becomes a decision and a response, and how tessera records the decision without making Envoy wait. |
| [Rule evaluation](./rule-evaluation.md) | How tessera compiles the conditions once, evaluates the rules in order within a cost limit, and counts a condition that it cannot evaluate against allowing. |
| [Sets, databases and refresh](./sets-and-refresh.md) | How tessera keeps its data in memory, replaces it atomically when a file changes, and gives each decision one consistent view of it. |
| [Failure behavior](./failure-behavior.md) | What tessera does when data is missing, an expression fails, it is overloaded or it fails inside, and why. |
| [Startup, readiness and shutdown](./lifecycle.md) | What tessera checks before it opens a socket, when it reports ready, how it drains on a signal, and how it reloads its certificate. |
| [Security model](./security.md) | What tessera trusts and what it does not, what Envoy must do, and how to verify a release. |

## Design principles

These principles hold across tessera. Each links to the page that shows how the code keeps it.

- **A decision reads memory only.** The rules, the sets, the databases and the user-agent cache are in memory. Files and standard output are touched in the background ([Request flow](./request-flow.md#off-the-path-of-a-decision)).
- **Failures close.** A condition that tessera cannot evaluate counts against allowing. Missing data never turns a denial into an allow, unless the configuration declares otherwise for that data ([Rule evaluation](./rule-evaluation.md#fail-closed)).
- **The configuration is immutable; the data refreshes.** tessera checks the whole configuration before it opens a socket, and never reads it again. Sets, databases and the certificate change without a restart, by atomic replacement ([Startup](./lifecycle.md#startup), [Checks](./sets-and-refresh.md#checks)).
- **Every resource has a ceiling.** Everything that a client can make tessera hold or compute is bounded: the connections, the queues and the cost of an evaluation among them. tessera refuses excess work instead of queueing it ([The adapter](./request-flow.md#the-adapter), [The cost limit](./rule-evaluation.md#the-cost-limit)).
- **Nothing a client writes becomes a label of a built-in metric, or an unbounded cache key.** The user-agent cache is keyed by a bounded prefix of the header, and has a fixed number of entries ([The user-agent cache](./sets-and-refresh.md#the-user-agent-cache)).
- **No secrets or request data in errors.** A configuration error names a key and its position, never a configured value or the path of a data file ([Error messages](../reference/configuration.md#error-messages)). A secret header never reaches a log event ([What is never logged](../reference/logs.md#what-is-never-logged)).
- **The engine does not know Envoy.** One adapter translates Envoy's check request and the response. The engine decides a normalized request, which [`tessera eval`](../reference/cli.md#tessera-eval) builds from its flags, without Envoy ([The adapter](./request-flow.md#the-adapter)).
