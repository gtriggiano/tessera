---
description: "The gRPC listener of tessera serve: the external authorization and health services, the responses to Envoy, the limits, and what Envoy needs."
---

# gRPC API reference

`tessera serve` answers Envoy on the gRPC listener, at [`server.listen`](./configuration.md#server-listen): Envoy's external authorization service, version 3, and the gRPC health service. This page lists the services, the responses that **tessera** gives Envoy, the limits of the listener, and what tessera expects of Envoy. The responses to Envoy are part of the [public interface](./versioning.md#public-interface).

## The listener

- `server.listen` is a TCP address, `:9001` by default, or a Unix socket.
- Without [`server.tls`](./configuration.md#server-tls), the listener speaks gRPC over cleartext HTTP/2. It has no authentication then: let only Envoy reach it, through a private network or a Unix socket.
- With `server.tls`, the listener speaks gRPC over TLS only, with the ALPN protocol `h2`, from the version of [`server.tls.min_version`](./configuration.md#server-tls-min-version), TLS 1.2 by default. With [`server.tls.client_ca_file`](./configuration.md#server-tls-client-ca-file), it requires a client certificate that one of the authorities of that file signs.
- tessera checks the files of `server.tls` in the handshake of each new connection, and reads them again when one changed: each new connection gets the certificate in use. A connection keeps the certificate of its handshake while it stays open: [`server.max_connection_age`](./configuration.md#server-max-connection-age) makes Envoy open new ones. [`server.tls`](./configuration.md#server-tls) describes the checks, with their bounds.
- A Unix socket is created when tessera starts, with the permissions that the umask of the process allows, and removed when it stops. A file that already exists at its path stops the startup (see [`startup_failed`](./logs.md#startup-failed)).
- The listener offers no server reflection.

## Services

| Service | Methods |
| --- | --- |
| [`envoy.service.auth.v3.Authorization`](#authorization-service) | `Check` |
| [`grpc.health.v1.Health`](#health-service) | `Check`, `Watch`, `List` |

### Authorization service

`envoy.service.auth.v3.Authorization/Check` decides an HTTP request that Envoy describes, with the rules of [`policy`](./configuration.md#policy) (see [Write policy rules](../guide/policy-rules.md)).

The call succeeds, with gRPC status `OK`, for both decisions: the decision is in the `status` field of the `CheckResponse`.

| Decision | `CheckResponse` | What Envoy does |
| --- | --- | --- |
| Allow | `status.code` is `OK` (0). `ok_response` has the [upstream headers](./configuration.md#upstream-headers): in `headers`, those with a value, and in `headers_to_remove`, the names of the others. Without upstream headers, `ok_response` is empty. | Sends the request on, with the headers of `headers` set and those of `headers_to_remove` removed. |
| Deny | `status.code` is `PERMISSION_DENIED` (7). `denied_response` has the status, the body and the headers of the response of the rule that denied the request, or of [`policy.deny_response`](./configuration.md#policy-deny-response): `403`, without a body and without headers, by default. | Answers the client with that status, body and headers. |
| Deny, with [`policy.mode: audit`](./configuration.md#policy-mode) | As for Allow, with the upstream headers too. | As for Allow. |

The response carries nothing else: no message in the status, no dynamic metadata. tessera sends each header of `ok_response` and of a denial with `append` set to `false` and `append_action` set to `OVERWRITE_IF_EXISTS_OR_ADD`. Envoy then replaces a header of the same name, or adds the header, instead of adding a second one, so the value that the client sent for an upstream header does not reach the upstream. Envoy, up to at least version 1.40, reads `append` for these headers, and reads `append_action` only for `response_headers_to_add`, which tessera does not use. Both fields say the same: replace the header of the same name, or add it.

An upstream header goes to `headers_to_remove` when its expression gives an empty string, fails, or gives a value that cannot be sent: longer than 4096 bytes, with an ASCII control character other than the horizontal tab, or not valid UTF-8. The decision does not change. tessera lists the headers in the order of their names. With the configuration of the example of [`upstream.headers`](./configuration.md#upstream-headers), the `ok_response` of an allowed request from an address that the databases locate in Italy, then from an address that they do not have, in the text format of Protocol Buffers:

```text
ok_response { headers { header { key: "x-client-asn" value: "64496" } append { value: false } append_action: OVERWRITE_IF_EXISTS_OR_ADD } headers { header { key: "x-client-country" value: "IT" } append { value: false } append_action: OVERWRITE_IF_EXISTS_OR_ADD } }
ok_response { headers_to_remove: "x-client-asn" headers_to_remove: "x-client-country" }
```

When tessera fails while it handles a call, it recovers (see [Failure modes](./failure-modes.md)), and the call ends without a decision, with the gRPC status `INTERNAL` and the message `internal error`. Envoy handles it as any call that fails (see [What Envoy needs](#what-envoy-needs)). A failure while tessera evaluates a condition or an upstream header is different: the condition is indeterminate, or the header removed.

Envoy adds to a denial:

- `content-type: text/plain` when the body is not empty and the headers have no `content-type`, and the `content-length` of the body;
- its own `date` header, and by default its own `server` header;
- for a status that its list of statuses does not name, such as `451`, the status as it is, with the reason phrase `Unknown` in HTTP/1.1.

tessera sends the header names in lowercase, those of the upstream headers too.

### Health service

`grpc.health.v1.Health` reports whether tessera is ready, as [`/readyz`](./admin-endpoints.md#readyz) does, for two service names: the empty name and `envoy.service.auth.v3.Authorization`.

| Status | When |
| --- | --- |
| `SERVING` | From the startup, once both listeners are open. |
| `NOT_SERVING` | From the start of a shutdown (see [Signals of `serve`](./cli.md#signals-of-serve)). |

- `Check` answers the status of either name, and `NOT_FOUND` for any other name.
- `Watch` sends the status of the name, then each change. For another name it sends `SERVICE_UNKNOWN`. tessera ends every `Watch` call when its gRPC listener closes during a shutdown.
- `List` answers both names with their status.

## Limits

| Limit | Value |
| --- | --- |
| Open connections | [`server.max_connections`](./configuration.md#server-max-connections), `1024` by default |
| Concurrent calls on one connection | [`server.max_concurrent_streams`](./configuration.md#server-max-concurrent-streams), `1024` by default |
| Size of a request message | 256 KiB, fixed |
| Age of a connection | [`server.max_connection_age`](./configuration.md#server-max-connection-age), no limit by default |
| Handshakes of a new connection, TLS and HTTP/2 | 5 s, fixed |

- **Open connections.** The count includes the connections still in their handshake. A connection beyond the limit is closed as soon as tessera accepts it, before any HTTP/2 exchange, and counts in [`tessera_grpc_connections_refused_total`](./metrics.md#tessera-grpc-connections-refused-total). tessera refuses it rather than letting it wait. A connection left in the operating system's backlog would look connected to Envoy, so Envoy's connect timeout would not apply, and its calls would wait until the filter timeout. Envoy sees the connection close at once, and fails the call as described in [What Envoy needs](#what-envoy-needs).
- **Concurrent calls.** tessera announces the limit to each client when the connection opens, and a client that keeps to it, as Envoy does, starts no more calls than that on one connection. A call beyond the limit is refused with the HTTP/2 error `REFUSED_STREAM`.
- **Message size.** A `CheckRequest` larger than 256 KiB fails with the gRPC status `RESOURCE_EXHAUSTED`, without a decision. Envoy then applies its own behavior for a failed call.
- **Connection age.** At that age, with a random variation of up to 10%, tessera asks the client to close the connection, and lets the calls in progress on it finish.
- **Handshake.** A connection whose client has not completed its handshakes 5 s after it opened is closed: the TLS handshake with [`server.tls`](./configuration.md#server-tls), then the HTTP/2 one. A TLS handshake that fails counts in [`tessera_tls_handshake_errors_total`](./metrics.md#tessera-tls-handshake-errors-total).
- **During a shutdown.** When the gRPC listener closes, the connections whose client has sent nothing are closed at once; a connection still in its handshake is closed at the end of its 5 s, or when [`server.shutdown_timeout`](./configuration.md#server-shutdown-timeout) passes, whichever comes first.

## What Envoy needs

tessera expects these settings of Envoy. [Connect Envoy](../guide/connect-envoy.md) shows the configuration.

- **The filter.** Envoy's `ext_authz` HTTP filter calls tessera over gRPC, with `transport_api_version: V3` ([Add the filter](../guide/connect-envoy.md#add-the-filter)).
- **The cluster.** The Envoy cluster for tessera uses HTTP/2, which gRPC requires ([Add the cluster](../guide/connect-envoy.md#add-the-cluster)).
- **TLS.** With [`server.tls`](./configuration.md#server-tls), the cluster has a TLS transport socket. Envoy offers TLS 1.2 at most by default, which the default `server.tls.min_version` accepts; with `server.tls.min_version: "1.3"`, the cluster must offer TLS 1.3. With `server.tls.client_ca_file`, it presents a client certificate ([Encrypt the connection with TLS](../guide/connect-envoy.md#encrypt-the-connection-with-tls)).
- **A failed call.** With `failure_mode_allow: false`, Envoy denies a request that it gets no decision for: when tessera is unreachable, too slow, or ends the call with an error. It answers with the status of `status_on_error`, 403 Forbidden by default. With `true`, Envoy allows such a request ([Deny when tessera does not answer](../guide/connect-envoy.md#deny-when-tessera-does-not-answer)).
- **No shadow mode.** `shadow_mode` stays unset or `false`. With `true`, Envoy sends on every request, those that tessera denies and those it gets no decision for, whatever `failure_mode_allow` says ([Keep shadow mode off](../guide/connect-envoy.md#keep-shadow-mode-off)).
- **Every header.** `allowed_headers` and `disallowed_headers` stay unset. A header that they leave out never reaches tessera, which decides as if the client had not sent it ([Send every header to tessera](../guide/connect-envoy.md#send-every-header-to-tessera)).
- **No request body.** tessera does not read the body: leave `with_request_body` unset, so that a large body cannot exceed the [message size limit](#limits) ([Leave the request body out](../guide/connect-envoy.md#leave-the-request-body-out)).
- **Health checks.** gRPC health checks from Envoy or from an orchestrator use the empty service name or `envoy.service.auth.v3.Authorization` ([Health service](#health-service)).
- **The client address.** tessera reads it from the address of the connection to Envoy, unless [`client_ip`](./configuration.md#client-ip) declares another source ([Set the client address](../guide/client-address.md)).
- **The path.** tessera receives the path as Envoy sends it, and does not decode or normalize it. Let Envoy normalize it ([Normalize the path](../guide/connect-envoy.md#normalize-the-path)).
- **Header names with underscores.** With [`upstream.headers`](./configuration.md#upstream-headers), let Envoy reject them, so that a client cannot send a header whose name differs from an upstream header only by underscores ([Reject header names with underscores](../guide/connect-envoy.md#reject-header-names-with-underscores)).
