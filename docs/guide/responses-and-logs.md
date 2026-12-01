---
description: "Choose what a denied client gets, send headers to the upstream, log decisions with fields of your own, and keep secret headers out of what tessera writes."
---

# Shape responses and logs

Choose what **tessera** answers Envoy and records once the policy decides a request. At the end, a denied client gets the response you chose, the upstream receives headers of your own, and the log events carry the fields you need, without secrets.

This is the last step of the [path of a request](./how-tessera-works.md#response).

## Choose what Envoy answers

A denied client gets the status, body and headers of [`policy.deny_response`](../reference/configuration.md#policy-deny-response), `403` without a body by default. A `deny` rule can have a [`response`](../reference/configuration.md#policy-rules-response) of its own, whose keys replace those of `policy.deny_response`:

```yaml [config.yaml]
policy:
  default_action: deny
  deny_response:
    body: '{"error": "forbidden"}'
    headers:
      content-type: application/json
  rules:
    - name: admin
      action: deny
      when: request.path.startsWith("/admin") && !client.ip.inCidr("203.0.113.0/24")
      response:
        status: 404
        body: '{"error": "not found"}'
```

A request denied by `admin` gets `404`, the body `{"error": "not found"}` and the header `content-type: application/json`. Any other denied request gets `403` and the body `{"error": "forbidden"}`, with the same header.

With [`policy.mode: audit`](../reference/configuration.md#policy-mode), no client gets a denial. Envoy sends every request on, and the decision events report the denials that tessera did not enforce ([Audit a policy](./policy-rules.md#audit-a-policy)).

## Send headers to the upstream

[`upstream.headers`](../reference/configuration.md#upstream-headers) sets headers of your own on every request that Envoy sends on: an allowed request, and a denied request that `policy.mode: audit` lets through. Each header is the value of an [expression](../reference/expressions.md#upstream-headers) whose result is a string. tessera computes it after the decision, from what the rules read: the same request, the same sets and the same enrichment records.

Use upstream headers to tell the upstream what tessera knows of the client, such as what the [enrichments](./enrichments.md) say of its address:

```yaml [config.yaml]
enrichment:
  geo:
    database: /var/lib/geoip/GeoLite2-City.mmdb
  asn:
    database: /var/lib/geoip/GeoLite2-ASN.mmdb
upstream:
  headers:
    x-client-country: geo.country.code
    x-client-asn: 'asn.found ? string(asn.number) : ""'
```

- An expression that gives an empty string removes the header. `asn.found ? string(asn.number) : ""` sends no `x-client-asn`, rather than `0`, for an address that the database does not have.
- An expression that fails, or that gives a value that cannot be sent, removes the header too, and the decision does not change. [`tessera_upstream_header_errors_total`](../reference/metrics.md#tessera-upstream-header-errors-total) counts it, by header and cause, and no log event reports it.
- Some names are not allowed, such as `host`, `authorization` and the names that start with `x-envoy-`. [`upstream.headers`](../reference/configuration.md#upstream-headers) lists them, with the limits on the headers and their values.

### Send a header that the upstream can trust

A header that `upstream.headers` declares belongs to tessera. tessera asks Envoy to replace the value that the client sent with its own, or to remove the client's header when tessera has no value. The client's value then never reaches the upstream under that name ([gRPC API reference](../reference/grpc-api.md#authorization-service)). To let the upstream trust such a header:

1. Declare the header in `upstream.headers`, with an expression that gives an empty string when tessera has nothing to say, as `x-client-asn` above.
2. Set `headers_with_underscores_action` to `REJECT_REQUEST` in Envoy's HTTP connection manager, as [Reject header names with underscores](./connect-envoy.md#reject-header-names-with-underscores) shows. With Envoy's default, a client can send `x_client_country`, which tessera neither replaces nor removes. An upstream that reads the headers as CGI variables can take its value for that of `x-client-country`.

To be warned when tessera removes a header because its expression fails, use the alert `TesseraUpstreamHeaderErrors` of [Monitor with Prometheus](./monitoring.md#alerts).

## Log the decisions

A [`decision`](../reference/logs.md#decision) event records one decision: the request, the client address, the action, the rule and the reason. [`log.decisions`](../reference/configuration.md#log-decisions) chooses the decisions that write one:

- `deny`, the default: the denials, and the allows in which a `deny` rule in `audit` mode matched;
- `all`: every decision;
- `none`: none.

[`log.level`](../reference/configuration.md#log-level) applies too: the event of an allow has the level `info`, and that of a denial `warn`.

[`log.decision_fields`](../reference/configuration.md#log-decision-fields) adds fields of your own to every event, each the value of an expression whose result is a string:

```yaml [config.yaml]
enrichment:
  geo:
    database: /var/lib/geoip/GeoLite2-City.mmdb
log:
  decisions: all
  decision_fields:
    agent: request.headers["user-agent"]
    country: geo.country.code
```

- tessera computes the fields only for the events that it writes, after the decision, from what the rules read.
- A field whose expression fails, such as `agent` for a request without `User-Agent`, is empty.
- A decision field cannot read what tessera never logs: the query, a secret header, and the headers otherwise than by a literal name. tessera rejects such an expression when it reads the configuration ([Decision fields](../reference/expressions.md#decision-fields), [What is never logged](../reference/logs.md#what-is-never-logged)).

::: tip A decision never waits for its event
tessera queues the `decision` events and writes them in the background. When standard output cannot keep up, tessera drops events and counts them in [`tessera_decision_logs_dropped_total`](../reference/metrics.md#tessera-decision-logs-dropped-total) ([The queue of decision events](../reference/logs.md#the-queue-of-decision-events)). [`tessera_decisions_total`](../reference/metrics.md#tessera-decisions-total) counts every decision.
:::

## Keep secret headers out of the logs

The values of `authorization`, `proxy-authorization` and `cookie` are always secret. [`secret_headers`](../reference/configuration.md#secret-headers) adds headers of your own, such as an API key:

```yaml [config.yaml]
secret_headers:
  - x-api-key
policy:
  default_action: deny
  rules:
    - name: api-key
      action: allow
      when: '"x-api-key" in request.headers && request.headers["x-api-key"].startsWith("k-")'
```

Conditions and upstream headers read a secret header as any other. What tessera writes keeps its value out:

- a decision field cannot read it, so no event holds it;
- a [custom metric](./custom-metrics.md) cannot read it either, so no label holds it;
- `tessera eval` shows it as `[REDACTED]`, and so it shows the value of an upstream header that reads it.

Only the value is secret, not what tessera derives from the header. With `user-agent` among the secret headers, the attributes of `ua` stay readable ([`secret_headers`](../reference/configuration.md#secret-headers)).

## Verify it

[`tessera eval`](../reference/cli.md#tessera-eval) decides a request that you describe, without Envoy, and shows what tessera would answer:

- for a denial, the status of the response, and with `--output json` its body and headers;
- for a request that Envoy sends on, each upstream header with its value, or `removed`;
- the values of the secret headers as `[REDACTED]`.

With the configuration of [Keep secret headers out of the logs](#keep-secret-headers-out-of-the-logs):

```sh
tessera eval --config config.yaml --ip 192.0.2.10 --header 'x-api-key: k-123'
```

```text
request.headers["x-api-key"]  [REDACTED]

api-key  true -> allow

decision: allow (rule api-key, reason rule)
```

[Upstream headers](../reference/cli.md#upstream-headers) in the CLI reference shows the output with upstream headers.

`tessera eval` writes no `decision` event, and so does not show the decision fields: see them in the events of `tessera serve`. The example databases of the [configuration examples](../reference/examples.md#the-example-databases) place `192.0.2.7` in Italy. With them and the configuration of [Log the decisions](#log-the-decisions), a request from that address writes:

```text
ts=2026-11-30T16:13:37.056Z level=info msg=decision request_id=322597a1-888d-4d93-b634-bd28d9578a11 host=www.example.com method=GET path=/ client_ip=192.0.2.7 action=allow enforced=true rule=default reason=default duration_ms=0.058 agent=curl/8.14.1 country=IT
```

The decision fields come last, in the order of their names. The same request without `User-Agent` writes `agent=""`.

## Next steps

- [Count decisions with custom metrics](./custom-metrics.md): counters of decisions, by labels that your expressions compute.
- [Monitor with Prometheus](./monitoring.md): the decision metrics, and alerts on dropped events and failed upstream headers.
- [Logs reference](../reference/logs.md): every event and field.
