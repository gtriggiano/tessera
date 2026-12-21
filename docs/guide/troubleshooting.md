---
description: "Find the cause of a tessera problem from its symptom: how to confirm it with a command, a log event or a metric, and how to fix it."
---

# Troubleshooting

Find the cause of a problem from its symptom. Each section gives the likely causes, how to confirm which one applies, and how to fix it.

| Symptom | Section |
| --- | --- |
| tessera does not start | [Exit status 2](#tessera-exits-with-status-2-at-startup) · [`startup_failed`, exit status 1](#startup-failed-exit-status-1) |
| Requests are denied that should not be | [Every request is denied](#every-request-is-denied) · [The TLS handshake fails](#envoy-cannot-complete-the-tls-handshake) · [`reason=error`](#requests-are-denied-with-reason-error) · [A rule on the client address never matches](#a-rule-on-the-client-address-never-matches) · [`geo` is empty](#geo-is-empty-for-a-client) |
| Requests are allowed that should not be | [A request is allowed that should be denied](#a-request-is-allowed-that-should-be-denied) |
| Data that does not update | [A set keeps its old content](#a-set-keeps-its-old-content) · [Envoy gets the old certificate](#envoy-gets-the-old-certificate) |
| Something is missing | [No `decision` event for an allowed request](#no-decision-event-for-an-allowed-request) · [An upstream header is missing](#an-upstream-header-is-missing) |
| Probes | [`/readyz` answers 503](#readyz-answers-503) |

## Where to look

- **`tessera eval`** decides a request that you describe, without Envoy, and shows the result of each rule ([CLI reference](../reference/cli.md#tessera-eval)).
- **The [`decision`](../reference/logs.md#decision) event** records how tessera decided a request: the rule, the reason, and the client address it used. By default, only the denials have one.
- **The metrics** on the admin listener count the decisions, the conditions that failed, and the checks of the files ([Monitor with Prometheus](./monitoring.md)).
- **Standard error** carries the one-line reason when a command fails: `tessera: <message>`.

## tessera exits with status 2 at startup

**Likely cause.** The configuration is invalid, or a set file, a database or a file of [`server.tls`](../reference/configuration.md#server-tls) cannot be loaded. Nothing started.

**Confirm.** Run `tessera config validate` with the same file, in the same place. The message names the key and its position in the file, never its value:

```sh
tessera config validate --config config.yaml
```

```text
tessera: policy.default_action (line 3, column 19): expected allow or deny
```

| Message | Usual cause |
| --- | --- |
| `configuration file: not found` | A wrong path in `--config` or `TESSERA_CONFIG`. In the container image, no file is mounted at `/etc/tessera/config.yaml`. |
| `configuration file: permission denied` | The user that runs tessera cannot read the file: `65532` in the image. |
| `<key>: unknown key` | A misspelled key. |
| `<key>: expected a duration with units, such as 5s` | A duration without units, such as `refresh: 30`. |
| `<key>: environment variable <NAME> is not set` | A `${NAME}` substitution whose variable is not set. |
| `policy.rules[<n>].when: <problem>` | A condition that does not compile, such as `undeclared reference to 'startswith' (did you mean 'startsWith'?)`. |
| `<key>: the file does not exist` | A set file or a database that is missing. A relative path is relative to the directory of the configuration file. |
| `<key>: the file cannot be opened: permission denied` | A set file, a database or a file of `server.tls` that the user of tessera cannot read. |
| `server.tls.key_file: the private key does not match the certificate` | The key of another certificate, such as the old key next to a renewed certificate. |
| `<key>: the file has no PEM certificate` | A file of `server.tls` swapped with another, such as the key in `cert_file`. |

**Fix.** Correct the file and run `tessera config validate` again until it prints `configuration valid`. Do not let your supervisor restart tessera in a loop on status 2: the same file fails the same way. [Error messages](../reference/configuration.md#error-messages) describes their form.

## `startup_failed`, exit status 1

**Likely cause.** The configuration is valid, but a listener could not open. The event names the listener and the reason:

```text
ts=2026-11-30T15:48:03.990Z level=error msg=startup_failed listener=grpc address=:9001 error="address already in use"
```

**Confirm.** Find the process that holds the port, such as another tessera. A Unix socket fails the same way when a file already exists at its path.

**Fix.** Stop the other process, or give [`server.listen`](../reference/configuration.md#server-listen) or [`admin.listen`](../reference/configuration.md#admin-listen) another address. [`startup_failed`](../reference/logs.md#startup-failed) lists every reason.

## Every request is denied

**Likely causes.**

- Envoy gets no decision, and `failure_mode_allow: false` makes it deny. Envoy answers with the status of `status_on_error`: 403 by default, 503 in the example of [Connect Envoy](./connect-envoy.md#a-complete-example). tessera is not running, Envoy cannot reach it, the Envoy cluster does not use HTTP/2, or the TLS handshake fails ([Envoy cannot complete the TLS handshake](#envoy-cannot-complete-the-tls-handshake)). tessera writes no `decision` event for these requests.
- tessera decides them, and no rule allows them: the default action, `deny`, decides, with 403 by default. Each has a `decision` event with `rule=default`.

**Confirm.** Read the `decision` events of a denied request. A denial by the default action looks like this:

```text
ts=2026-11-30T15:34:48.671Z level=warn msg=decision request_id=fc90ffec-c762-401a-9a1a-abebaff534ce host=www.example.com method=POST path=/ client_ip=2001:db8::1 action=deny enforced=true rule=default reason=default duration_ms=0.079
```

When there is no event, check that tessera is ready on its admin listener, with `curl http://127.0.0.1:9090/readyz`. Then check the Envoy cluster against [Add the cluster](./connect-envoy.md#add-the-cluster): without `http2_protocol_options`, every call fails, and tessera logs nothing.

**Fix.** For a failed call, start tessera, or fix the address and the protocol of the cluster. Set `status_on_error` to another status, such as 503, to tell these failures from denials ([Deny when tessera does not answer](./connect-envoy.md#deny-when-tessera-does-not-answer)). For the default action, add a rule that allows the requests, and try it with `tessera eval` first ([Write policy rules](./policy-rules.md)).

## A request is allowed that should be denied

**Likely causes.**

- The policy is in audit mode: tessera allows every request, and records the denials with `enforced=false`. [`tessera_policy_audit_mode`](../reference/metrics.md#tessera-policy-audit-mode) is `1`.
- The rule that should deny has `mode: audit`, or a rule above it allows the request first.
- Envoy got no decision, and `failure_mode_allow: true` let the request through. tessera has no `decision` event for it.
- Envoy has `shadow_mode: true`, and sends on every request, those that tessera denies included. The `decision` event of such a request says `action=deny enforced=true`.
- Envoy leaves out a header that the rule reads, with `allowed_headers` or `disallowed_headers`. A `deny` rule on `ua.is_bot`, or one that tests with `in` that the header is present, then does not match ([Send every header to tessera](./connect-envoy.md#send-every-header-to-tessera)).
- The path that tessera decided is not the path that the upstream served ([Normalize the path](./connect-envoy.md#normalize-the-path)).

**Confirm.** Describe the request to `tessera eval`: it shows the rule that decides. Here, the policy of the [Quickstart](./quickstart.md#write-a-policy) has `policy.mode: audit`, and the decision says that the denial is not enforced:

```sh
tessera eval --config config.yaml --ip 192.0.2.10 --host www.example.com --path /admin/users
```

```text
client.ip     192.0.2.10
request.path  "/admin/users"
ua.bot.name   ""
ua.is_bot     false

ai-crawlers  false         AI crawlers stay out of the site.
admin        true -> deny  The admin pages, from the office only.

decision: deny (rule admin, reason rule), not enforced: policy.mode is audit
response: status 404
```

A rule with `mode: audit` shows `true (audit)` instead, and the next rules decide.

When `tessera eval` denies the request with the headers of the client, given with `--header`, check the headers that Envoy sends tessera: `allowed_headers` and `disallowed_headers` in its `ext_authz` filter.

When the `decision` event says `enforced=true` and the request reached the upstream, read the statistics of the `ext_authz` filter on the admin interface of Envoy:

```sh
curl -s http://127.0.0.1:9901/stats | grep 'ext_authz.shadow'
```

```text
http.front.ext_authz.shadow_denied: 1
http.front.ext_authz.shadow_error: 0
```

`shadow_denied` counts the denials that Envoy did not apply, and `shadow_error` the calls without a decision that it let through. `front` is the `stat_prefix` of the HTTP connection manager. Without `shadow_mode`, both stay at `0`.

**Fix.** Set `policy.mode: enforce`, remove `mode: audit` from the rule, or move the `deny` rule above the `allow` rule ([Order the rules](./policy-rules.md#order-the-rules)). In Envoy, set `failure_mode_allow: false` ([Deny when tessera does not answer](./connect-envoy.md#deny-when-tessera-does-not-answer)), remove `shadow_mode` ([Keep shadow mode off](./connect-envoy.md#keep-shadow-mode-off)), and let the filter send every header that your rules read ([Send every header to tessera](./connect-envoy.md#send-every-header-to-tessera)).

## Envoy cannot complete the TLS handshake

**Likely causes.** With [`server.tls`](../reference/configuration.md#server-tls), Envoy answers every request with the status of `status_on_error`, and tessera writes no `decision` event. [`tessera_tls_handshake_errors_total`](../reference/metrics.md#tessera-tls-handshake-errors-total) grows. The handshake fails when:

- Envoy offers TLS 1.2 at most, its default, and [`server.tls.min_version`](../reference/configuration.md#server-tls-min-version) is `"1.3"`;
- Envoy presents no client certificate, or one that the authorities of [`server.tls.client_ca_file`](../reference/configuration.md#server-tls-client-ca-file) do not verify;
- Envoy does not trust the certificate of tessera: `trusted_ca` does not hold its authority, or `match_typed_subject_alt_names` names another host, or the certificate has expired;
- the Envoy cluster has no TLS transport socket, and speaks to tessera without TLS.

**Confirm.** Compare the counter of tessera with the TLS statistics of the cluster on the admin interface of Envoy, such as `http://127.0.0.1:9901/stats`. Each row below comes from one request through Envoy:

```sh
curl -s http://127.0.0.1:9090/metrics | grep '^tessera_tls_handshake_errors_total'
curl -s http://127.0.0.1:9901/stats | grep -E '^cluster\.tessera\.(ssl\.(connection_error|fail_verify_error|fail_verify_san)|upstream_cx_destroy_remote_with_active_rq):'
```

| Cause | Statistics of Envoy that grow |
| --- | --- |
| Envoy offers TLS 1.2 at most, and `min_version` is `"1.3"` | `ssl.connection_error`, `upstream_cx_connect_fail` |
| No client certificate, or one that tessera does not verify | `ssl.connection_error`, `upstream_cx_destroy_remote_with_active_rq` |
| The authority of tessera is not in `trusted_ca` | `ssl.fail_verify_error` |
| The name of tessera is not in `match_typed_subject_alt_names` | `ssl.fail_verify_san` |
| No TLS transport socket | `upstream_cx_destroy_remote_with_active_rq`, without `ssl.*` statistics |

With TLS 1.2 at most against `min_version: "1.3"`, for example:

```text
tessera_tls_handshake_errors_total 1
cluster.tessera.ssl.connection_error: 1
cluster.tessera.ssl.fail_verify_error: 0
cluster.tessera.ssl.fail_verify_san: 0
cluster.tessera.upstream_cx_destroy_remote_with_active_rq: 0
```

Check the expiry of the certificate of tessera with `tessera_tls_certificate_not_after_timestamp_seconds`, or with `openssl x509 -in tls.crt -noout -enddate`.

**Fix.** Configure the cluster as [Encrypt the connection with TLS](./connect-envoy.md#encrypt-the-connection-with-tls) shows. It needs `tls_params` with TLS 1.3 when `min_version` is `"1.3"`, the client certificate in `tls_certificates`, the authority of tessera in `trusted_ca`, and its name in `match_typed_subject_alt_names`. A client that sends nothing, such as a TCP health check, does not count as a failed handshake.

## Envoy gets the old certificate

**Likely causes.**

- Envoy keeps its connections open, and a connection keeps the certificate of its handshake. tessera reads new files only in the handshake of a new connection.
- The new files are invalid, or the key does not match the certificate. A file read while it is written can have an incomplete PEM block. tessera keeps the certificate in use, and reports the problem once:

  ```text
  ts=2026-11-22T10:20:00.125Z level=warn msg=certificate_load_failed key=server.tls.key_file error="the private key does not match the certificate"
  ```

- The container mounts the files alone, or with a Kubernetes `subPath`: the new files never reach the container.

**Confirm.** A [`certificate_loaded`](../reference/logs.md#certificate-loaded) event, with the new expiry, follows the first new connection after valid new files. [`tessera_tls_certificate_not_after_timestamp_seconds`](../reference/metrics.md#tessera-tls-certificate-not-after-timestamp-seconds) has the same time.

**Fix.** Set [`server.max_connection_age`](../reference/configuration.md#server-max-connection-age), so that Envoy opens new connections. Correct the files, and replace them by renaming new files over them. Mount the whole directory or Secret ([Rotate the certificate](./deployment.md#rotate-the-certificate)).

## Requests are denied with `reason=error`

**Likely cause.** The condition of a `deny` rule could not be evaluated, so the rule denied. The `error` field gives the cause:

```text
ts=2026-12-01T14:34:03.753Z level=warn msg=evaluation_error rule=admin cause=client_ip_missing count=1
ts=2026-12-01T14:34:03.744Z level=warn msg=decision request_id=d6b63fd4-1f92-40c6-8ca3-daaf36c1b0a1 host=www.example.com method=GET path=/admin/users client_ip="" action=deny enforced=true rule=admin reason=error error=client_ip_missing duration_ms=1.61
```

An `allow` rule whose condition fails does not match either, and the [`evaluation_error`](../reference/logs.md#evaluation-error) event reports it too.

**Confirm.** Describe the same request to `tessera eval`, here with the policy of the [Quickstart](./quickstart.md#write-a-policy). Without `--ip`, the request has no client address:

```sh
tessera eval --config config.yaml --host www.example.com --path /admin/users
```

```text
client.ip     missing
request.path  "/admin/users"
ua.bot.name   ""
ua.is_bot     false

ai-crawlers  false                                     AI crawlers stay out of the site.
admin        indeterminate: client_ip_missing -> deny  The admin pages, from the office only.

decision: deny (rule admin, reason error: client_ip_missing)
response: status 404
```

**Fix.** It depends on the cause ([Indeterminate conditions](../reference/expressions.md#indeterminate-conditions)):

- `client_ip_missing`: the source of the client address gave none. Check [`client_ip`](./client-address.md), or allow the requests without an address first ([Handle a missing client address](./policy-rules.md#handle-a-missing-client-address)). With a header as the source, check that Envoy sends it to tessera ([Send every header to tessera](./connect-envoy.md#send-every-header-to-tessera)).
- `expression`: the condition failed, for example on a header that the request does not have. Test that the header is there first: `"x-api-key" in request.headers && …`. When the client sends the header, check that Envoy does not leave it out ([Send every header to tessera](./connect-envoy.md#send-every-header-to-tessera)).
- `set_unavailable`: a set file has failed its checks for longer than its `max_staleness` ([A set keeps its old content](#a-set-keeps-its-old-content)).
- `database_error`: tessera could not read the record of the address in a database. Replace the database file with a valid one.

## A rule on the client address never matches

**Likely cause.** tessera reads the client address from the connection to Envoy, which is a proxy, a load balancer or a container network gateway. The `client_ip` field of the `decision` event shows the address that tessera used:

```text
ts=2026-11-30T15:58:15.404Z level=warn msg=decision request_id=fc94f3ac-ebfd-40d8-9004-6db4c94d0871 host=www.example.com method=GET path=/admin/users client_ip=172.22.0.1 action=deny enforced=true rule=admin reason=rule duration_ms=0.035
```

**Confirm.** Compare `client_ip` with the address of the client that sent the request. Here, `172.22.0.1` is the gateway of a Docker network.

**Fix.** Tell tessera where the client address is, with [`client_ip.from`](../reference/configuration.md#client-ip-from) and, behind proxies that append to `X-Forwarded-For`, [`client_ip.trusted_hops`](../reference/configuration.md#client-ip-trusted-hops). [Set the client address](./client-address.md) shows the setting for each topology.

## `geo` is empty for a client

**Likely cause.** The database has no record for the address, as for a private address. Then `geo.found` is `false`, and `geo.country.code` is an empty string. A request without a client address is a different case: reading `geo` fails, and the condition is indeterminate ([Requests are denied with `reason=error`](#requests-are-denied-with-reason-error)).

**Confirm.** Ask `tessera eval` about the address, with the configuration and the databases that tessera uses. Here, with the [enrichments example](../reference/examples.md#enrichments) and its example databases:

```sh
tessera eval --config enrichment.yaml --ip 203.0.113.200
```

```text
asn.number         0
geo.country.code   ""
geo.country.in_eu  false
geo.found          false
geo.location       missing
geo.location.lat   missing
geo.location.lon   missing
geo.subdivisions   []

hosting-networks   false         Networks of hosting providers.
unknown-addresses  true (audit)  Addresses that the database does not locate.
lazio              false         The region of the office, Lazio in Italy.
european-union     false
rome-office        false         The surroundings of the office in Rome, outside the European Union too.

decision: deny (rule default, reason default)
response: status 403
```

**Fix.** When the address is that of a proxy, set the client address as in [A rule on the client address never matches](#a-rule-on-the-client-address-never-matches). Otherwise, write rules that expect addresses without a record: test `geo.found`, and decide what such an address gets ([Use the enrichments](./enrichments.md#use-the-enrichments)).

## A set keeps its old content

**Likely causes.**

- The new content is invalid. tessera keeps the copy in use, and reports the problem once:

  ```text
  ts=2026-11-30T15:36:12.979Z level=warn msg=set_load_failed set=blocked set_type=cidr set_source=file error="line 2 of the file: expected an IP address or a network, such as 192.0.2.0/24 or 2001:db8::/32"
  ```

- The container mounts the file alone, as a single-file bind mount, or with a Kubernetes `subPath`. A new file renamed over it on the host never reaches the container. tessera keeps reading the old file, or fails to open it:

  ```text
  ts=2026-11-30T15:41:14.913Z level=warn msg=set_load_failed set=blocked set_type=cidr set_source=file error="the file cannot be opened"
  ```

- The next check has not come yet: tessera checks the file every [`sets.<name>.refresh`](../reference/configuration.md#sets-name-refresh), `10s` by default.

**Confirm.** A `set_loaded` event, with the number of entries, follows each new content that tessera uses. [`tessera_set_refreshes_total`](../reference/metrics.md#tessera-set-refreshes-total) counts the failed checks with `result="rejected"` or `result="error"`.

**Fix.** Correct the content, and replace the file by renaming a new file over it ([Update the file of a set](./sets.md#update-the-file-of-a-set)). Mount the directory that holds the file, not the file alone, and a whole ConfigMap rather than a `subPath` ([Read a set from a Kubernetes ConfigMap](./sets.md#read-a-set-from-a-kubernetes-configmap)).

## No `decision` event for an allowed request

**Likely cause.** [`log.decisions`](../reference/configuration.md#log-decisions) is `deny` by default: tessera writes an event for each denial, and for an allowed request only when a `deny` rule in audit mode matched it. [`log.level: warn`](../reference/configuration.md#log-level) also leaves out every allowed request, whose event has the level `info`.

**Confirm.** [`tessera_decisions_total`](../reference/metrics.md#tessera-decisions-total) counts the allowed requests even without their events.

**Fix.** Set `log.decisions: all`, with `log.level: info`. Every decision then writes a line: check that your log pipeline can take the volume.

## An upstream header is missing

**Likely causes.**

- Its expression gave an empty string, which removes the header on purpose.
- Its expression failed, or gave a value that cannot be sent: tessera removed the header, and counted it in [`tessera_upstream_header_errors_total`](../reference/metrics.md#tessera-upstream-header-errors-total).
- Its expression reads a request header that Envoy leaves out of the call to tessera ([Send every header to tessera](./connect-envoy.md#send-every-header-to-tessera)).
- The request was denied: tessera sets upstream headers only on the requests that Envoy sends on.

**Confirm.** `tessera eval` shows the value of each header, or `removed`. Here, with the [upstream headers example](../reference/examples.md#upstream-headers-and-decision-fields):

```sh
tessera eval --config upstream.yaml --ip 203.0.113.200
```

```text
asn.number  0

hosting-networks  false  Networks of hosting providers.

decision: allow (rule default, reason default)

x-client-asn      removed
x-client-city     removed
x-client-country  removed
```

Here, the database has no record for the address, and each expression gives an empty string.

**Fix.** Change the expression to give a value in that case, if the upstream needs one ([Send headers to the upstream](./responses-and-logs.md#send-headers-to-the-upstream)).

## `/readyz` answers 503

**Likely cause.** A shutdown has started: it is the only condition that makes tessera not ready ([`/readyz`](../reference/admin-endpoints.md#readyz)).

```text
not ready: shutting down
```

**Confirm.** The logs show `shutdown_started` and `not_ready`, with the reason: `signal`, or `listener_failed` when a listener stopped.

**Fix.** Nothing, for a shutdown that you started: the instance stops once its calls finish. For a `listener_failed`, read the event before it, and restart the instance ([Shut down without cutting requests](./deployment.md#shut-down-without-cutting-requests)).

## Related pages

- [Failure modes](../reference/failure-modes.md): what tessera does when each part fails.
- [Log reference](../reference/logs.md): every event and field.
- [Monitor with Prometheus](./monitoring.md): the alerts that warn before these symptoms.
