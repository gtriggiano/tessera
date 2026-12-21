---
description: "How tessera fails closed: indeterminate conditions, data that fails a check, overload and bounded queues, its own failures, and Envoy without an answer."
---

# Failure behavior

**tessera** fails closed: what it cannot know counts against allowing. This page explains how each part of tessera keeps that promise, from one condition to a call that Envoy cannot complete. [Failure modes](../reference/failure-modes.md) lists every situation, with the key that changes it.

## The promise

A missing datum, an expression that fails or a failure inside tessera can make tessera deny a request that it would have allowed. None of them makes tessera allow a request that it would have denied. The configuration changes this only for the data that it names, as [`sets.<name>.on_unavailable`](../reference/configuration.md#sets-name-on-unavailable) does for a set.

The diagram shows where each kind of failure stops.

```mermaid
flowchart TD
  accTitle: Where tessera stops a failure
  accDescr: Envoy calls tessera. When the call fails, because tessera is unreachable, too slow or ends the call with an error, Envoy decides as its failure_mode_allow says. Otherwise the rules read the copies in use of the sets and the databases, which a failed check of a file leaves in place. A condition that fails is indeterminate, and counts against allowing. After the decision, an upstream header, a decision field or a custom metric whose expression fails is removed, empty or not counted, and the decision stays as it is.
  envoy([Envoy calls tessera]) --> answered{Does the call succeed?}
  answered -->|no| fma[Envoy applies failure_mode_allow]
  answered -->|yes| data[The rules read the copies in use]
  data --> cond{Does a condition fail?}
  cond -->|yes| ind[Indeterminate: counts against allowing]
  cond -->|no| decision[Decision]
  ind --> decision
  decision --> after[Upstream headers, decision fields, custom metrics]
  after -->|an expression fails| kept[Removed, empty or not counted: the decision stays]
```

## Conditions

A condition is indeterminate when its evaluation fails, and its result depends on the failure. [Fail closed](./rule-evaluation.md#fail-closed) explains why a `deny` rule then denies, and an `allow` rule does not match. Each cause of [`tessera_rule_evaluation_errors_total`](../reference/metrics.md#tessera-rule-evaluation-errors-total) has its source:

- `client_ip_missing`: the source that [`client_ip`](../reference/configuration.md#client-ip) declares gives no address, and the condition reads `client.ip`, `geo` or `asn`.
- `set_unavailable`: a set read from a file is stale, and its `on_unavailable` is `fail`.
- `database_error`: tessera cannot decode the database record of the client address.
- `expression`: the condition reads a missing key, fails a conversion, overflows, divides by zero, or exceeds the cost limit.
- `panic`: tessera failed inside the evaluation, and recovered.

`&&` and `||` absorb a failure when their other operand decides, except the cost limit ([Indeterminate conditions](../reference/expressions.md#indeterminate-conditions)). A rule that tests its data first, such as `has(client.ip) && …`, decides even without the data.

### Absent is not failed

Some data is absent without a failure, and a condition on it has a value:

- A client address that a database does not have gives `geo.found` and `asn.found` as `false`, and empty values. A rule that denies a country does not deny such an address.
- A record without a location is in no area: `contains` on an area set answers `false`.
- A request without a `user-agent` header gives empty `ua` names, and `ua.is_bot` is `false`.

The database answered, or the header is absent: tessera reads no failure there. To decide on such requests, write a rule on `!geo.found` or on the header itself ([`geo`](../reference/expressions.md#geo), [`ua`](../reference/expressions.md#ua)).

## After the decision

The upstream headers, the decision fields and the custom metrics read what the decision read, after it. A failure there never changes the decision ([Expression language reference](../reference/expressions.md)).

- An upstream header that fails is removed. Envoy removes the header that the client sent under that name too, so the upstream never takes the client's value for tessera's.
- A decision field that fails is empty.
- A custom metric whose `when` fails does not count the decision. A label that fails has the value `-`.

## Data that fails a check

At startup, tessera stops with exit status 2 when it cannot use a set file, a database or its certificate. It stops before any socket opens, and never serves without data that its configuration names ([Startup](./lifecycle.md#startup)).

After the startup, a file that fails a check changes nothing: tessera keeps the copy in use ([All or nothing](./sets-and-refresh.md#all-or-nothing)). The copy then grows older:

- **A set read from a file** becomes unavailable once its last successful check is older than [`sets.<name>.max_staleness`](../reference/configuration.md#sets-name-max-staleness). An old copy can miss addresses that the new file would block. With `on_unavailable: fail`, the default, its conditions then count against allowing ([Staleness and availability](./sets-and-refresh.md#staleness-and-availability)).
- **A database** never becomes unavailable. tessera keeps the copy in use whatever its age, which [`tessera_enrichment_database_build_timestamp_seconds`](../reference/metrics.md#tessera-enrichment-database-build-timestamp-seconds) shows ([Databases](./sets-and-refresh.md#databases)).
- **The certificate** of the gRPC listener stays in use when its new files are invalid ([Certificate reload](./lifecycle.md#certificate-reload)). tessera serves it even once it has expired: Envoy then refuses it, and its calls fail.

None of these makes tessera not ready ([Readiness](./lifecycle.md#readiness)). tessera goes on deciding as the configuration declares, and the metrics show the failure.

## Overload

tessera refuses work beyond its ceilings instead of queueing it. A queue without a bound would make every decision wait, and grow until memory runs out.

- **Calls from Envoy.** A connection beyond [`server.max_connections`](../reference/configuration.md#server-max-connections) is closed at once. A call beyond [`server.max_concurrent_streams`](../reference/configuration.md#server-max-concurrent-streams) is refused, and so is a message over the size limit. Envoy gets no decision for them ([Limits](../reference/grpc-api.md#limits)).
- **The work of a decision.** The [cost limit](../reference/expressions.md#limits) stops an evaluation that reads too much. The condition is indeterminate.
- **The records of a decision.** The `decision` events and the custom metrics wait in bounded queues. When a queue is full, tessera drops the record and counts it. The decision never waits ([Off the path of a decision](./request-flow.md#off-the-path-of-a-decision)).

Overload costs records, or calls that end without a decision. It never changes a decision that tessera returns.

## Failures inside tessera

tessera recovers from a failure of its own code at the edge of each unit of work. The units are one evaluation, one call, one count in the custom metrics and the parse of one file. That unit fails, and tessera goes on serving. [`panic_recovered`](../reference/logs.md#panic-recovered) reports it with its stack. [Failures inside tessera](../reference/failure-modes.md#failures-inside-tessera) gives the outcome of each unit.

A failure in an evaluation is the narrowest: the condition is indeterminate, with the cause `panic`, and the other rules decide. A failure elsewhere in a call ends the call with the gRPC status `INTERNAL`, without a decision, so Envoy handles it as a failed call.

A fatal error of the Go runtime, such as running out of memory, ends the process. Its report goes to standard error ([Format](../reference/logs.md#format)). Envoy gets no answer until the process runs again.

## When Envoy gets no decision

Envoy gets no decision when tessera is unreachable, too slow, or ends the call with an error. A refused connection or call and a failed TLS handshake end it the same way. tessera has no say then: Envoy's `failure_mode_allow` decides.

- With `false`, Envoy denies the request, with the status of `status_on_error`.
- With `true`, Envoy allows the request. Every failure on this page that ends a call then becomes an allow.

Envoy's `shadow_mode` comes first: with `shadow_mode: true`, Envoy allows such a request whatever `failure_mode_allow` says. It also allows the requests that tessera denies ([Keep shadow mode off](../guide/connect-envoy.md#keep-shadow-mode-off)).

Set it to `false`, as [Deny when tessera does not answer](../guide/connect-envoy.md#deny-when-tessera-does-not-answer) shows. A shutdown reports not ready before it closes the gRPC listener, so that Envoy stops sending calls first ([Shutdown](./lifecycle.md#shutdown)). With several instances, Envoy's active health checks send the calls to those that are ready ([Run several instances](../guide/deployment.md#run-several-instances), [Health service](../reference/grpc-api.md#health-service)).

## Related pages

- [Failure modes](../reference/failure-modes.md): every situation, what tessera does, and how to change it.
- [Troubleshooting](../guide/troubleshooting.md): from a symptom, such as every request denied, to its cause.
- [Security model](./security.md): what tessera trusts, and what Envoy must do.
