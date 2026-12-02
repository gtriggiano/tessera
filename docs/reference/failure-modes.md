---
description: "What tessera does when data is missing, an expression fails, it is overloaded or unreachable, and how to change it."
---

# Failure modes

**tessera** fails closed. A condition that it cannot evaluate counts against allowing, and missing data never turns a denial into an allow unless the configuration says so. This page lists each situation that tessera handles, what it does, and the key or rule that changes it.

To go from a symptom, such as every request denied, to its cause, start with [Troubleshooting](../guide/troubleshooting.md). [Failure behavior](../architecture/failure-behavior.md) explains the mechanisms behind these rows.

## Rules and conditions

| Situation | What tessera does | How to change it |
| --- | --- | --- |
| No rule decides the request | It applies [`policy.default_action`](./configuration.md#policy-default-action). | The key is required: every configuration states it. |
| The client address is not available | Every condition whose result depends on `client.ip`, `geo` or `asn` is indeterminate, `has(geo.location)` included: a `deny` rule denies, an `allow` rule does not match. [`tessera_rule_evaluation_errors_total`](./metrics.md#tessera-rule-evaluation-errors-total) counts it, with `cause="client_ip_missing"`, and [`evaluation_error`](./logs.md#evaluation-error) reports it. | A rule with `has(client.ip)` before them: see [Handle a missing client address](../guide/policy-rules.md#handle-a-missing-client-address). |
| A header that a condition reads is missing | The condition is indeterminate, as above. | Test the header first: `"x-api-key" in request.headers && …`. |
| An expression fails: a conversion, an overflow, a division by zero | The condition is indeterminate when its result depends on the failure. | Write the condition so that `&&` or `\|\|` decides first: see [Indeterminate conditions](./expressions.md#indeterminate-conditions). |
| An evaluation exceeds the cost limit | It stops, and the condition is indeterminate, also inside `\|\|` or `&&`. | Simplify the condition: see [Limits](./expressions.md#limits). |

## Sets

| Situation | What tessera does | How to change it |
| --- | --- | --- |
| A set file is missing, unreadable or invalid at startup, or has more entries than `max_entries` | tessera does not start: it is a configuration error, and `tessera serve` exits with status 2 before it opens a socket. [`tessera config validate`](./cli.md#tessera-config-validate) reports the same error. | Fix the file or the configuration: see [`sets`](./configuration.md#sets). |
| A set file disappears, or cannot be read, after tessera loaded it | tessera keeps the copy it loaded, and checks the file again every [`sets.<name>.refresh`](./configuration.md#sets-name-refresh). [`tessera_set_refreshes_total`](./metrics.md#tessera-set-refreshes-total) counts each check with `result="error"`, and [`set_load_failed`](./logs.md#set-load-failed) reports the failure once. | [`sets.<name>.max_staleness`](./configuration.md#sets-name-max-staleness) limits the age of the copy. |
| A set file changes to an invalid value or GeoJSON document, or to more entries than `max_entries` | tessera rejects the whole file and keeps the copy in use. `tessera_set_refreshes_total` counts each check with `result="rejected"`, and `set_load_failed` reports the failure once. | Fix the file: see [Update the file of a set](../guide/sets.md#update-the-file-of-a-set). |
| The last successful check of a set file is older than the set's `max_staleness` | The set is unavailable, and `contains` on it answers what [`sets.<name>.on_unavailable`](./configuration.md#sets-name-on-unavailable) says. With the default, `fail`, the condition is indeterminate, with the cause `set_unavailable`: a `deny` rule that depends on the set denies, an `allow` rule does not match. [`tessera_set_available`](./metrics.md#tessera-set-available) is `0`, and [`set_unavailable`](./logs.md#set-unavailable) reports it. The next successful check makes the set available again. | `on_unavailable: match` or `on_unavailable: no_match`: see [Choose what an unavailable set answers](../guide/sets.md#choose-what-an-unavailable-set-answers). |

## Databases

| Situation | What tessera does | How to change it |
| --- | --- | --- |
| A database is missing, unreadable, larger than 512 MiB or invalid at startup, or is a database of the other kind, such as an ASN file configured as `enrichment.geo`. A record of more than 16 subdivisions among those that tessera checks makes it invalid | tessera does not start: it is a configuration error, and `tessera serve` exits with status 2 before it opens a socket. `tessera config validate` reports the same error. | Fix the file or the configuration: see [`enrichment`](./configuration.md#enrichment). |
| A database disappears or cannot be read after tessera loaded it | tessera keeps the copy it loaded, and checks the file again every [`enrichment.geo.refresh`](./configuration.md#enrichment-geo-refresh) or [`enrichment.asn.refresh`](./configuration.md#enrichment-asn-refresh). [`tessera_enrichment_database_refreshes_total`](./metrics.md#tessera-enrichment-database-refreshes-total) counts each check with `result="error"`, and [`database_load_failed`](./logs.md#database-load-failed) reports the failure once. | Restore the file. [`tessera_enrichment_database_build_timestamp_seconds`](./metrics.md#tessera-enrichment-database-build-timestamp-seconds) tells the age of the copy in use. |
| A database is replaced with a file that is not a valid database, a database of the other kind, or a file larger than 512 MiB | tessera rejects the file and keeps the copy in use. `tessera_enrichment_database_refreshes_total` counts each check with `result="rejected"`, and `database_load_failed` reports the failure once. | Replace the file with a valid database, by renaming it over the file. |
| A database is replaced with a valid one | The next decisions read the new copy, without a restart; the decisions in progress finish with the copy they had. [`database_loaded`](./logs.md#database-loaded) reports it, and `tessera_enrichment_database_build_timestamp_seconds` has its build time. | — |
| The client address is not in a database | `geo.found` or `asn.found` is `false`, the strings are empty, `geo.subdivisions` is an empty list, `asn.number` is `0` and `geo.location` is absent: not an error. A comparison on the country, such as `geo.country.code == "IT"`, is `false`. | A rule on `!geo.found`: see [`geo`](./expressions.md#geo). |
| tessera cannot read the database record of the client address: the record is corrupt, its fields have other types than in the schema, or it has more than 16 subdivisions | Every condition whose result depends on `geo` or `asn` is indeterminate, with the cause `database_error`: a `deny` rule denies, an `allow` rule does not match. `tessera_rule_evaluation_errors_total` counts it, and `evaluation_error` reports it. | Replace the database. |
| A condition reads `geo.location` and the record has no location, or an item of `geo.subdivisions` beyond the end of the list | The condition is indeterminate, with the cause `expression`. | Test it first: `has(geo.location) && …`, `size(geo.subdivisions) > 1 && …`, or read the list with `exists`. |
| A condition looks `geo.location` up in an area set, and the record has no location | `contains` answers `false`, without an error: the address is in no area, whether the set is available or not. A `deny` rule on an area does not deny the address, as a rule on the country does not deny an address that the database does not have. | A rule on `!has(geo.location)`: see [Sets](./expressions.md#sets). |

## The certificate of the gRPC listener

| Situation | What tessera does | How to change it |
| --- | --- | --- |
| A file of [`server.tls`](./configuration.md#server-tls) is missing, unreadable, larger than 1 MiB or invalid at startup, or the key does not match the certificate | tessera does not start: it is a configuration error, and `tessera serve` exits with status 2 before it opens a socket. `tessera config validate` reports the same error. | Fix the file or the configuration: see [`server.tls.cert_file`](./configuration.md#server-tls-cert-file) and [`server.tls.key_file`](./configuration.md#server-tls-key-file). |
| The certificate has expired, or is not valid yet, at startup | tessera starts, with a configuration warning, and serves the certificate: Envoy refuses it, and its calls fail. [`config_warning`](./logs.md#config-warning) reports it. | Renew the certificate. [`tessera_tls_certificate_not_after_timestamp_seconds`](./metrics.md#tessera-tls-certificate-not-after-timestamp-seconds) tells when it expires. |
| A file of `server.tls` changes to invalid content, disappears or cannot be read after the startup | A new connection keeps the certificate, the key and the client certificate authorities in use, and tessera checks the files again at the next connection. [`certificate_load_failed`](./logs.md#certificate-load-failed) reports the failure once. | Fix the file, by renaming a new file over it. |
| The files of `server.tls` change to a valid certificate | The next connections get the new certificate, without a restart. The open connections keep theirs. [`certificate_loaded`](./logs.md#certificate-loaded) reports it, and `tessera_tls_certificate_not_after_timestamp_seconds` has its expiry, even when it has expired. | [`server.max_connection_age`](./configuration.md#server-max-connection-age) makes Envoy open new connections. |
| The volume of the files of `server.tls` is slow, or does not answer | A read of the files that lasts longer than 1 second fails the check: the connection gets the certificate in use, and `certificate_load_failed` reports `reading the file took too long` once. For the next second, new connections get the certificate in use without a check. A connection waits at most 1 second for a check in progress. tessera does not bound the description of a file, nor a read that the operating system does not return from: their handshakes wait, and count in [`server.max_connections`](./configuration.md#server-max-connections) until the volume answers. A handshake that ends after its 5 seconds fails. | Keep the files on a local volume, such as a Kubernetes Secret. |
| The certificate in use expires while tessera runs | tessera goes on serving it, and Envoy refuses the new connections. The open connections go on working until they close. | Replace the files with a new certificate. |
| A client fails its TLS handshake: no TLS, a version below `server.tls.min_version`, no valid client certificate, or a certificate of tessera that it refuses | tessera closes the connection. [`tessera_tls_handshake_errors_total`](./metrics.md#tessera-tls-handshake-errors-total) counts it; no log event reports it. Envoy fails the call as when tessera is unreachable. | See [Envoy cannot complete the TLS handshake](../guide/troubleshooting.md#envoy-cannot-complete-the-tls-handshake). |

## The user-agent header

| Situation | What tessera does | How to change it |
| --- | --- | --- |
| The `user-agent` header is missing or empty | The strings of [`ua`](./expressions.md#ua) are empty and its numbers `0`, `ua.browser.detected`, `ua.os.detected` and `ua.is_bot` are `false`, and `ua.device` is `unknown`: not an error. A condition such as `ua.is_bot` is `false`. | Test the header: `!("user-agent" in request.headers) \|\| request.headers["user-agent"] == ""`. |

## Upstream headers and decision fields

| Situation | What tessera does | How to change it |
| --- | --- | --- |
| An upstream header cannot be computed: its expression fails, or gives a value longer than 4096 bytes, with an ASCII control character other than the horizontal tab, or not valid UTF-8 | tessera removes the header, so that the client's value does not reach the upstream either, and the decision does not change. [`tessera_upstream_header_errors_total`](./metrics.md#tessera-upstream-header-errors-total) counts it with its cause; no log event reports it. | Write the expression so that it cannot fail, such as `has(geo.location) ? … : ""`, and check it with [`tessera eval`](./cli.md#upstream-headers). See [`upstream.headers`](./configuration.md#upstream-headers). |
| A decision field cannot be computed: its expression fails | The field is empty in the [`decision`](./logs.md#decision) event, and nothing counts or reports it. The decision does not change. | Write the expression so that it cannot fail, such as `"x-tag" in request.headers ? request.headers["x-tag"] : ""`. See [`log.decision_fields`](./configuration.md#log-decision-fields). |

## Custom metrics

| Situation | What tessera does | How to change it |
| --- | --- | --- |
| A label of a custom metric cannot be computed: its expression fails or gives a string that is not valid UTF-8 | The label has the value `-`, and the metric counts the decision. [`tessera_custom_metric_errors_total`](./metrics.md#tessera-custom-metric-errors-total) counts the failure, with `expression="labels.<label>"` and its cause; no log event reports it. The decision does not change. | Write the expression so that it cannot fail, such as `geo.found ? geo.country.code : "unknown"`, and check it with [`tessera eval`](./cli.md#custom-metrics), which names each label that failed with its cause. See [`metrics.custom.<name>.labels`](./configuration.md#metrics-custom-name-labels). |
| A label of a custom metric gives an empty string | The label has the value `-`, as for a failure, and the metric counts the decision; nothing counts the empty string as an error, and `tessera eval` does not list the label among those that failed. | Give the empty case a value of its own, such as `geo.found ? geo.country.code : "unknown"`. |
| The `when` of a custom metric cannot be evaluated | The metric does not count the decision. `tessera_custom_metric_errors_total` counts the failure, with `expression="when"` and its cause; no log event reports it. The decision does not change. | Write the condition so that `&&` or `\|\|` decides first. See [`metrics.custom.<name>.when`](./configuration.md#metrics-custom-name-when). |
| A custom metric has its `max_series` series, and a decision has a new combination of label values | The metric does not count the decision; its existing series go on counting. [`tessera_custom_metric_overflow_total`](./metrics.md#tessera-custom-metric-overflow-total) counts it, and [`custom_metric_overflow`](./logs.md#custom-metric-overflow) reports it. | Labels with fewer values, or a higher [`max_series`](./configuration.md#metrics-custom-name-max-series): see [Keep the series few](../guide/custom-metrics.md#keep-the-series-few). |
| The custom metrics queue is full, as when the processors are saturated | The decision is dropped from the custom metrics: none of them counts it. The response to Envoy does not wait. [`tessera_custom_metric_dropped_total`](./metrics.md#tessera-custom-metric-dropped-total) counts it, and [`custom_metrics_dropped`](./logs.md#custom-metrics-dropped) reports it. | Fewer metrics or labels, or more processors. See [When tessera counts](./metrics.md#when-tessera-counts). |

## Failures inside tessera

| Situation | What tessera does | How to change it |
| --- | --- | --- |
| tessera fails while it evaluates a condition, an upstream header, a decision field or a custom metric expression | It recovers, and goes on deciding: the condition is indeterminate, the header removed, the field empty, the decision left out of the metric or the label `-`. The event [`panic_recovered`](./logs.md#panic-recovered) reports it with its stack. | — |
| tessera fails elsewhere while it handles a call | It recovers, and the call ends with the gRPC status `INTERNAL`, without a decision: Envoy handles it as a call that failed. [`panic_recovered`](./logs.md#panic-recovered) reports it, with an empty `rule`. | Set `failure_mode_allow` to `false`, so that Envoy denies the request: see [Deny when tessera does not answer](../guide/connect-envoy.md#deny-when-tessera-does-not-answer). |
| tessera fails elsewhere while it counts a decision in the custom metrics | It recovers, and the custom metrics that had not counted the decision yet do not count it. The decision, already answered, does not change. [`panic_recovered`](./logs.md#panic-recovered) reports it, with an empty `rule`. | — |
| tessera fails while it reads a set file, at startup or after a change | It recovers, and rejects the file as invalid content, with the problem `the content cannot be parsed`. At startup, it does not start; after a change, it keeps the copy in use. | — |

## Modes, overload and Envoy

| Situation | What tessera does | How to change it |
| --- | --- | --- |
| A rule is in audit mode | The rule never decides; an indeterminate condition does not deny. | [`policy.rules[].mode`](./configuration.md#policy-rules-mode). |
| The policy is in audit mode | Every request is allowed; a denial that is not enforced has `enforced=false` in its [`decision`](./logs.md#decision) event and in [`tessera_decisions_total`](./metrics.md#tessera-decisions-total). | [`policy.mode`](./configuration.md#policy-mode). |
| Standard output is slow or blocked | Decisions never wait for it: a `decision` event that does not fit its queue is dropped and counted. | See [The queue of decision events](./logs.md#the-queue-of-decision-events). |
| Too many concurrent calls on a connection from Envoy | The calls beyond the limit are refused. | [`server.max_concurrent_streams`](./configuration.md#server-max-concurrent-streams). |
| Too many connections from Envoy | The connections beyond the limit are closed at once. | [`server.max_connections`](./configuration.md#server-max-connections). |
| tessera is unreachable, too slow, or answers with an error | Envoy decides, as its `failure_mode_allow` says. | Set it to `false`: see [Deny when tessera does not answer](../guide/connect-envoy.md#deny-when-tessera-does-not-answer). |
