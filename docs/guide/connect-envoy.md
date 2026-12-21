---
description: "Configure Envoy's ext_authz filter and a cluster so that Envoy asks tessera about every request, and denies a request it gets no decision for."
---

# Connect Envoy

Configure Envoy to ask **tessera** about every HTTP request before it sends the request on to the upstream. At the end, Envoy denies what your rules deny, and also denies a request when it cannot get a decision.

## Prerequisites

- tessera running where Envoy can reach its gRPC listener, at [`server.listen`](../reference/configuration.md#server-listen): port `9001` by default. [Installation](./installation.md) shows how to get it.
- Envoy, with its `ext_authz` HTTP filter. The examples on this page run with Envoy 1.40.

With Istio, Envoy Gateway or Contour, you configure Envoy through the product's resources: follow [Use tessera with Istio](./istio.md), [Use tessera with Envoy Gateway](./envoy-gateway.md) or [Use tessera with Contour](./contour.md).

## Add the cluster

Envoy reaches tessera through a cluster. gRPC runs over HTTP/2, so the cluster enables it with `http2_protocol_options`. Add the cluster to `static_resources`, with the address of your tessera in place of `tessera`:

```yaml [envoy.yaml]
clusters:
  - name: tessera
    type: STRICT_DNS
    typed_extension_protocol_options:
      envoy.extensions.upstreams.http.v3.HttpProtocolOptions:
        "@type": type.googleapis.com/envoy.extensions.upstreams.http.v3.HttpProtocolOptions
        explicit_http_config:
          http2_protocol_options: {}
    load_assignment:
      cluster_name: tessera
      endpoints:
        - lb_endpoints:
            - endpoint:
                address:
                  socket_address: { address: tessera, port_value: 9001 }
```

By default, the gRPC listener has no TLS and no authentication: keep the connection on a private network ([The listener](../reference/grpc-api.md#the-listener)), or [encrypt it with TLS](#encrypt-the-connection-with-tls). For Envoy's active health checks, tessera serves the gRPC health service, for the empty service name and for `envoy.service.auth.v3.Authorization` ([Health service](../reference/grpc-api.md#health-service)).

## Add the filter

Add the `ext_authz` filter to the `http_filters` of the HTTP connection manager, before the router:

```yaml [envoy.yaml]
http_filters:
  - name: envoy.filters.http.ext_authz
    typed_config:
      "@type": type.googleapis.com/envoy.extensions.filters.http.ext_authz.v3.ExtAuthz
      transport_api_version: V3
      failure_mode_allow: false
      grpc_service:
        envoy_grpc: { cluster_name: tessera }
        timeout: 1s
  - name: envoy.filters.http.router
    typed_config:
      "@type": type.googleapis.com/envoy.extensions.filters.http.router.v3.Router
```

- `transport_api_version: V3` selects version 3 of Envoy's external authorization API, the only version that tessera serves.
- `grpc_service` calls tessera over gRPC, through the cluster `tessera`.
- `timeout` bounds how long Envoy waits for a decision. A call that takes longer fails, and `failure_mode_allow` decides what Envoy does with the request.

Envoy asks tessera only where the filter is. Add it to the HTTP connection manager of every listener whose requests tessera must decide: Envoy sends on, undecided, every request of a listener without it. A route that disables the filter with `ExtAuthzPerRoute` skips tessera too.

## Deny when tessera does not answer

`failure_mode_allow` decides what Envoy does with a request that it gets no decision for: when tessera is unreachable, too slow, or answers the call with an error.

::: danger Set failure_mode_allow to false
With `failure_mode_allow: true`, Envoy allows every request that it cannot get a decision for. With `false`, Envoy denies it with the status of `status_on_error`, 403 Forbidden by default.
:::

A denial by tessera gets 403 by default too. To tell the two apart, give `status_on_error` another status, such as 503:

```yaml [envoy.yaml]
http_filters:
  - name: envoy.filters.http.ext_authz
    typed_config:
      "@type": type.googleapis.com/envoy.extensions.filters.http.ext_authz.v3.ExtAuthz
      transport_api_version: V3
      failure_mode_allow: false
      status_on_error: { code: ServiceUnavailable }
      grpc_service:
        envoy_grpc: { cluster_name: tessera }
        timeout: 1s
```

[Failure modes](../reference/failure-modes.md) lists what tessera itself does when something fails.

## Keep shadow mode off

Leave [`shadow_mode`](https://www.envoyproxy.io/docs/envoy/v1.40.2/api-v3/extensions/filters/http/ext_authz/v3/ext_authz.proto#envoy-v3-api-field-extensions-filters-http-ext-authz-v3-extauthz-shadow-mode) unset in the `ext_authz` filter, or set it to `false`. With `shadow_mode: true`, the filter still asks tessera about every request, but applies no denial itself: it only records the decision for a later filter to enforce.

::: danger shadow_mode applies no denial
With `shadow_mode: true` and no filter that enforces the recorded decision, Envoy sends on the requests that tessera denies. It also sends on the requests that it gets no decision for, even with `failure_mode_allow: false`. tessera still logs and counts each denial with `enforced=true`: nothing in tessera shows that Envoy sent the request on.
:::

To try your rules without denying requests, use the [audit mode](./policy-rules.md#audit-a-policy) of tessera instead. Its `decision` events then say `enforced=false`.

## Send every header to tessera

Leave [`allowed_headers`](https://www.envoyproxy.io/docs/envoy/v1.40.2/api-v3/extensions/filters/http/ext_authz/v3/ext_authz.proto#envoy-v3-api-field-extensions-filters-http-ext-authz-v3-extauthz-allowed-headers) and [`disallowed_headers`](https://www.envoyproxy.io/docs/envoy/v1.40.2/api-v3/extensions/filters/http/ext_authz/v3/ext_authz.proto#envoy-v3-api-field-extensions-filters-http-ext-authz-v3-extauthz-disallowed-headers) unset in the `ext_authz` filter. Envoy then sends tessera every header of the request. A header that `allowed_headers` does not match, or that `disallowed_headers` matches, never reaches tessera. tessera then decides as if the client had not sent it, as [Failure modes](../reference/failure-modes.md) describes for a [condition](../reference/failure-modes.md#rules-and-conditions), an [upstream header or a decision field](../reference/failure-modes.md#upstream-headers-and-decision-fields) and a [custom metric](../reference/failure-modes.md#custom-metrics). [Pitfalls](../reference/expressions.md#pitfalls) shows how a condition can test that a header is there. Two settings of tessera read a header that you may not think of:

- Without the `user-agent` header, [`ua`](../reference/expressions.md#ua) describes no client software: `ua.is_bot` is `false` for every request ([The user-agent header](../reference/failure-modes.md#the-user-agent-header)).
- With [`client_ip.from`](../reference/configuration.md#client-ip-from) set to `header` or `x_forwarded_for`, a request without that header has no client address ([Rules and conditions](../reference/failure-modes.md#rules-and-conditions)).

`request.host`, `request.method`, `request.path`, `request.query` and `request.scheme` come from other fields of the call, which these settings leave alone. `request.id` is empty when Envoy leaves out `x-request-id`.

::: danger A header left out can stop a deny rule
A `deny` rule on `ua.is_bot`, or one that tests with `in` that a header is present, stops matching when Envoy leaves the header out. The requests that it denied then reach the next rules.
:::

If you need one of these settings, let it pass every header that your configuration reads. Those are the headers of your conditions, [`upstream.headers`](../reference/configuration.md#upstream-headers), [`log.decision_fields`](../reference/configuration.md#log-decision-fields) and [`metrics.custom`](../reference/configuration.md#metrics-custom), the header that `client_ip` reads, and `user-agent` for `ua`.

## Leave the request body out

tessera does not read the request body. Leave `with_request_body` unset, so that Envoy does not send it. With the body, a large request can exceed the [message size limit](../reference/grpc-api.md#limits) of the gRPC listener, and its call then fails without a decision.

## Keep the limit on header size

Envoy refuses a request whose headers exceed [`max_request_headers_kb`](https://www.envoyproxy.io/docs/envoy/v1.40.2/api-v3/extensions/filters/network/http_connection_manager/v3/http_connection_manager.proto#envoy-v3-api-field-extensions-filters-network-http-connection-manager-v3-httpconnectionmanager-max-request-headers-kb) in the HTTP connection manager, 60 KiB by default. Keep the default, or a lower value. A condition that reads a header, such as with `matches`, does work that grows with the length of the header, up to the [cost limit](../reference/expressions.md#limits). A call larger than the [message size limit](../reference/grpc-api.md#limits) of the gRPC listener fails without a decision.

## Normalize the path

tessera receives the path of a request as Envoy sends it, and does not decode or normalize it. Let Envoy normalize the path in the HTTP connection manager, as its [edge proxy best practices](https://www.envoyproxy.io/docs/envoy/v1.40.2/configuration/best_practices/edge) recommend. The path that tessera receives is then the path that Envoy routes and sends to the upstream:

```yaml [envoy.yaml]
- name: envoy.filters.network.http_connection_manager
  typed_config:
    "@type": type.googleapis.com/envoy.extensions.filters.network.http_connection_manager.v3.HttpConnectionManager
    stat_prefix: front
    normalize_path: true
    merge_slashes: true
    path_with_escaped_slashes_action: UNESCAPE_AND_REDIRECT
```

- `normalize_path` normalizes the path as RFC 3986 describes, and resolves its `.` and `..` segments: `/admin/../public` reaches tessera as `/public`.
- `merge_slashes` merges adjacent slashes: `//admin` reaches tessera as `/admin`.
- `path_with_escaped_slashes_action` acts on the encoded slashes `%2F` and `%5C`, in either case. `UNESCAPE_AND_REDIRECT` redirects the client to the path with them decoded. `REJECT_REQUEST` answers 400 instead, which suits gRPC clients and other clients whose paths never contain them.

Without these settings, tessera can decide on a path other than the one that the upstream serves. With the policy of the [Quickstart](./quickstart.md#write-a-policy), tessera allows `/public/../admin/users`, since the path does not start with `/admin`. An upstream that resolves the `..` segment then serves `/admin/users`.

Normalization keeps the case of the path: with the same policy, tessera allows `/Admin/users`, since `startsWith` compares the case too. When your upstream ignores case, write the condition with a case-insensitive regular expression, such as `request.path.matches("(?i)^/admin(/|$)")` ([Functions](../reference/expressions.md#functions)).

## Reject header names with underscores

When you use [`upstream.headers`](../reference/configuration.md#upstream-headers), set [`headers_with_underscores_action`](https://www.envoyproxy.io/docs/envoy/v1.40.2/api-v3/config/core/v3/protocol.proto#envoy-v3-api-enum-config-core-v3-httpprotocoloptions-headerswithunderscoresaction) in the `common_http_protocol_options` of the HTTP connection manager. A client then cannot send a header whose name differs from an upstream header only by underscores:

```yaml [envoy.yaml]
- name: envoy.filters.network.http_connection_manager
  typed_config:
    "@type": type.googleapis.com/envoy.extensions.filters.network.http_connection_manager.v3.HttpConnectionManager
    stat_prefix: front
    common_http_protocol_options:
      headers_with_underscores_action: REJECT_REQUEST
```

- `REJECT_REQUEST` refuses a request with such a header: Envoy answers an HTTP/1 request with 400, and resets an HTTP/2 stream.
- `DROP_HEADER` removes such a header from the request before the HTTP filters, `ext_authz` included, see it.

Envoy's [edge proxy best practices](https://www.envoyproxy.io/docs/envoy/v1.40.2/configuration/best_practices/edge) set `REJECT_REQUEST` too.

::: danger The default lets a header with underscores stand for an upstream header
With the default, `ALLOW`, Envoy sends on a header such as `x_client_country`. tessera neither replaces nor removes it, since it is not the upstream header `x-client-country`.

CGI applications and WSGI servers read the headers as meta-variables, which turn `-` into `_` ([RFC 3875](https://www.rfc-editor.org/rfc/rfc3875#section-4.1.18), [PEP 3333](https://peps.python.org/pep-3333/#environ-variables)). Such an upstream reads both headers as `HTTP_X_CLIENT_COUNTRY`, and can take the client's value for tessera's.
:::

## Tell tessera where the client address is

By default, tessera takes the client address from the connection to Envoy. When clients reach Envoy through a load balancer or other proxies, declare the source of the address in [`client_ip`](../reference/configuration.md#client-ip), and configure Envoy to match. [Set the client address](./client-address.md) shows both sides for each source.

## Encrypt the connection with TLS

With [`server.tls`](../reference/configuration.md#server-tls), tessera speaks TLS on its gRPC listener, and Envoy checks its certificate. With [`server.tls.client_ca_file`](../reference/configuration.md#server-tls-client-ca-file), tessera also requires a client certificate. tessera accepts every client certificate that this authority signs, so in production use an authority that signs only the client certificates of Envoy. For a test, the steps below use one certificate authority for both certificates.

1. Make the certificates. For a test, make them with OpenSSL 3, in a directory `tls`. In production, use your own authority, or cert-manager on Kubernetes ([Rotate the certificate](./deployment.md#rotate-the-certificate)).

   ```sh
   openssl req -x509 -new -newkey ec -pkeyopt ec_paramgen_curve:P-256 -noenc -days 365 \
     -subj "/CN=Example CA" -keyout ca.key -out ca.crt
   openssl req -x509 -new -newkey ec -pkeyopt ec_paramgen_curve:P-256 -noenc -days 90 \
     -subj "/CN=tessera.example.com" -addext "subjectAltName=DNS:tessera.example.com" \
     -addext "basicConstraints=critical,CA:FALSE" -addext "extendedKeyUsage=serverAuth" \
     -CA ca.crt -CAkey ca.key -keyout tls.key -out tls.crt
   openssl req -x509 -new -newkey ec -pkeyopt ec_paramgen_curve:P-256 -noenc -days 90 \
     -subj "/CN=envoy" -addext "basicConstraints=critical,CA:FALSE" -addext "extendedKeyUsage=clientAuth" \
     -CA ca.crt -CAkey ca.key -keyout envoy.key -out envoy.crt
   openssl verify -CAfile ca.crt tls.crt envoy.crt
   ```

   ```text
   -----
   -----
   -----
   tls.crt: OK
   envoy.crt: OK
   ```

   `tls.crt` and `tls.key` are the certificate and the key of tessera, for the name `tessera.example.com`, which Envoy checks. `envoy.crt` and `envoy.key` are the client certificate of Envoy and its key. Give tessera `tls.crt`, `tls.key` and `ca.crt`, and Envoy `envoy.crt`, `envoy.key` and `ca.crt`. Neither needs `ca.key`: keep it apart. In the container image, the user `65532` must be able to read `tls.key`.

2. Add `server.tls` to the configuration of tessera. The paths are relative to the configuration file:

   ```yaml [config.yaml]
   server:
     max_connection_age: 1h
     tls:
       cert_file: tls/tls.crt
       key_file: tls/tls.key
       client_ca_file: tls/ca.crt
   ```

   [`server.max_connection_age`](../reference/configuration.md#server-max-connection-age) makes Envoy open a new connection every hour or so. A connection keeps the certificate of its handshake, so a renewed certificate reaches Envoy within that time. Check the configuration, which reads the files:

   ```sh
   tessera config validate --config config.yaml
   ```

   ```text
   configuration valid
   ```

3. Give the cluster `tessera` a TLS transport socket:

   ```yaml [envoy.yaml]
   clusters:
     - name: tessera
       type: STRICT_DNS
       transport_socket:
         name: envoy.transport_sockets.tls
         typed_config:
           "@type": type.googleapis.com/envoy.extensions.transport_sockets.tls.v3.UpstreamTlsContext
           sni: tessera.example.com
           common_tls_context:
             tls_certificates:
               - certificate_chain: { filename: /etc/envoy/tls/envoy.crt }
                 private_key: { filename: /etc/envoy/tls/envoy.key }
             validation_context:
               trusted_ca: { filename: /etc/envoy/tls/ca.crt }
               match_typed_subject_alt_names:
                 - san_type: DNS
                   matcher: { exact: tessera.example.com }
       typed_extension_protocol_options:
         envoy.extensions.upstreams.http.v3.HttpProtocolOptions:
           "@type": type.googleapis.com/envoy.extensions.upstreams.http.v3.HttpProtocolOptions
           explicit_http_config:
             http2_protocol_options: {}
       load_assignment:
         cluster_name: tessera
         endpoints:
           - lb_endpoints:
               - endpoint:
                   address:
                     socket_address: { address: tessera, port_value: 9001 }
   ```

   - `sni` sends the name of tessera in the handshake. tessera serves the same certificate whatever the name.
   - `tls_certificates` is the client certificate of Envoy, which `client_ca_file` requires.
   - `validation_context` makes Envoy check the certificate of tessera against `ca.crt`, and its name. Without `match_typed_subject_alt_names`, Envoy accepts any certificate that the authority signs.
   - gRPC requires the ALPN protocol `h2`, and tessera refuses a client that does not offer it. Envoy offers it on its own for a cluster with `http2_protocol_options`: you need no `alpn_protocols`.

4. To negotiate TLS 1.3, let Envoy offer it in `tls_params`. By default, Envoy offers TLS 1.2 at most toward an upstream, and tessera accepts TLS 1.2 from its default [`server.tls.min_version`](../reference/configuration.md#server-tls-min-version), `"1.2"`. With `min_version: "1.3"`, Envoy must offer TLS 1.3, or every handshake fails:

   ```yaml [envoy.yaml]
   common_tls_context:
     tls_params:
       tls_maximum_protocol_version: TLSv1_3
   ```

   The admin interface of Envoy, if you have one, counts the handshakes by version. After one request through Envoy with its defaults:

   ```sh
   curl -s http://127.0.0.1:9901/stats | grep 'cluster.tessera.ssl.versions'
   ```

   ```text
   cluster.tessera.ssl.versions.TLSv1.2: 1
   ```

   The same request with `tls_maximum_protocol_version: TLSv1_3` gives:

   ```text
   cluster.tessera.ssl.versions.TLSv1.3: 1
   ```

## A complete example

This `envoy.yaml` puts the settings of this page together. Envoy listens on port `8080`, asks tessera at `tessera:9001`, and sends the allowed requests on to the cluster `upstream`, at `upstream:8081`. Replace both addresses with yours:

```yaml [envoy.yaml]
static_resources:
  listeners:
    - name: front
      address:
        socket_address: { address: 0.0.0.0, port_value: 8080 }
      filter_chains:
        - filters:
            - name: envoy.filters.network.http_connection_manager
              typed_config:
                "@type": type.googleapis.com/envoy.extensions.filters.network.http_connection_manager.v3.HttpConnectionManager
                stat_prefix: front
                normalize_path: true
                merge_slashes: true
                path_with_escaped_slashes_action: UNESCAPE_AND_REDIRECT
                common_http_protocol_options:
                  headers_with_underscores_action: REJECT_REQUEST
                route_config:
                  virtual_hosts:
                    - name: all
                      domains: ["*"]
                      routes:
                        - match: { prefix: "/" }
                          route: { cluster: upstream }
                http_filters:
                  - name: envoy.filters.http.ext_authz
                    typed_config:
                      "@type": type.googleapis.com/envoy.extensions.filters.http.ext_authz.v3.ExtAuthz
                      transport_api_version: V3
                      failure_mode_allow: false
                      status_on_error: { code: ServiceUnavailable }
                      grpc_service:
                        envoy_grpc: { cluster_name: tessera }
                        timeout: 1s
                  - name: envoy.filters.http.router
                    typed_config:
                      "@type": type.googleapis.com/envoy.extensions.filters.http.router.v3.Router
  clusters:
    - name: tessera
      type: STRICT_DNS
      typed_extension_protocol_options:
        envoy.extensions.upstreams.http.v3.HttpProtocolOptions:
          "@type": type.googleapis.com/envoy.extensions.upstreams.http.v3.HttpProtocolOptions
          explicit_http_config:
            http2_protocol_options: {}
      load_assignment:
        cluster_name: tessera
        endpoints:
          - lb_endpoints:
              - endpoint:
                  address:
                    socket_address: { address: tessera, port_value: 9001 }
    - name: upstream
      type: STRICT_DNS
      load_assignment:
        cluster_name: upstream
        endpoints:
          - lb_endpoints:
              - endpoint:
                  address:
                    socket_address: { address: upstream, port_value: 8081 }
```

## Verify it

Run Envoy with this configuration, tessera with the policy of the [Quickstart](./quickstart.md#write-a-policy), and an upstream at the address of the cluster `upstream`. Without an upstream, Envoy answers an allowed request with `503 Service Unavailable` and a body of its own, such as `no healthy upstream`.

The commands below reach Envoy on port `8080` and the admin listener of tessera on port `9090` of your machine. A request that the policy allows reaches the upstream, which writes the rest of the response:

```sh
curl -i -H 'Host: www.example.com' http://127.0.0.1:8080/
```

```text
HTTP/1.1 200 OK
...
```

A request that the policy denies gets the response of the rule that denied it:

```sh
curl -i -H 'Host: www.example.com' http://127.0.0.1:8080/admin/users
```

```text
HTTP/1.1 404 Not Found
date: Tue, 01 Dec 2026 14:33:27 GMT
server: envoy
content-length: 0
```

tessera writes a [`decision`](../reference/logs.md#decision) event for the denial on its standard output:

```text
ts=2026-12-01T14:33:27.922Z level=warn msg=decision request_id=f760efb1-8534-42e4-9ff3-e536bc4f0e6d host=www.example.com method=GET path=/admin/users client_ip=172.21.0.1 action=deny enforced=true rule=admin reason=rule duration_ms=0.038
```

The metric [`tessera_decisions_total`](../reference/metrics.md#tessera-decisions-total), on the admin listener, counts both decisions:

```sh
curl -s http://127.0.0.1:9090/metrics | grep '^tessera_decisions_total'
```

```text
tessera_decisions_total{action="allow",enforced="true",reason="rule",rule="public-site"} 1
tessera_decisions_total{action="deny",enforced="true",reason="default",rule="default"} 0
tessera_decisions_total{action="deny",enforced="true",reason="error",rule="admin"} 0
tessera_decisions_total{action="deny",enforced="true",reason="error",rule="ai-crawlers"} 0
tessera_decisions_total{action="deny",enforced="true",reason="rule",rule="admin"} 1
tessera_decisions_total{action="deny",enforced="true",reason="rule",rule="ai-crawlers"} 0
```

Stop tessera, and send the first request again:

```sh
curl -i -H 'Host: www.example.com' http://127.0.0.1:8080/
```

```text
HTTP/1.1 503 Service Unavailable
date: Tue, 01 Dec 2026 14:33:34 GMT
server: envoy
content-length: 0
```

Envoy answers with the status of `status_on_error` and an empty body, which tells this failure apart from a missing upstream.

With [TLS](#encrypt-the-connection-with-tls), tessera writes a [`certificate_loaded`](../reference/logs.md#certificate-loaded) event at startup, after `starting`:

```text
ts=2026-12-01T12:52:05.731Z level=info msg=certificate_loaded not_after=2027-03-01T12:51:27Z duration_ms=0.505
```

After the requests through Envoy, the TLS metrics show the expiry of the certificate, and no failed handshake:

```sh
curl -s http://127.0.0.1:9090/metrics | grep '^tessera_tls'
```

```text
tessera_tls_certificate_not_after_timestamp_seconds 1.803905487e+09
tessera_tls_handshake_errors_total 0
```

When Envoy answers every request with `503` and the handshake errors grow, see [Envoy cannot complete the TLS handshake](./troubleshooting.md#envoy-cannot-complete-the-tls-handshake).

## Next steps

- [Set the client address](./client-address.md): read the client address behind load balancers and proxies.
- [Deploy and shut down](./deployment.md): run tessera in production, with probes and a shutdown that cuts no request.
- [Write policy rules](./policy-rules.md): order the rules, and try them in audit mode.
- [gRPC API reference](../reference/grpc-api.md): what tessera answers Envoy.
