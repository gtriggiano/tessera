---
description: "Configure Envoy's ext_authz filter and a cluster so that Envoy asks tessera about every request, and denies a request it gets no decision for."
---

# Connect Envoy

Configure Envoy to ask **tessera** about every HTTP request before it sends the request on to the upstream. At the end, Envoy denies what your rules deny, and also denies a request when it cannot get a decision.

## Prerequisites

- tessera running where Envoy can reach its gRPC listener, at [`server.listen`](../reference/configuration.md#server-listen): port `9001` by default. [Installation](./installation.md) shows how to get it.
- Envoy, with its `ext_authz` HTTP filter. The examples on this page run with Envoy 1.40.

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

The gRPC listener has no TLS and no authentication: keep the connection on a private network ([The listener](../reference/grpc-api.md#the-listener)). For Envoy's active health checks, tessera serves the gRPC health service, for the empty service name and for `envoy.service.auth.v3.Authorization` ([Health service](../reference/grpc-api.md#health-service)).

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

## Leave the request body out

tessera does not read the request body. Leave `with_request_body` unset, so that Envoy does not send it. With the body, a large request can exceed the [message size limit](../reference/grpc-api.md#limits) of the gRPC listener, and its call then fails without a decision.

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
content-length: 10
content-type: text/plain
date: Mon, 30 Nov 2026 15:09:52 GMT
server: envoy

Not found.
```

tessera writes a [`decision`](../reference/logs.md#decision) event for the denial on its standard output:

```text
ts=2026-11-30T15:09:52.198Z level=warn msg=decision request_id=9b547ab1-befc-4084-b612-c8f376b28b02 host=www.example.com method=GET path=/admin/users client_ip=172.21.0.1 action=deny enforced=true rule=admin reason=rule duration_ms=0.027
```

The metric [`tessera_decisions_total`](../reference/metrics.md#tessera-decisions-total), on the admin listener, counts both decisions:

```sh
curl -s http://127.0.0.1:9090/metrics | grep '^tessera_decisions_total'
```

```text
tessera_decisions_total{action="allow",enforced="true",reason="rule",rule="public-site"} 1
tessera_decisions_total{action="deny",enforced="true",reason="default",rule="default"} 0
tessera_decisions_total{action="deny",enforced="true",reason="error",rule="admin"} 0
tessera_decisions_total{action="deny",enforced="true",reason="error",rule="blocked-networks"} 0
tessera_decisions_total{action="deny",enforced="true",reason="rule",rule="admin"} 1
tessera_decisions_total{action="deny",enforced="true",reason="rule",rule="blocked-networks"} 0
```

Stop tessera, and send the first request again:

```sh
curl -i -H 'Host: www.example.com' http://127.0.0.1:8080/
```

```text
HTTP/1.1 503 Service Unavailable
date: Mon, 30 Nov 2026 16:38:37 GMT
server: envoy
content-length: 0
```

Envoy answers with the status of `status_on_error` and an empty body, which tells this failure apart from a missing upstream.

## Next steps

- [Set the client address](./client-address.md): read the client address behind load balancers and proxies.
- [Deploy and shut down](./deployment.md): run tessera in production, with probes and a shutdown that cuts no request.
- [Write policy rules](./policy-rules.md): order the rules, and try them in audit mode.
- [gRPC API reference](../reference/grpc-api.md): what tessera answers Envoy.
