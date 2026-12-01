---
description: "Scrape tessera's metrics with Prometheus, query its decisions and the freshness of its data, and alert when something fails."
---

# Monitor with Prometheus

Scrape the metrics of **tessera** with Prometheus, and alert when its conditions fail, its data goes stale, or it drops work. Every metric on this page is in the [metrics reference](../reference/metrics.md), with its labels and their values.

## Prerequisites

- A running tessera ([Quickstart](./quickstart.md) or [Deploy and shut down](./deployment.md)).
- A Prometheus server that reaches the admin listener of each instance.

## Scrape the admin listener

tessera serves its metrics on the admin listener, at [`/metrics`](../reference/admin-endpoints.md#metrics), next to the probes. The listener has no authentication: let only Prometheus and your probes reach it ([`admin.listen`](../reference/configuration.md#admin-listen)).

Add a job for tessera to the Prometheus configuration, with the admin listener of each instance as a target:

```yaml [prometheus.yml]
scrape_configs:
  - job_name: tessera
    static_configs:
      - targets:
          - tessera:9090
```

The default metrics path, `/metrics`, is the one that tessera serves.

## Check the scrape

Read one metric from the admin listener:

```sh
curl -s http://127.0.0.1:9090/metrics | grep '^tessera_policy_audit_mode'
```

```text
tessera_policy_audit_mode 0
```

In Prometheus, the query `up{job="tessera"}` returns 1 for each instance that it scrapes.

## Useful queries

The queries below use a window of 5 minutes: choose yours. The series of the built-in metrics exist from startup, at zero for a counter, so a query returns them before the first request. Each instance counts its own decisions: the `sum` in a query adds up the instances.

### Decisions

```text
sum by (action, rule, reason) (rate(tessera_decisions_total[5m]))
sum by (rule) (rate(tessera_decisions_total{action="deny", enforced="true"}[5m]))
```

The first query splits the decisions by action, by the rule that decided, and by reason. `rule="default"` counts the requests that no rule decided. `reason="error"` counts the denials by a `deny` rule whose condition could not be evaluated. The second query shows which rules deny requests ([`tessera_decisions_total`](../reference/metrics.md#tessera-decisions-total)).

### Conditions that cannot be evaluated

```text
sum by (rule, cause) (rate(tessera_rule_evaluation_errors_total[5m]))
```

A condition that cannot be evaluated counts against allowing: a `deny` rule denies, and an `allow` rule does not match. `cause` says why ([`tessera_rule_evaluation_errors_total`](../reference/metrics.md#tessera-rule-evaluation-errors-total)). `client_ip_missing` usually means that tessera reads the client address from the wrong source ([Set the client address](./client-address.md)).

### Audit mode

```text
tessera_policy_audit_mode
sum by (rule) (rate(tessera_audit_matches_total[5m]))
sum by (rule) (rate(tessera_decisions_total{enforced="false"}[5m]))
```

`tessera_policy_audit_mode` is `1` while [`policy.mode`](../reference/configuration.md#policy-mode) is `audit`. tessera then allows every request, and counts the denials it would have applied with `enforced="false"`: the third query shows them by rule. While the policy enforces, no series has `enforced="false"`, and the query returns nothing.

The second query is about another setting: it counts the matches of each rule that has [`mode: audit`](../reference/configuration.md#policy-rules-mode), whatever the mode of the policy ([`tessera_audit_matches_total`](../reference/metrics.md#tessera-audit-matches-total)).

### Decision time

```text
histogram_quantile(0.99, sum by (le) (rate(tessera_decision_duration_seconds_bucket[5m])))
```

The time of a decision inside tessera, without the network. A quantile is only as precise as the [buckets](../reference/metrics.md#tessera-decision-duration-seconds).

### Sets and databases

```text
time() - tessera_set_last_refresh_success_timestamp_seconds
tessera_set_available
time() - tessera_enrichment_database_build_timestamp_seconds
```

The first query gives, for each set read from a file, the seconds since the last successful check of the file. When that age passes [`sets.<name>.max_staleness`](../reference/configuration.md#sets-name-max-staleness), the set is unavailable, and `tessera_set_available` is `0`.

By default, `max_staleness` is `0s`: a set has no limit and never becomes unavailable, so the first query is the only sign that its file stopped passing the checks.

The third query is the age of the data in each database, from its build time.

### TLS

```text
tessera_tls_certificate_not_after_timestamp_seconds - time()
increase(tessera_tls_handshake_errors_total[5m])
```

With [`server.tls`](../reference/configuration.md#server-tls), the first query gives the seconds left before the certificate of the gRPC listener expires. The second gives the TLS handshakes that failed in the last 5 minutes: a client without a valid certificate, or an Envoy that refuses the certificate of tessera ([`tessera_tls_handshake_errors_total`](../reference/metrics.md#tessera-tls-handshake-errors-total)).

### Build and configuration

```text
count by (version, revision) (tessera_build_info)
count by (hash) (tessera_config_info)
```

They show which binary and which configuration each instance runs, during a rollout for example. More than one `hash` outside a rollout means that some instances run another configuration ([`tessera_config_info`](../reference/metrics.md#tessera-config-info)).

## Alerts

These alerting rules cover the failures and the settings that change decisions or hide them. Load them into Prometheus with `rule_files`, and adapt the thresholds to your sets and databases:

```yaml [tessera-alerts.yml]
groups:
  - name: tessera
    rules:
      - alert: TesseraDown
        expr: up{job="tessera"} == 0
        for: 1m
      - alert: TesseraConditionsIndeterminate
        expr: increase(tessera_rule_evaluation_errors_total[5m]) > 0
      - alert: TesseraSetCheckFailed
        expr: increase(tessera_set_refreshes_total{result=~"rejected|error"}[5m]) > 0
      - alert: TesseraSetStale
        expr: time() - tessera_set_last_refresh_success_timestamp_seconds > 120
      - alert: TesseraSetUnavailable
        expr: tessera_set_available == 0
      - alert: TesseraDatabaseCheckFailed
        expr: increase(tessera_enrichment_database_refreshes_total{result=~"rejected|error"}[1h]) > 0
      - alert: TesseraDatabaseOld
        expr: time() - tessera_enrichment_database_build_timestamp_seconds > 7 * 86400
      - alert: TesseraUpstreamHeaderErrors
        expr: increase(tessera_upstream_header_errors_total[5m]) > 0
      - alert: TesseraDecisionLogsDropped
        expr: increase(tessera_decision_logs_dropped_total[15m]) > 0
      - alert: TesseraCustomMetricsDropped
        expr: increase(tessera_custom_metric_dropped_total[15m]) > 0
      - alert: TesseraCustomMetricOverflow
        expr: increase(tessera_custom_metric_overflow_total[15m]) > 0
      - alert: TesseraConnectionsRefused
        expr: increase(tessera_grpc_connections_refused_total[5m]) > 0
      - alert: TesseraCertificateExpiring
        expr: tessera_tls_certificate_not_after_timestamp_seconds - time() < 14 * 86400
      - alert: TesseraHandshakeErrors
        expr: increase(tessera_tls_handshake_errors_total[5m]) > 10
        for: 10m
      - alert: TesseraPolicyInAuditMode
        expr: tessera_policy_audit_mode == 1
        for: 1d
```

| Alert | What it means | Where to look |
| --- | --- | --- |
| `TesseraDown` | Prometheus cannot scrape an instance. When Envoy cannot reach tessera either, it denies every request. | [Every request is denied](./troubleshooting.md#every-request-is-denied) |
| `TesseraConditionsIndeterminate` | Conditions could not be evaluated, and counted against allowing. | [Requests are denied with `reason=error`](./troubleshooting.md#requests-are-denied-with-reason-error) |
| `TesseraSetCheckFailed` | A check found a set file missing or invalid. tessera keeps the copy in use. | [`set_load_failed`](../reference/logs.md#set-load-failed) |
| `TesseraSetStale` | A set has not been checked successfully for 2 minutes. tessera keeps the last valid copy. Set the threshold above `refresh`, and below `max_staleness` when the set has one. | [Use sets](./sets.md#choose-what-an-unavailable-set-answers) |
| `TesseraSetUnavailable` | A set is older than its `max_staleness`, which you set: without it, the alert never fires. With the default `on_unavailable: fail`, the conditions on the set count against allowing. | [Use sets](./sets.md#choose-what-an-unavailable-set-answers) |
| `TesseraDatabaseCheckFailed` | A check found a database file missing or invalid. tessera keeps the copy in use. | [`database_load_failed`](../reference/logs.md#database-load-failed) |
| `TesseraDatabaseOld` | A database was built more than a week ago. MaxMind releases each GeoLite2 database at least twice a week, so its updates stopped. | [Enrich requests](./enrichments.md#keep-the-databases-up-to-date) |
| `TesseraUpstreamHeaderErrors` | tessera removed an upstream header because its expression failed. The decision did not change. | [`tessera_upstream_header_errors_total`](../reference/metrics.md#tessera-upstream-header-errors-total) |
| `TesseraDecisionLogsDropped` | `decision` events were dropped: the logs miss decisions. | [The queue of decision events](../reference/logs.md#the-queue-of-decision-events) |
| `TesseraCustomMetricsDropped` | The custom metrics did not count some decisions, because their queue was full. | [When tessera counts](../reference/metrics.md#when-tessera-counts) |
| `TesseraCustomMetricOverflow` | A custom metric has its `max_series` series, and did not count decisions with new label values. | [Keep the series few](./custom-metrics.md#keep-the-series-few) |
| `TesseraConnectionsRefused` | Envoy opened more connections than `server.max_connections` allows, and its calls on the refused ones failed. | [`server.max_connections`](../reference/configuration.md#server-max-connections) |
| `TesseraCertificateExpiring` | The certificate of the gRPC listener expires within 14 days, or has expired: Envoy refuses an expired certificate on its new connections. Renewal stopped, or tessera does not read the new files. | [Envoy gets the old certificate](./troubleshooting.md#envoy-gets-the-old-certificate) |
| `TesseraHandshakeErrors` | More than 10 TLS handshakes failed in 5 minutes, for 10 minutes: a client keeps failing to connect, as Envoy does when its TLS settings do not match those of tessera, and then its calls fail too. A port scan, or one client that fails a few times, does not fire it. | [Envoy cannot complete the TLS handshake](./troubleshooting.md#envoy-cannot-complete-the-tls-handshake) |
| `TesseraPolicyInAuditMode` | The policy has been in audit mode for a day: tessera allows every request. | [Audit a policy](./policy-rules.md#audit-a-policy) |

## Verify it

Check the rules file with `promtool`, which comes with Prometheus:

```sh
promtool check rules tessera-alerts.yml
```

```text
Checking tessera-alerts.yml
  SUCCESS: 15 rules found
```

Once Prometheus has loaded the file, the query `ALERTS{alertname=~"Tessera.*"}` lists the alerts that are pending or firing.

## Next steps

- [Troubleshooting](./troubleshooting.md): from a symptom to its cause.
- [Count decisions with custom metrics](./custom-metrics.md): counters of decisions with labels of your own.
- [Metrics reference](../reference/metrics.md): every metric, its labels and their values.
