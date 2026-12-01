---
description: "How tessera decides a request, step by step, and how it is built so that a decision reads memory only."
---

# How tessera works

This page follows a request through **tessera**, from Envoy's check to the response and the log event. It then explains how tessera is built so that a decision reads memory only.

## The path of a request

Envoy asks tessera about each HTTP request, and tessera answers with a decision: allow or deny. The diagram follows a request through the steps of tessera, each with a guide of its own.

```mermaid
flowchart TD
    accTitle: The path of a request through tessera
    accDescr: Envoy sends tessera a check request. tessera reads the client address from it. The enrichments describe the client address and the client software, and the sets hold the lists that the rules look values up in. The policy rules read the request, the client address, the enrichments and the sets, and decide. A denial gives Envoy the response for the client; an allowed request goes on to the upstream with the upstream headers. tessera then counts the decision in its metrics and writes a decision event for it when the configuration selects it.
    envoy([Envoy: check request]) --> address[Client address]
    address --> enrichments[Enrichments: geo, asn, ua]
    enrichments --> sets[Sets]
    sets --> rules{Policy rules}
    rules -- deny --> denial[Denial: status, body, headers]
    rules -- allow --> allowed[Allow, with upstream headers]
    denial --> record[Decision event and metrics]
    allowed --> record
```

Each step can use what the steps above it give:

- an enrichment describes the client address or the client software;
- a set can be looked up with the client address or with an enrichment, as in `sets.hosting.contains(asn.number)`;
- a rule reads all of them.

tessera does not run the steps one after the other, though. It reads the client address with the request, and an enrichment or a set only when an expression reads it ([What a decision reads](#what-a-decision-reads)).

### Envoy asks

Envoy's `ext_authz` filter calls tessera for each HTTP request, before Envoy sends it on. The call carries the host, method, path, scheme and headers of the request, and the address of the connection that Envoy received it on. Expressions read the request as the attributes `request.*` ([Attributes](../reference/expressions.md#attributes)). The [gRPC API reference](../reference/grpc-api.md#authorization-service) describes the call, and [Connect Envoy](./connect-envoy.md) the filter settings.

### Client address

The client address is the address that tessera attributes the request to. tessera reads it from the one source that [`client_ip`](../reference/configuration.md#client-ip) declares: the connection, the `X-Forwarded-For` header, or a header that a proxy sets. Expressions read it as `client.ip`.

When the source gives no address, the request has no client address. Every condition whose result depends on it then counts against allowing ([Failures close](#failures-close)). [Set the client address](./client-address.md) helps you choose the source.

### Enrichments

An enrichment is a group of attributes that tessera derives from the request, and that every expression can read. [`enrichment`](../reference/configuration.md#enrichment) configures three:

- [`geo`](../reference/expressions.md#geo) says where the client address is, from its country to its coordinates, read from a database in the MaxMind DB format.
- [`asn`](../reference/expressions.md#asn) gives the autonomous system of the client address, read from a database in the same format.
- [`ua`](../reference/expressions.md#ua) describes the client software from the `user-agent` header, without a file: its browser, its operating system, the kind of device, and whether it is a bot.

[Enrich requests](./enrichments.md) shows how to get the databases, keep them up to date, and use the three enrichments.

### Sets

A set is a named list of networks, autonomous system numbers, strings or geographic areas, declared in [`sets`](../reference/configuration.md#sets) with its values or a file. A condition looks a value up in it with `sets.<name>.contains(value)`. Sets keep the lists that change on their own, such as a block list, apart from the rules.

[Use sets](./sets.md) shows how to declare and update them, and [Sets](../reference/expressions.md#sets) in the expression language reference how `contains` reads them.

### Policy rules

The rules of [`policy`](../reference/configuration.md#policy) decide. tessera evaluates them in order, and the first whose condition is true decides with its action, `allow` or `deny`. A request that no rule decides gets the default action.

A condition is an expression of the [expression language](../reference/expressions.md) on the request, the client address, the enrichments and the sets. [Write policy rules](./policy-rules.md) shows how to order the rules, handle missing data, and try the rules before you enforce them.

### Response

For a denial, tessera gives Envoy the status, body and headers that the client gets.

For an allowed request, tessera gives Envoy the upstream headers: the headers that [`upstream.headers`](../reference/configuration.md#upstream-headers) declares, which Envoy sets on the request that it sends on. They replace or remove the headers of the same names that the client sent.

With [`policy.mode: audit`](../reference/configuration.md#policy-mode), tessera reports a denial without enforcing it, and Envoy sends the request on, with the upstream headers. [Shape responses and logs](./responses-and-logs.md) shows how to choose the response and the upstream headers, and the [gRPC API reference](../reference/grpc-api.md#authorization-service) describes what tessera sends.

### Decision event and metrics

Every decision counts in the [decision metrics](../reference/metrics.md#decisions), which the admin listener serves at `/metrics`. [Monitor with Prometheus](./monitoring.md) shows how to scrape them and what to alert on.

The decisions that [`log.decisions`](../reference/configuration.md#log-decisions) selects also write a [`decision`](../reference/logs.md#decision) event. Decision fields, declared in [`log.decision_fields`](../reference/configuration.md#log-decision-fields), add fields of your own to the event. [Log the decisions](./responses-and-logs.md#log-the-decisions) shows how to choose both.

With [`metrics.custom`](../reference/configuration.md#metrics-custom), tessera also counts each decision in custom metrics. Their labels take the values that your expressions compute, such as the host or the country. [Count decisions with custom metrics](./custom-metrics.md) shows how.

## How tessera is built

### One process, two listeners

[`tessera serve`](../reference/cli.md#tessera-serve) is one process with two listeners:

- The gRPC listener, at [`server.listen`](../reference/configuration.md#server-listen), answers Envoy's checks and the gRPC health checks ([gRPC API reference](../reference/grpc-api.md)).
- The admin listener, at [`admin.listen`](../reference/configuration.md#admin-listen), serves `/livez`, `/readyz` and `/metrics` ([Admin endpoints](../reference/admin-endpoints.md)).

Neither listener has authentication by default. Let only Envoy reach the gRPC listener, and only your probes and Prometheus reach the admin listener. With [`server.tls`](../reference/configuration.md#server-tls), the gRPC listener speaks TLS, and can require a client certificate from an authority that you choose ([Encrypt the connection with TLS](./connect-envoy.md#encrypt-the-connection-with-tls)).

### A decision reads memory only

tessera loads the sets and the enrichment databases into memory before it opens its listeners ([Startup](../reference/cli.md#startup)). From then on, a decision reads only what tessera holds in memory. It touches no disk and no network, and never waits for standard output. With [`server.tls`](../reference/configuration.md#server-tls), the TLS handshake of a new connection checks the certificate files, before any decision on that connection.

The work that needs files or standard output runs in the background. So does the counting of the custom metrics, so that the response does not wait for it:

| On the request path, for each decision | In the background |
| --- | --- |
| Read the request and its client address, then evaluate the rules in order, with the enrichments and the sets that they read. | Check each set file and each database file every `refresh`, and replace the copy in use when the file has new valid content. |
| Compute the upstream headers of a request that Envoy sends on. | Make a set read from a file unavailable once its copy is older than its [`max_staleness`](../reference/configuration.md#sets-name-max-staleness), and available again at its next successful check. |
| Count the decision in the built-in metrics, queue its `decision` event with its decision fields when tessera writes one, queue the decision for the custom metrics when the configuration has some, and answer Envoy. | Write the queued `decision` events to standard output, and the reports of the conditions that could not be evaluated. Evaluate the custom metrics of each queued decision, and count it in them. |

A full queue never slows a decision:

- a `decision` event that does not fit its queue is dropped and counted ([The queue of decision events](../reference/logs.md#the-queue-of-decision-events));
- a decision that does not fit the queue of the custom metrics is dropped from them and counted ([When tessera counts](../reference/metrics.md#when-tessera-counts)).

The probes of the admin listener read memory only, and nothing that the admin listener does is on the path of a decision ([Fixed limits](../reference/admin-endpoints.md#fixed-limits)).

### The configuration is read once, the data updates

tessera reads its configuration file once, when it starts. It checks all of it before it opens a socket: every key, every expression, every set and every database. An error stops it with exit status 2 before it serves anything ([Startup](../reference/cli.md#startup)). The configuration does not change while tessera runs: a change to the file takes effect when tessera starts again.

The data that the configuration points to changes without a restart. tessera checks each set file every [`sets.<name>.refresh`](../reference/configuration.md#sets-name-refresh), and each database file every [`enrichment.geo.refresh`](../reference/configuration.md#enrichment-geo-refresh) or [`enrichment.asn.refresh`](../reference/configuration.md#enrichment-asn-refresh). At each check:

- A file with new valid content replaces the copy in use, atomically.
- A file that is missing or invalid changes nothing: tessera keeps the copy in use.
- A set read from a file becomes unavailable only once its copy is older than its `max_staleness`. A database never does.

The [failure modes](../reference/failure-modes.md) list what happens in each case. The set and enrichment metrics count every check, and their log events report each new copy and each failure.

### What a decision reads

Each decision reads one consistent state. Every expression of a decision reads the same request and the same copies of the sets and the databases: those in use when the decision started. That holds for a condition, an upstream header, a decision field and a custom metric alike. A copy replaced meanwhile serves the next decisions ([Sets](../reference/expressions.md#sets) in the expression language reference).

tessera computes an enrichment only when an expression reads it, at the first read in a decision. Every later read in the same decision reuses the result:

- for `geo` and `asn`, tessera looks the client address up in the database;
- for `ua`, tessera analyzes the `user-agent` header.

A request that a rule decides before any expression reads an enrichment computes none ([When tessera computes an enrichment](../reference/expressions.md#when-tessera-computes-an-enrichment)). The records of recent `user-agent` headers stay in a cache of limited size that every decision shares, and a header found there is not analyzed again ([`enrichment.user_agent.cache_entries`](../reference/configuration.md#enrichment-user-agent-cache-entries)).

### Failures close

A condition is indeterminate when tessera cannot evaluate it: the client address is missing, a header is absent, a set is unavailable, or a record cannot be read. An indeterminate condition counts against allowing:

- a `deny` rule denies;
- an `allow` rule does not match, and tessera evaluates the next rule.

Missing data can make tessera deny a request that it would have allowed with the data. It never makes tessera allow a request that it would have denied, unless the configuration says otherwise for that data, as [`sets.<name>.on_unavailable`](../reference/configuration.md#sets-name-on-unavailable) does for a set.

[Conditions that cannot be evaluated](./policy-rules.md#conditions-that-cannot-be-evaluated) shows how to write rules with this in mind, and the [failure modes](../reference/failure-modes.md) list every case.

When Envoy gets no decision, because tessera is unreachable, too slow or fails the call, Envoy decides as its `failure_mode_allow` says. Set it to `false`, as [Deny when tessera does not answer](./connect-envoy.md#deny-when-tessera-does-not-answer) shows.

### See what tessera decides

- [`tessera eval`](../reference/cli.md#tessera-eval) shows how the policy decides a request that you describe, without Envoy: the attributes that the rules read, the outcome of each rule, the decision and the upstream headers.
- [`tessera config validate`](../reference/cli.md#tessera-config-validate) checks a configuration, its sets and its databases, without starting anything.
- While tessera runs, the [`decision`](../reference/logs.md#decision) events and the [metrics](../reference/metrics.md) record what it decides. The [log events](../reference/logs.md#events) and the metrics of the sets and the enrichments record the checks of their files. [Monitor with Prometheus](./monitoring.md) puts the metrics to use.

## Terms

The guides use these words with one meaning each:

- **Decision**: the outcome for one request, allow or deny. A denial is a decision to deny.
- **Rule**: an item of [`policy.rules`](../reference/configuration.md#policy-rules), with an action, `allow` or `deny`, and a condition.
- **Condition**: the `when` of a rule, an expression whose result is a bool.
- **Expression**: a CEL string of the [expression language](../reference/expressions.md) in the configuration, such as a condition, an upstream header, a decision field, or a label or `when` of a custom metric.
- **Default action**: the action of [`policy.default_action`](../reference/configuration.md#policy-default-action), for a request that no rule decides.
- **Client address**: the address that tessera attributes a request to, `client.ip` in expressions ([Client address](#client-address)).
- **Enrichment**: a group of attributes that tessera derives from a request, such as `geo`, `asn` or `ua` ([Enrichments](#enrichments)).
- **Database**: a MaxMind DB file that `geo` or `asn` reads.
- **Set**: a named list of networks, AS numbers, strings or geographic areas ([Sets](#sets)). An **area set** is a set of type `area`. A **set file** is the file of [`sets.<name>.file`](../reference/configuration.md#sets-name-file).
- **Copy in use**: the content of a set or a database that decisions read, in memory.
- **Check**: tessera looks at a set file or a database file again, every `refresh`, and replaces the copy in use when the file has new valid content.
- **Indeterminate**: a condition whose evaluation failed, such as one that reads a missing client address ([Failures close](#failures-close)).
- **Counts against allowing**: what an indeterminate condition does. A `deny` rule denies, and an `allow` rule does not match.
- **Enforce mode, audit mode**: the `mode` of a rule or of the policy. A rule in audit mode reports its matches and never decides. A policy in audit mode allows every request, and reports the denials it would have applied ([Audit a policy](./policy-rules.md#audit-a-policy)).
- **Upstream**: the service behind Envoy, which receives the requests that Envoy sends on.
- **Upstream header**: a header of [`upstream.headers`](../reference/configuration.md#upstream-headers), which tessera has Envoy set on a request that it sends on.
- **Decision field**: a field of [`log.decision_fields`](../reference/configuration.md#log-decision-fields), which tessera adds to the `decision` event.
- **Built-in metrics**: the metrics that tessera defines, whose names start with `tessera_` but not with `tessera_x_` ([Metrics reference](../reference/metrics.md)).
- **Custom metrics**: the counters of decisions that [`metrics.custom`](../reference/configuration.md#metrics-custom) declares, exported as `tessera_x_<name>_total`.
- **gRPC listener, admin listener**: the listeners at [`server.listen`](../reference/configuration.md#server-listen), for Envoy, and at [`admin.listen`](../reference/configuration.md#admin-listen), for probes and metrics.
