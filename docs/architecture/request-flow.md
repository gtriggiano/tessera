---
description: "How tessera turns Envoy's check request into a decision and a response, and records the decision without making Envoy wait."
---

# Request flow

This page follows one check request through **tessera**: from Envoy's call, through the adapter and the engine, to the response. It then shows how tessera records the decision in its metrics and logs without making Envoy wait.

## One check request

Envoy's `ext_authz` filter calls tessera for each HTTP request, over gRPC. The diagram follows one call.

```mermaid
sequenceDiagram
  accTitle: One check request through tessera
  accDescr: Envoy calls Check. The adapter normalizes the request and reads its client address, then hands the request to the engine. The engine takes one snapshot of the sets and the databases, evaluates the rules in order, and computes the upstream headers when Envoy sends the request on. tessera counts the decision in the built-in metrics, and hands its decision event and its custom metrics to queues without waiting. Then the adapter answers Envoy. In the background, a writer sends the queued events to standard output, and workers count the decision in the custom metrics.
  participant E as Envoy
  participant A as Adapter
  participant D as Engine
  participant B as Background
  E->>A: Check
  Note over A: Normalize the request,<br/>read the client address
  A->>D: Request
  Note over D: Snapshot, rules,<br/>upstream headers
  D-->>A: Decision
  Note over A: Count the built-in metrics
  A-)B: Queue the event and the custom metrics
  A-->>E: CheckResponse
  Note over B: Write the events,<br/>count the custom metrics
```

Every step before the response reads memory only. A slow disk or a slow standard output cannot delay a decision.

## The adapter

The adapter is the only part of tessera that knows Envoy's protocol, the external authorization service of Envoy's API version 3. It turns the check request into a request of tessera's own, and the decision into a check response. The engine knows nothing of Envoy: it decides a normalized request and returns a decision. [`tessera eval`](../reference/cli.md#tessera-eval) builds the same normalized request from its flags, and decides it with the same engine.

The gRPC listener bounds the work it accepts before a call reaches the engine. It closes a connection beyond [`server.max_connections`](../reference/configuration.md#server-max-connections) as soon as it accepts it. It refuses a call beyond [`server.max_concurrent_streams`](../reference/configuration.md#server-max-concurrent-streams) on a connection, and a message larger than its fixed limit. tessera refuses this excess work instead of queueing it: Envoy sees the refusal at once, and applies its own handling of a failed call. The [gRPC API reference](../reference/grpc-api.md#limits) lists the limits.

## Request normalization

Envoy describes the request, with its headers, and the address of the connection that it came on. The adapter normalizes this description once, so that every expression compares one spelling of each value:

- The host is in lowercase, without its port, and the method in uppercase.
- The header names are in lowercase. Envoy joins the values of a repeated header with a comma, and tessera does the same with the headers that Envoy sends in its other form.
- The path stops at the first `?`, and the query follows it.
- A byte that is not valid UTF-8 becomes `!`, as Envoy does in the headers that it sends. Every attribute is then valid text for the expressions.

Only the ASCII letters change case. A character such as the Kelvin sign must not become a `k` that Envoy never saw, and that a rule on the host would then match.

tessera does not decode or normalize the path. It decides on the path as Envoy forwards it to the upstream. When Envoy normalizes the path first, the rules and the upstream see the same path ([Normalize the path](../guide/connect-envoy.md#normalize-the-path)). The [attributes](../reference/expressions.md#attributes) of the expression language state each rule of the normalization.

## The client address

The client address is the address that tessera attributes the request to: `client.ip` in expressions, and the address that `geo` and `asn` look up. The adapter reads it from the one source that [`client_ip.from`](../reference/configuration.md#client-ip-from) declares: the connection to Envoy, a header that a proxy sets, or `X-Forwarded-For`.

tessera never falls back on another source. A fallback would let a request without the declared value choose another source, and give the rules the address of a proxy, or one that the client wrote. When the source gives no address, the request has none. Every condition whose result depends on it then counts against allowing ([Fail closed](./rule-evaluation.md#fail-closed)).

`X-Forwarded-For` is read from its right end. Each proxy appends the address it received the request from, so the entries on the right are those that your proxies wrote. tessera skips the [`client_ip.trusted_hops`](../reference/configuration.md#client-ip-trusted-hops) entries that your proxies appended after the client address, and reads the next one. It never reads the entries further left, which the client can write. [Set the client address](../guide/client-address.md) shows how to choose the source and the number of hops, and the [Security model](./security.md) what tessera trusts in each source.

## The engine

The engine decides the request with the rules of the policy:

1. It takes one snapshot of the sets and one of the databases. Every expression of the decision reads them, even when a file changes meanwhile ([Copies in use and snapshots](./sets-and-refresh.md#copies-in-use-and-snapshots)).
2. It evaluates the rules in order, and the first whose condition is true decides. A request that no rule decides gets the default action ([Rule evaluation](./rule-evaluation.md)).
3. When Envoy sends the request on, it computes the upstream headers, after the rules.

An enrichment is computed at its first read in a decision, and only then ([When tessera computes an enrichment](../reference/expressions.md#when-tessera-computes-an-enrichment)).

The upstream headers read the same request, the same snapshot and the same enrichments as the rules. A header whose expression fails, or whose value cannot be sent, is removed rather than set. The value that the client sent for it cannot then reach the upstream, and the decision does not change ([`upstream.headers`](../reference/configuration.md#upstream-headers)).

## The response

The adapter translates the decision into Envoy's check response:

- An allowed request gets an OK response with the upstream headers. Each header replaces the client's header of the same name, and a header without a value is removed.
- A denied request gets the status, body and headers of the response of the rule that denied it, or of [`policy.deny_response`](../reference/configuration.md#policy-deny-response).
- With [`policy.mode: audit`](../reference/configuration.md#policy-mode), a denial is not enforced. Envoy gets an OK response with the upstream headers, as for an allowed request.

A failure inside tessera while it handles a call, outside the evaluation of an expression, ends the call with the gRPC status `INTERNAL` and no decision. tessera never allows a request without a decision: Envoy then decides as its `failure_mode_allow` says ([Deny when tessera does not answer](../guide/connect-envoy.md#deny-when-tessera-does-not-answer)). The [gRPC API reference](../reference/grpc-api.md#authorization-service) describes each response.

## Off the path of a decision

tessera records each decision after it is made, and the recording cannot change it. Before it answers Envoy, tessera does this work, which never waits for a file or for standard output:

1. It counts the decision in the [built-in metrics](../reference/metrics.md#decisions).
2. When [`log.decisions`](../reference/configuration.md#log-decisions) and [`log.level`](../reference/configuration.md#log-level) select the decision, it computes the decision fields, and puts the [`decision`](../reference/logs.md#decision) event in a bounded queue.
3. With [`metrics.custom`](../reference/configuration.md#metrics-custom), it puts the decision in the bounded queue of the custom metrics.

The rest runs in the background:

| On the path of a decision | In the background |
| --- | --- |
| Read the request and its client address, then evaluate the rules with the enrichments and the sets that they read. | A writer sends the queued `decision` events to standard output, and the reports of the conditions that could not be evaluated. |
| Compute the upstream headers of a request that Envoy sends on. | Workers evaluate the `when` and the labels of each custom metric for each queued decision, and count it. |
| Count the decision in the built-in metrics, queue its `decision` event and its custom metrics, and answer Envoy. | Refreshers check the set files and the database files, and replace a copy in use when its file has new valid content ([Checks](./sets-and-refresh.md#checks)). |

The workers of the custom metrics read what the decision read: the same request, the same snapshot of the sets and the databases, and the same enrichment records. They also compute an enrichment that the rules did not read, off the path of the decision ([When tessera counts](../reference/metrics.md#when-tessera-counts)).

A full queue never slows a decision. A `decision` event that does not fit its queue is dropped and counted ([The queue of decision events](../reference/logs.md#the-queue-of-decision-events)). So is a decision that does not fit the queue of the custom metrics. When a queue is full, tessera loses a log event or a custom metric count, never a decision.

The admin listener runs apart from the gRPC listener, with its own fixed limits. Its probes read memory only, and nothing that it does is on the path of a decision ([Admin endpoints](../reference/admin-endpoints.md#fixed-limits)).

## Related pages

- [Rule evaluation](./rule-evaluation.md): how the engine evaluates the rules.
- [gRPC API reference](../reference/grpc-api.md): the services, the responses and the limits of the gRPC listener.
- [Connect Envoy](../guide/connect-envoy.md): the Envoy settings that this flow expects.
