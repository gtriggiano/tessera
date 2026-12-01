---
description: "Every Prometheus metric that tessera serve exports on the admin listener, with its type and labels, and the custom metrics that the configuration defines."
---

# Metrics reference

`tessera serve` exports Prometheus metrics on the admin listener, at [`/metrics`](./admin-endpoints.md#metrics). This page lists every built-in metric of **tessera**, whose name starts with `tessera_`, with its type and labels. Metric names, types, labels and buckets are part of the [public interface](./versioning.md#public-interface).

The page also describes the [custom metrics](#custom-metrics) that the configuration defines, and the standard [Go and process metrics](#go-and-process-metrics). [Monitor with Prometheus](../guide/monitoring.md) shows how to scrape these metrics, query them and alert on them.

| Metric | Type | Labels |
| --- | --- | --- |
| [`tessera_build_info`](#tessera-build-info) | gauge | `version`, `revision`, `go_version` |
| [`tessera_config_info`](#tessera-config-info) | gauge | `hash` |
| [`tessera_grpc_connections_refused_total`](#tessera-grpc-connections-refused-total) | counter | none |
| [`tessera_tls_certificate_not_after_timestamp_seconds`](#tessera-tls-certificate-not-after-timestamp-seconds) | gauge | none |
| [`tessera_tls_handshake_errors_total`](#tessera-tls-handshake-errors-total) | counter | none |
| [`tessera_decisions_total`](#tessera-decisions-total) | counter | `action`, `enforced`, `rule`, `reason` |
| [`tessera_decision_duration_seconds`](#tessera-decision-duration-seconds) | histogram | `action` |
| [`tessera_audit_matches_total`](#tessera-audit-matches-total) | counter | `rule` |
| [`tessera_rule_evaluation_errors_total`](#tessera-rule-evaluation-errors-total) | counter | `rule`, `cause` |
| [`tessera_policy_audit_mode`](#tessera-policy-audit-mode) | gauge | none |
| [`tessera_decision_logs_dropped_total`](#tessera-decision-logs-dropped-total) | counter | none |
| [`tessera_upstream_header_errors_total`](#tessera-upstream-header-errors-total) | counter | `header`, `cause` |
| [`tessera_set_entries`](#tessera-set-entries) | gauge | `set`, `type`, `source` |
| [`tessera_set_available`](#tessera-set-available) | gauge | `set`, `type`, `source` |
| [`tessera_set_last_refresh_success_timestamp_seconds`](#tessera-set-last-refresh-success-timestamp-seconds) | gauge | `set`, `type`, `source` |
| [`tessera_set_refreshes_total`](#tessera-set-refreshes-total) | counter | `set`, `type`, `source`, `result` |
| [`tessera_set_refresh_duration_seconds`](#tessera-set-refresh-duration-seconds) | histogram | `set`, `type`, `source` |
| [`tessera_enrichment_database_build_timestamp_seconds`](#tessera-enrichment-database-build-timestamp-seconds) | gauge | `database` |
| [`tessera_enrichment_database_last_refresh_success_timestamp_seconds`](#tessera-enrichment-database-last-refresh-success-timestamp-seconds) | gauge | `database` |
| [`tessera_enrichment_database_refreshes_total`](#tessera-enrichment-database-refreshes-total) | counter | `database`, `result` |
| [`tessera_enrichment_database_refresh_duration_seconds`](#tessera-enrichment-database-refresh-duration-seconds) | histogram | `database` |
| [`tessera_enrichment_user_agent_cache_lookups_total`](#tessera-enrichment-user-agent-cache-lookups-total) | counter | `result` |
| [`tessera_enrichment_user_agent_cache_entries`](#tessera-enrichment-user-agent-cache-entries) | gauge | none |
| [`tessera_custom_metric_series`](#tessera-custom-metric-series) | gauge | `metric` |
| [`tessera_custom_metric_overflow_total`](#tessera-custom-metric-overflow-total) | counter | `metric` |
| [`tessera_custom_metric_errors_total`](#tessera-custom-metric-errors-total) | counter | `metric`, `expression`, `cause` |
| [`tessera_custom_metric_dropped_total`](#tessera-custom-metric-dropped-total) | counter | none |

Every series of these metrics exists from startup, at zero for a counter. Label values come from the configuration and from fixed lists, never from a request, so the number of series depends on the configuration alone. A thousand hosts, paths or client addresses add no series. The [custom metrics](#custom-metrics) are the exception. Their label values are what your expressions compute for each request, and their series appear as tessera counts them, up to a ceiling that you set.

## Build and configuration

### `tessera_build_info`

**Type:** gauge\
**Labels:** `version`, `revision`, `go_version`

Always `1`. The labels identify the binary, with the values that [`tessera version`](./cli.md#tessera-version) prints: `version` is `dev` and `revision` is `unknown` when the build did not set them.

```text
tessera_build_info{go_version="go1.27.4",revision="3c9d5e8f6a7b4c2d1e0f9a8b7c6d5e4f3a2b1c0d",version="{{VERSION}}"} 1
```

### `tessera_config_info`

**Type:** gauge\
**Labels:** `hash`

Always `1`. `hash` is the SHA-256, in lowercase hexadecimal, of what [`tessera config print`](./cli.md#tessera-config-print) writes for the configuration in use. Compare it across replicas to check that they all run the same configuration, or compute it yourself:

```sh
tessera config print --config config.yaml | sha256sum
```

```text
tessera_config_info{hash="66a168e11ca8bdba0135ae646185cab69b3492ea9cb88b4c163b11d838816190"} 1
```

`tessera config print` writes every value that contains an [environment variable substitution](./configuration.md#environment-variables) as `[REDACTED]`, so the hash never depends on a secret, and it does not change when only the value of such a variable changes. A relative socket path in [`server.listen`](./configuration.md#server-listen) is printed as an absolute path, which depends on the directory of the configuration file: compute the hash on the file that tessera reads, where it reads it. The output of `tessera config print` is not part of the [public interface](./versioning.md#public-interface), so the same file can have another hash in another release: compute it with the version that runs.

## gRPC listener

### `tessera_grpc_connections_refused_total`

**Type:** counter\
**Labels:** none

The connections to the gRPC listener that tessera closed as soon as it accepted them, because [`server.max_connections`](./configuration.md#server-max-connections) connections were already open. A value that grows means that Envoy needs more connections than the limit allows: raise it, or add replicas. tessera writes no log event for a refused connection.

The two metrics of TLS exist from startup when the configuration has [`server.tls`](./configuration.md#server-tls), and not otherwise.

### `tessera_tls_certificate_not_after_timestamp_seconds`

**Type:** gauge\
**Labels:** none

The expiry of the certificate in use on the gRPC listener, in seconds since the Unix epoch: the time of `not_after` in [`certificate_loaded`](./logs.md#certificate-loaded). It changes when a new connection gets a new certificate (see [`server.tls`](./configuration.md#server-tls)). `tessera_tls_certificate_not_after_timestamp_seconds - time()` is the time left before the certificate expires: alert on it to renew the certificate in time.

```text
tessera_tls_certificate_not_after_timestamp_seconds 1.8e+09
```

### `tessera_tls_handshake_errors_total`

**Type:** counter\
**Labels:** none

The TLS handshakes that failed on the gRPC listener. A handshake fails when the client:

- speaks HTTP/2 without TLS;
- offers no version of TLS from [`server.tls.min_version`](./configuration.md#server-tls-min-version) up;
- presents no client certificate, or one that the authorities of [`server.tls.client_ca_file`](./configuration.md#server-tls-client-ca-file) do not verify, when the configuration has the key;
- refuses the certificate of tessera, as Envoy does when it does not trust its authority or its name;
- does not offer the ALPN protocol `h2`;
- does not complete its handshake within 5 seconds.

tessera does not count:

- a connection on which the client sends nothing, such as a TCP health check;
- a handshake that fails once the shutdown has started to close the gRPC listener, at the end of [`server.drain_delay`](./configuration.md#server-drain-delay);
- a connection that [`server.max_connections`](./configuration.md#server-max-connections) refuses, which never starts its handshake: [`tessera_grpc_connections_refused_total`](#tessera-grpc-connections-refused-total) counts it.

tessera writes no log event for a failed handshake. A value that grows means that Envoy, or another client, cannot connect: see [Troubleshooting](../guide/troubleshooting.md#envoy-cannot-complete-the-tls-handshake).

## Decisions

### `tessera_decisions_total`

**Type:** counter\
**Labels:** `action`, `enforced`, `rule`, `reason`

The decisions of tessera, one for each request that Envoy asks about and that tessera decides.

| Label | Values |
| --- | --- |
| `action` | `allow` or `deny`: what the policy decided. |
| `enforced` | `false` when [`policy.mode: audit`](./configuration.md#policy-mode) let a denied request through, `true` otherwise. |
| `rule` | The name of the rule that decided, or `default` for [`policy.default_action`](./configuration.md#policy-default-action). |
| `reason` | `rule`: the condition of the rule was true. `default`: no rule decided. `error`: the condition of a `deny` rule could not be evaluated (see [Indeterminate conditions](./expressions.md#indeterminate-conditions)). |

The series are those that the policy can produce: for each rule not in `audit` mode, its action with the reason `rule`, and for a `deny` rule the reason `error` too, and the default action with the reason `default`. A rule in `audit` mode never decides, and has no series here: see [`tessera_audit_matches_total`](#tessera-audit-matches-total).

```text
tessera_decisions_total{action="deny",enforced="true",reason="rule",rule="blocked-networks"} 12
tessera_decisions_total{action="deny",enforced="true",reason="error",rule="blocked-networks"} 1
tessera_decisions_total{action="allow",enforced="true",reason="rule",rule="office"} 4508
tessera_decisions_total{action="deny",enforced="true",reason="default",rule="default"} 97
```

### `tessera_decision_duration_seconds`

**Type:** histogram\
**Labels:** `action`\
**Buckets:** `0.000025`, `0.00005`, `0.0001`, `0.00025`, `0.0005`, `0.001`, `0.0025`, `0.005`, `0.01`, `0.025`, `0.05`, `0.1`

The time of a decision, by `action`, `allow` or `deny`. It runs from when tessera received Envoy's call to the decision, and includes reading the request and its client address, and evaluating the rules and the [upstream headers](./configuration.md#upstream-headers). It does not count the recording of the decision, nor the time of the call in the network.

The rate of the sum over both actions, such as `sum(rate(tessera_decision_duration_seconds_sum[5m]))`, is the average number of decisions in progress over that window, as this histogram measures them.

### `tessera_audit_matches_total`

**Type:** counter\
**Labels:** `rule`

The requests for which the condition of a rule in [`audit` mode](./configuration.md#policy-rules-mode) was true, by rule. Each rule in `audit` mode has a series.

### `tessera_rule_evaluation_errors_total`

**Type:** counter\
**Labels:** `rule`, `cause`

The conditions that could not be evaluated and that counted against allowing, by rule and cause (see [Indeterminate conditions](./expressions.md#indeterminate-conditions)). Each rule has a series for each cause:

| `cause` | The condition |
| --- | --- |
| `client_ip_missing` | Read `client.ip`, `geo` or `asn`, and the request had no client address. |
| `expression` | Failed otherwise, such as on a missing header, a failed conversion, or the cost limit. |
| `panic` | Made tessera fail while it evaluated the condition, which it recovered (see [`panic_recovered`](./logs.md#panic-recovered)). |
| `set_unavailable` | Looked a value up in a set that was unavailable, with [`on_unavailable: fail`](./configuration.md#sets-name-on-unavailable). |
| `database_error` | Read [`geo` or `asn`](./expressions.md#geo), and tessera could not read the record of the client address in the database. |

A failure that `&&` or `||` absorbs does not make the condition indeterminate, and is not counted. A failure of tessera outside the evaluation of a condition is not counted either: the call fails without a decision, and [`panic_recovered`](./logs.md#panic-recovered) reports it (see [Failure modes](./failure-modes.md)). The log event [`evaluation_error`](./logs.md#evaluation-error) reports the same conditions.

### `tessera_policy_audit_mode`

**Type:** gauge\
**Labels:** none

`1` when [`policy.mode`](./configuration.md#policy-mode) is `audit`, `0` otherwise.

### `tessera_decision_logs_dropped_total`

**Type:** counter\
**Labels:** none

The [`decision`](./logs.md#decision) events that tessera dropped instead of writing them, because:

- their queue was full, as when standard output is slower than the decisions;
- the output was closed at the end of a shutdown;
- a write to standard output failed.

See [The queue of decision events](./logs.md#the-queue-of-decision-events).

### `tessera_upstream_header_errors_total`

**Type:** counter\
**Labels:** `header`, `cause`

The [upstream headers](./configuration.md#upstream-headers) that tessera removed from a request that Envoy sends on because their expression failed or gave a value that cannot be sent, by header and cause. `header` is the name of the header, in lowercase, and each declared header has a series for each cause:

| `cause` | The expression |
| --- | --- |
| `client_ip_missing` | Read `client.ip`, `geo` or `asn`, and the request had no client address. |
| `expression` | Failed otherwise, such as on a missing header, a failed conversion, or the cost limit; or gave a value longer than 4096 bytes, with an ASCII control character other than the horizontal tab, or not valid UTF-8. |
| `panic` | Made tessera fail while it evaluated the expression, which it recovered (see [`panic_recovered`](./logs.md#panic-recovered)). |
| `set_unavailable` | Looked a value up in a set that was unavailable, with [`on_unavailable: fail`](./configuration.md#sets-name-on-unavailable). |
| `database_error` | Read [`geo` or `asn`](./expressions.md#geo), and tessera could not read the record of the client address in the database. |

An expression that gives an empty string removes its header on purpose, and is not counted. The decision never changes, and no log event reports these errors: `tessera eval` shows the value of each header for a request (see [Upstream headers](./cli.md#upstream-headers)).

## Sets

The metrics of the sets have three labels: `set` is the name of the set, `type` its type, `cidr`, `asn`, `string` or `area`, and `source` where tessera reads it from:

| `source` | The set | Series |
| --- | --- | --- |
| `values` | Written in the configuration, in [`sets.<name>.values`](./configuration.md#sets-name-values). It never refreshes. | [`tessera_set_entries`](#tessera-set-entries) and [`tessera_set_available`](#tessera-set-available). |
| `file` | Read from [`sets.<name>.file`](./configuration.md#sets-name-file), and checked every [`sets.<name>.refresh`](./configuration.md#sets-name-refresh), which describes a check. | Every metric of this section. |

Each series that a set has exists from startup. tessera loads every set before it opens its listeners; for a set read from a file, that load counts as a check with the result `updated`. The log events [`set_loaded`](./logs.md#set-loaded), [`set_load_failed`](./logs.md#set-load-failed), [`set_unavailable`](./logs.md#set-unavailable) and [`set_available`](./logs.md#set-available) report the same changes.

### `tessera_set_entries`

**Type:** gauge\
**Labels:** `set`, `type`, `source`

The entries of the copy of the set in use: the values read from its source, a value written twice counted twice, or the polygons of an area set, as [`sets.<name>.max_entries`](./configuration.md#sets-name-max-entries) counts them. It changes when a new copy replaces the one in use, and stays the same when a check fails.

### `tessera_set_available`

**Type:** gauge\
**Labels:** `set`, `type`, `source`

`1` when the set is available, `0` when it is not. A set read from a file is unavailable while its last successful check, or the start of the checks before the first one, is older than [`sets.<name>.max_staleness`](./configuration.md#sets-name-max-staleness), and `contains` then answers what [`sets.<name>.on_unavailable`](./configuration.md#sets-name-on-unavailable) says. A set of `values` is always available.

### `tessera_set_last_refresh_success_timestamp_seconds`

**Type:** gauge\
**Labels:** `set`, `type`, `source`

The time of the last successful check of a set read from a file, in seconds since the Unix epoch: a check that found the file unchanged or that replaced the copy, the load at startup included. `time() - tessera_set_last_refresh_success_timestamp_seconds` is the age of the copy in use since that check, which `max_staleness` limits once tessera has checked the file. Before the first check, `max_staleness` counts from the start of the checks, when tessera is ready: until then, this age exceeds the one that `max_staleness` limits by the time that tessera took to start.

### `tessera_set_refreshes_total`

**Type:** counter\
**Labels:** `set`, `type`, `source`, `result`

The checks of the file of a set, the load at startup included, by result. Each set read from a file has a series for each result:

| `result` | The check |
| --- | --- |
| `updated` | Found new valid content, which replaced the copy in use. The load at startup counts here. |
| `unchanged` | Found the file unchanged, or read it and found the content of the copy in use. |
| `rejected` | Found content that is invalid, or that exceeds a ceiling or `max_entries`: the copy in use stays. |
| `error` | Found no file, or one that cannot be opened or read, or that is not a regular file: the copy in use stays. |

`updated` and `unchanged` are successful checks. A check that fails is counted at each `refresh` for as long as the file stays the same, while [`set_load_failed`](./logs.md#set-load-failed) reports the failure once.

### `tessera_set_refresh_duration_seconds`

**Type:** histogram\
**Labels:** `set`, `type`, `source`\
**Buckets:** `0.0001`, `0.001`, `0.01`, `0.1`, `0.25`, `0.5`, `1`, `2.5`, `5`, `10`, `30`, `60`

The time of each check of a set file that [`tessera_set_refreshes_total`](#tessera-set-refreshes-total) counts, whatever its result, the load at startup included. A check reads the state of the file and, when it has to, reads the file and builds the new copy. A check that trusts the state of an unchanged file reads no content.

## Enrichments

The metrics of the databases of the [enrichments](./configuration.md#enrichment) follow the checks of their files, and have the label `database`: `geo` for [`enrichment.geo`](./configuration.md#enrichment-geo), and `asn` for [`enrichment.asn`](./configuration.md#enrichment-asn). Each configured database has its series from startup, and a database that the configuration does not have has none. tessera loads every database before it opens its listeners, and that load counts as a check with the result `updated`. The log events [`database_loaded`](./logs.md#database-loaded) and [`database_load_failed`](./logs.md#database-load-failed) report the same changes.

The metrics of the analysis of the user-agent header, [`enrichment.user_agent`](./configuration.md#enrichment-user-agent), follow its cache: they exist from startup when the configuration has the analysis with a cache, that is with [`enrichment.user_agent.cache_entries`](./configuration.md#enrichment-user-agent-cache-entries) greater than `0`, and not otherwise.

### `tessera_enrichment_database_build_timestamp_seconds`

**Type:** gauge\
**Labels:** `database`

The build time of the copy of the database in use, from its metadata, in seconds since the Unix epoch: the time of `build_time` in [`database_loaded`](./logs.md#database-loaded). `time() - tessera_enrichment_database_build_timestamp_seconds` is the age of the data that tessera reads, whatever the time of the file: alert on it to learn that the updates of a database stopped.

```text
tessera_enrichment_database_build_timestamp_seconds{database="geo"} 1.7949096e+09
```

### `tessera_enrichment_database_last_refresh_success_timestamp_seconds`

**Type:** gauge\
**Labels:** `database`

The time of the last successful check of the file of the database, in seconds since the Unix epoch: a check that found the file unchanged or that replaced the copy, the load at startup included. See [`enrichment.geo.refresh`](./configuration.md#enrichment-geo-refresh).

### `tessera_enrichment_database_refreshes_total`

**Type:** counter\
**Labels:** `database`, `result`

The checks of the file of a database, the load at startup included, by result, with the values of [`tessera_set_refreshes_total`](#tessera-set-refreshes-total):

| `result` | The check |
| --- | --- |
| `updated` | Found a new valid database, which replaced the copy in use. The load at startup counts here. |
| `unchanged` | Found the file unchanged, or read it and found the content of the copy in use. |
| `rejected` | Found a file that is not a valid database, or larger than 512 MiB: the copy in use stays. |
| `error` | Found no file, or one that cannot be opened or read, or that is not a regular file: the copy in use stays. |

A check that fails is counted at each `refresh` for as long as the file stays the same, while [`database_load_failed`](./logs.md#database-load-failed) reports the failure once.

### `tessera_enrichment_database_refresh_duration_seconds`

**Type:** histogram\
**Labels:** `database`\
**Buckets:** `0.0001`, `0.001`, `0.01`, `0.1`, `0.25`, `0.5`, `1`, `2.5`, `5`, `10`, `30`, `60`

The time of each check of a database file that [`tessera_enrichment_database_refreshes_total`](#tessera-enrichment-database-refreshes-total) counts, whatever its result, the load at startup included. A check reads the state of the file and, when it has to, reads the file and checks the database.

### `tessera_enrichment_user_agent_cache_lookups_total`

**Type:** counter\
**Labels:** `result`

The lookups of a user-agent header in the cache of the analysis, one for each decision that reads [`ua`](./expressions.md#ua) and whose request has a nonempty `user-agent` header, by result. A decision that does not read `ua`, and a request without the header, look nothing up.

| `result` | The lookup |
| --- | --- |
| `hit` | Found the record of the header in the cache: tessera did not analyze it. |
| `miss` | Did not find it: tessera analyzed the header, and put its record in the cache unless other decisions were using the cache at that moment. |

`rate(tessera_enrichment_user_agent_cache_lookups_total{result="hit"}[5m])` divided by the rate of all lookups is the share of decisions that found their header in the cache. A low share with a cache that stays full means that clients send more different headers than it holds.

### `tessera_enrichment_user_agent_cache_entries`

**Type:** gauge\
**Labels:** none

The headers whose records the cache holds, read at each scrape. It never exceeds [`enrichment.user_agent.cache_entries`](./configuration.md#enrichment-user-agent-cache-entries).

## Custom metrics

The custom metrics are the counters of the decisions that [`metrics.custom`](./configuration.md#metrics-custom) defines: each one is a counter named `tessera_x_<name>_total`, with the labels of [`metrics.custom.<name>.labels`](./configuration.md#metrics-custom-name-labels) and the `# HELP` text of [`metrics.custom.<name>.description`](./configuration.md#metrics-custom-name-description). No built-in metric starts with `tessera_x_`. Without `metrics.custom`, `/metrics` has no custom metric and none of the four metrics of this section. [Count decisions with custom metrics](../guide/custom-metrics.md) shows how to write them.

```text
# HELP tessera_x_geo_decisions_total Decisions by host, continent and country.
# TYPE tessera_x_geo_decisions_total counter
tessera_x_geo_decisions_total{action="allow",continent="EU",country="IT",host="www.example.com"} 4508
tessera_x_geo_decisions_total{action="deny",continent="-",country="-",host="other"} 12
```

- **Series.** A series appears when tessera counts the first decision with its values, not at startup, and never goes away while tessera runs. A metric has at most [`max_series`](./configuration.md#metrics-custom-name-max-series) series: when it has them all, a decision with a new combination of values is not counted, and [`tessera_custom_metric_overflow_total`](#tessera-custom-metric-overflow-total) counts it; the existing series go on counting. Which series a full metric holds depends on the order in which the decisions came, and can differ after a restart and between replicas.
- **Values.** A label whose expression fails, gives an empty string or gives a string that is not valid UTF-8 has the value `-`; a value longer than 128 bytes is cut at a character boundary. Only the failures and the strings that are not valid UTF-8 are counted, in [`tessera_custom_metric_errors_total`](#tessera-custom-metric-errors-total).
- **Order of the labels.** The labels of a series are in the order of their names, as for every metric.
- **Concurrent scrapes.** tessera collects the series of the custom metrics for one scrape at a time: a scrape of `/metrics` that comes while another is collecting them waits until that one has them all, then collects its own. Its response is the one it would get alone.

### When tessera counts

tessera answers Envoy first, and counts the decision in the custom metrics afterwards, in the background, so that the response never waits for them:

1. After the decision, its metrics and its [`decision`](./logs.md#decision) event, tessera puts the decision in a queue of at most 4096 decisions and 8 MiB of their requests. The size of a request is an estimate of the memory that it holds: the bytes of its method, host, path, query and headers, an eighth more for memory rounding, a fixed amount for each header and a fixed amount for the rest.
2. Workers, as many as the processors that the Go runtime uses (`GOMAXPROCS`), take the decisions from the queue. For each metric, a worker evaluates [`when`](./configuration.md#metrics-custom-name-when), then, when it is true, the labels, with what the decision read: the same request, the same copies of the sets and of the databases, and the records of the enrichments.
3. A decision that does not fit the queue is dropped: no custom metric counts it, [`tessera_custom_metric_dropped_total`](#tessera-custom-metric-dropped-total) counts it, and [`custom_metrics_dropped`](./logs.md#custom-metrics-dropped) reports it. tessera never waits for room in the queue.
4. During a shutdown, the workers stop once the calls in progress have finished or been cancelled (see [Signals of `serve`](./cli.md#signals-of-serve)), and the decisions still in the queue are not counted, nor dropped.

Under overload, when the processors are busy, the queue fills up and the custom metrics count fewer decisions than [`tessera_decisions_total`](#tessera-decisions-total). A scrape can also see a decision in `tessera_decisions_total` before the custom metrics count it. Otherwise, for each custom metric, the sum of the values of its series, its overflows and the decisions that its `when` left out, because it was false or could not be evaluated, equals the sum of `tessera_decisions_total` less `tessera_custom_metric_dropped_total`.

### `tessera_custom_metric_series`

**Type:** gauge\
**Labels:** `metric`

The series of each custom metric, by `metric`, the name of the metric in `metrics.custom`, such as `geo_decisions`: at most its `max_series`. Alert when it approaches `max_series`, before the metric starts to overflow.

### `tessera_custom_metric_overflow_total`

**Type:** counter\
**Labels:** `metric`

The decisions that a custom metric did not count because it had its `max_series` series and the combination of the values of its labels was new, by `metric`. [`custom_metric_overflow`](./logs.md#custom-metric-overflow) reports them too. A value that grows means that a label has more values than you expected: see [Keep the series few](../guide/custom-metrics.md#keep-the-series-few).

### `tessera_custom_metric_errors_total`

**Type:** counter\
**Labels:** `metric`, `expression`, `cause`

The expressions of the custom metrics that failed, by `metric`, `expression` and `cause`. `expression` is `when` for the condition, and `labels.<label>` for a label, such as `labels.country`. Each label of a metric has a series for each cause, and so has its `when`, unless the metric has none or its `when` is the literal `true`, which cannot fail.

| `cause` | The expression |
| --- | --- |
| `client_ip_missing` | Read `client.ip`, `geo` or `asn`, and the request had no client address. |
| `expression` | Failed otherwise, such as on a missing header, a failed conversion, or the cost limit; or, for a label, gave a string that is not valid UTF-8. |
| `panic` | Made tessera fail while it evaluated the expression, which it recovered (see [`panic_recovered`](./logs.md#panic-recovered)). |
| `set_unavailable` | Looked a value up in a set that was unavailable, with [`on_unavailable: fail`](./configuration.md#sets-name-on-unavailable). |
| `database_error` | Read [`geo` or `asn`](./expressions.md#geo), and tessera could not read the record of the client address in the database. |

A `when` that fails leaves the decision out of the metric. A label that fails has the value `-`, and the decision is counted. A label whose expression gives an empty string has the value `-` too, but is not counted here. No log event reports these errors.

### `tessera_custom_metric_dropped_total`

**Type:** counter\
**Labels:** none

The decisions that no custom metric counted because their queue was full (see [When tessera counts](#when-tessera-counts)). [`custom_metrics_dropped`](./logs.md#custom-metrics-dropped) reports them too.

## Go and process metrics

`/metrics` also exports the standard collectors of the Prometheus Go client:

- `go_*`: the Go runtime, such as `go_goroutines`, `go_threads`, `go_info`, `go_gc_duration_seconds` and the `go_memstats_*` memory statistics;
- `process_*`: the process, such as `process_cpu_seconds_total`, `process_resident_memory_bytes`, `process_open_fds` and `process_start_time_seconds`. Which `process_*` metrics exist depends on the operating system.

A scrape reads the `tessera_*` metrics from the counters, gauges and histograms that tessera keeps in memory. It reads the `go_*` metrics from the Go runtime, and the `process_*` metrics from the operating system. There are no metrics about the scrapes themselves.
