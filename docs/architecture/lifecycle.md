---
description: "How tessera checks everything before it opens a socket, when it reports ready, how it drains on a signal, and how it reloads its certificate."
---

# Startup, readiness and shutdown

This page explains the life of a **tessera** process, from the first check of its configuration to the last event of its shutdown. With it, you can tell what an instance does at each moment, and why.

## Startup

The startup runs in a fixed order, and a failure ends it before the next step. The [CLI reference](../reference/cli.md#startup) lists the events that each step logs.

```mermaid
flowchart TD
  accTitle: The startup of tessera serve
  accDescr: tessera reads the configuration file and checks every key and every expression. It then loads every set, every database and the certificate of server.tls. An error in either step prints the problem and exits with status 2, before anything opens. tessera then builds its components and logs the loads, opens the gRPC listener, then the admin listener. When one cannot open, tessera closes any listener that it opened, logs startup_failed and exits with status 1. Once both are open, tessera reports ready, starts the checks of the set and database files, and answers.
  config[Read and check the configuration] -->|error| exit2[Exit status 2, nothing opened]
  config --> load[Load the sets, the databases and the certificate]
  load -->|error| exit2
  load --> build[Build the components, log the loads]
  build --> grpc[Open the gRPC listener]
  grpc -->|fails| exit1[startup_failed, exit status 1]
  grpc --> admin[Open the admin listener]
  admin -->|fails| exit1
  admin --> ready[Report ready, start the checks]
  ready --> serve[Answer Envoy and the probes]
```

### Everything is checked before a socket opens

tessera reads its configuration file once. It checks every key and compiles every expression ([Compiled once](./rule-evaluation.md#compiled-once)). It then reads every set file, every database and the files of [`server.tls`](../reference/configuration.md#server-tls), with the same strict checks as a refresh ([All or nothing](./sets-and-refresh.md#all-or-nothing)). An error at this point stops tessera with exit status 2: no listener opens, and Envoy never reaches an instance that would fail its requests.

[`tessera config validate`](../reference/cli.md#tessera-config-validate) runs the same checks on the same files. Run it where tessera will run, and its result predicts this part of the startup.

The configuration never changes while tessera runs. A change to the file takes effect when tessera starts again. Only the data that the configuration points to changes without a restart: the sets, the databases and the certificate.

### The listeners open last

tessera builds every component before it opens a socket, from the engine to the queues and their workers. It then opens the gRPC listener, then the admin listener. When the admin listener cannot open, tessera closes the gRPC listener before it exits: a failed startup leaves no listener open.

Once both listeners are open, tessera reports ready, starts the [refreshers](./sets-and-refresh.md#checks) that check the set files and the database files, and starts answering. A signal received during the startup stops a listener that is still opening, or starts the shutdown once both are open ([Signals of `serve`](../reference/cli.md#signals-of-serve)).

## Readiness

tessera is ready once both listeners are open, and stops being ready when a shutdown starts. [`/readyz`](../reference/admin-endpoints.md#readyz) and the [gRPC health service](../reference/grpc-api.md#health-service) report the same state. There is no startup period: everything is loaded before the listeners open, so a probe never sees an instance that is open but not ready.

Readiness does not follow the data after the startup. A set that becomes unavailable, or a database file that cannot be read, leaves tessera ready. tessera goes on deciding as the configuration declares for that data, and the metrics show the failure. Taking every instance out of service would leave every decision to Envoy's `failure_mode_allow` instead ([Deny when tessera does not answer](../guide/connect-envoy.md#deny-when-tessera-does-not-answer)).

[`/livez`](../reference/admin-endpoints.md#livez) answers as long as the admin listener runs, during a shutdown too. It depends on nothing else.

## Shutdown

The first SIGTERM or SIGINT starts a graceful shutdown. Its order lets the calls in progress finish, and keeps the probes and the metrics answering until the end.

```mermaid
sequenceDiagram
  accTitle: A graceful shutdown
  accDescr: The orchestrator sends SIGTERM. tessera reports not ready, on /readyz and in the gRPC health service, and keeps answering for server.drain_delay, while Envoy and the orchestrator stop sending it requests. tessera then closes the gRPC listener and asks Envoy to close its connections. The calls in progress finish within server.shutdown_timeout. tessera stops the custom metric workers and the checks of the files, closes the admin listener, writes the queued decision events, logs shutdown_complete and exits with status 0.
  participant O as Orchestrator
  participant E as Envoy
  participant T as tessera
  O->>T: SIGTERM
  Note over T: Not ready
  Note over T: server.drain_delay,<br/>both listeners answer
  T->>E: Close the gRPC listener,<br/>ask to close the connections
  T-->>E: Answer the calls in progress
  Note over T: Stop the workers and the checks,<br/>close the admin listener,<br/>write the queued events
  T-->>O: Exit status 0
```

Each step has its reason:

1. **Not ready first.** `/readyz` answers 503 and the gRPC health service `NOT_SERVING`, while both listeners go on answering.
2. **Wait [`server.drain_delay`](../reference/configuration.md#server-drain-delay).** Envoy and the orchestrator need time to see the change and stop sending requests. Until they do, a request still gets a decision.
3. **Close the gRPC listener.** tessera asks every client to close its connection, and lets the calls in progress finish. A connection whose client has sent nothing is closed at once.
4. **Stop the background work.** The custom metric workers stop after the calls, since a call hands its decision to them. The decisions still in their queue are not counted. The refreshers stop: a check in progress is cut short, and changes nothing.
5. **Close the admin listener.** It closes this late so that the orchestrator and Prometheus can watch the shutdown until the calls and the checks have stopped.
6. **Write the queued decision events.** They come last, after every call that could add one. [`shutdown_complete`](../reference/logs.md#shutdown-complete) is then the last event.

Steps 3 to 6 share one deadline, [`server.shutdown_timeout`](../reference/configuration.md#server-shutdown-timeout). When it passes, or a second signal arrives, tessera closes every connection at once, cancels the calls in progress and drops the events still queued. `shutdown_complete` then reports `outcome=forced`, and the exit status is 1. A listener that fails while tessera runs starts the same shutdown, and the exit status is 1 too. [Signals of `serve`](../reference/cli.md#signals-of-serve) lists the events and the exit statuses, and [Shut down without cutting requests](../guide/deployment.md#shut-down-without-cutting-requests) the grace period to give your supervisor.

## Certificate reload

With [`server.tls`](../reference/configuration.md#server-tls), the certificate matters only when a connection starts. So tessera checks its files in the TLS handshake of each new connection, without a timer. A new valid certificate normally reaches the first connection that opens after the files change: the exceptions follow.

The check uses the file identity of the set files ([File identity](./sets-and-refresh.md#file-identity)):

- When no file has changed, the connection gets the certificate in use, and tessera reads nothing.
- When a file has changed, tessera reads the files again, and compares their content with the content in use before it parses them. Valid new content becomes the certificate in use, atomically, for this connection and the next.
- Invalid content, or a file that cannot be read, leaves the certificate in use. tessera does not read a rejected version again until a file changes.
- A file modified less than 2 seconds before tessera read it is read again at new connections ([The 2-second margin](./sets-and-refresh.md#the-2-second-margin)).

One connection at a time checks the files. The connections that arrive meanwhile wait for that check, for a bounded time, then use its result. A check that takes too long leaves the certificate in use, and the next connections get it without a check for a while: the volume is slow. [`server.tls`](../reference/configuration.md#server-tls) states the bounds.

tessera resumes no TLS session, so every new connection makes a full handshake, and so a check. A decision never reads the files: the handshake ends before the first call on the connection. A connection keeps the certificate of its handshake while it stays open. [`server.max_connection_age`](../reference/configuration.md#server-max-connection-age) makes Envoy open new connections, which get the new certificate ([Rotate the certificate](../guide/deployment.md#rotate-the-certificate)).

## Related pages

- [CLI reference](../reference/cli.md#tessera-serve): the startup, the signals and the exit statuses of `tessera serve`.
- [Admin endpoints](../reference/admin-endpoints.md): `/livez`, `/readyz` and the admin listener during a shutdown.
- [Deploy and shut down](../guide/deployment.md): probes, grace periods and configuration changes.
