---
description: "What tessera does for Envoy, its features and configuration, what it leaves to other tools, and how it compares with the alternatives."
---

# What is tessera?

**tessera** is an external authorization service for [Envoy](https://www.envoyproxy.io/). Envoy asks it about each HTTP request, and tessera allows or denies the request with ordered rules declared in one YAML file.

## The problem

Teams that run an ingress based on Envoy often need to answer questions like these before a request reaches the upstream:

- Does this call really come from a partner's network?
- Is this address on the block list that the security team updates during an incident?
- Can this page be served in this country?
- Does this traffic come from a hosting provider, and so probably from a program rather than a person?

Envoy's own filters answer part of this. The RBAC filter, for example, matches addresses and headers against lists written in Envoy's configuration, so updating a list means updating that configuration. General-purpose policy engines can answer all of it, but you learn their language, source the data and build the rest yourself.

tessera sits in between. It does this one job, through Envoy's `ext_authz` filter, with the rules of one YAML file. The rules read who sends the request (address, network, location, autonomous system, client software) and what it asks for (host, method, path, headers). [How tessera works](./how-tessera-works.md) follows a request through these steps.

## Features

- **Ordered rules.** `allow` and `deny` rules whose conditions are [CEL](https://cel.dev/) expressions. The first rule whose condition is true decides, and a default action decides the rest ([Write policy rules](./policy-rules.md)).
- **A client address from the source you choose.** tessera reads it from the connection, from `X-Forwarded-For` behind your proxies, or from a header that a proxy sets ([Set the client address](./client-address.md)).
- **Location, network and client software.** The country, city, location and autonomous system of the client address come from MaxMind DB files. The browser, operating system, device or bot come from the `user-agent` header ([Enrich requests](./enrichments.md)).
- **Lists that update on their own.** Sets of networks, AS numbers, strings or geographic areas, written in the configuration or read from local files. tessera checks the files in the background, and uses their new valid content without a restart ([Use sets](./sets.md)).
- **Responses and upstream headers.** A denied client gets the status, body and headers you choose. The requests that Envoy sends on carry headers of your own, such as the client's country ([Shape responses and logs](./responses-and-logs.md)).
- **Try before you enforce.** `tessera eval` shows rule by rule how a request is decided, without Envoy. Audit mode reports the denials of a rule, or of the whole policy, without applying them ([Audit a policy](./policy-rules.md#audit-a-policy)).
- **Fails closed, within ceilings.** A decision reads memory only. A condition that cannot be evaluated never allows a request, and every resource has a configured ceiling ([Failure modes](../reference/failure-modes.md)).
- **Logs, metrics and probes.** Log events in logfmt or JSON for the decisions you select, Prometheus metrics, and liveness and readiness on a separate admin listener ([Monitor with Prometheus](./monitoring.md)). Custom metrics count the decisions by labels that you define ([Count decisions with custom metrics](./custom-metrics.md)).

## The configuration at a glance

One YAML file configures tessera. Only [`policy.default_action`](../reference/configuration.md#policy-default-action) is required in every file. Every other block is optional. This policy keeps AI crawlers out, hides the admin pages from outside the office networks, and allows reads of the public site:

<<< @/examples/quickstart.yaml{yaml}

tessera evaluates the rules in order, and the first rule whose condition is true decides. A request that no rule decides gets the default action, here `deny`.

The top-level blocks besides `policy`:

| Block | What it controls | Read more |
| --- | --- | --- |
| [`client_ip`](../reference/configuration.md#client-ip) | Where tessera reads the client address. | [Set the client address](./client-address.md) |
| [`sets`](../reference/configuration.md#sets) | Named lists of networks, AS numbers, strings or geographic areas. | [Use sets](./sets.md) |
| [`enrichment`](../reference/configuration.md#enrichment) | The MaxMind DB files of `geo` and `asn`, and the analysis of the `user-agent` header. | [Enrich requests](./enrichments.md) |
| [`upstream`](../reference/configuration.md#upstream) | The headers that tessera sets on the requests that Envoy sends on. | [Shape responses and logs](./responses-and-logs.md#send-headers-to-the-upstream) |
| [`log`](../reference/configuration.md#log) | The log format and level, the decisions that write an event, and the fields of the event. | [Shape responses and logs](./responses-and-logs.md#log-the-decisions) |
| [`secret_headers`](../reference/configuration.md#secret-headers) | The headers whose values tessera never writes. | [Shape responses and logs](./responses-and-logs.md#keep-secret-headers-out-of-the-logs) |
| [`metrics`](../reference/configuration.md#metrics) | Custom metrics: counters of decisions with labels of your own. | [Count decisions with custom metrics](./custom-metrics.md) |
| [`server`](../reference/configuration.md#server) | The gRPC listener that Envoy calls, its TLS, its limits, and the shutdown. | [Deploy and shut down](./deployment.md) |
| [`admin`](../reference/configuration.md#admin) | The admin listener, for probes and metrics. | [Monitor with Prometheus](./monitoring.md) |

[Configuration examples](../reference/examples.md) has complete files to start from.

## What it leaves to other tools

- **Authentication.** tessera does not verify the tokens, sessions or certificates of users: Envoy has filters for that. Only the client certificate of Envoy itself, with [`server.tls.client_ca_file`](../reference/configuration.md#server-tls-client-ca-file).
- **Rate limiting.** Envoy has a dedicated rate limit service.
- **Request bodies.** tessera does not inspect them: it is not a web application firewall.
- **Application permissions.** tessera decides on the origin and the shape of a request, not on what a user may do inside the application.
- **A control plane.** No Kubernetes custom resources, no operator, no user interface: one configuration file.
- **Proxies other than Envoy.** tessera is built for Envoy's `ext_authz` protocol.

## Compared with the alternatives

| Alternative | What it offers | How tessera differs |
| --- | --- | --- |
| Envoy's RBAC filter | Rules on addresses and headers, in Envoy's configuration | The policy lives in a file of its own, with lists that update without a change to Envoy's configuration. Rules also read the location and autonomous system of the client address from MaxMind DB files, and the client software from the `user-agent` header |
| OPA with its Envoy plugin | A general language and any data | No Rego to learn and no data distribution to build; in exchange, tessera does only this |
| Application authorization services, such as Cerbos and OpenFGA | Who may do what on which resource | A different problem: tessera works earlier, on the origin of the request |
| oauth2-proxy and similar tools | User authentication | A different problem |

## The name

> **tessera** · *Latin and Italian, plural* tesserae · stressed on the first syllable: *TESS‑eh‑ra*
>
> 1. A small square of stone, glass or ceramic, set with many others into a mosaic.
> 2. A token shown to be let in: in Rome, the wooden tablet that carried the night's watchword through the army camp; in Italian today, the card you show at the door, from a membership card to a season pass.

The word probably comes from the Greek for *four*, after the four corners of the little block. Romans used tesserae for both jobs. They paved floors and walls with them. They also handed them out as tokens of trust: the army's watchword, a guest's proof of who they were, a citizen's claim to a share of grain.

tessera takes its name from both meanings. Like the token at the gate, it decides who gets through. Like the tiles of a mosaic, its rules are small and plain on their own, and set side by side they make the whole access policy.

The name is always written in lowercase, even at the start of a sentence.

## Related pages

- [Quickstart](./quickstart.md): decide a first request, then run tessera behind Envoy.
- [How tessera works](./how-tessera-works.md): the path of a request, and how tessera is built around it.
- [Configuration examples](../reference/examples.md): complete configurations with sets, enrichments and custom metrics.
- [Versioning](../reference/versioning.md): the interfaces that releases keep compatible. The [changelog](../reference/changelog.md) lists the changes of each release.
