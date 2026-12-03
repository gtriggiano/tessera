---
description: "Decide a first request with tessera eval, then run tessera behind Envoy with Docker Compose and send requests through it."
---

# Quickstart

Write a policy, ask **tessera** how it decides a request, then run tessera behind Envoy on your machine. At the end, you have sent requests through Envoy and seen how tessera decided and recorded each one.

## Prerequisites

- Docker with Docker Compose.
- `curl`.

Until you put Envoy in front of tessera, the `tessera` binary on your `PATH` works in place of Docker ([Installation](./installation.md#release-archive)).

## Write a policy

In an empty directory, create `config.yaml`:

<<< @/examples/quickstart.yaml{yaml}

The policy keeps AI crawlers out of the site, hides the admin pages from outside the office networks, and allows reads of `www.example.com`. With [`enrichment.user_agent`](../reference/configuration.md#enrichment-user-agent), the rules read the client software from the `user-agent` header, in `ua`. The [set](./sets.md) `office` holds the office networks. tessera evaluates the rules in order, and the first rule whose condition is true decides. A request that no rule decides gets [`policy.default_action`](../reference/configuration.md#policy-default-action), here `deny`.

## Check the configuration

`tessera config validate` reads the file and compiles every condition, without starting the server:

::: code-group

```sh [Docker]
docker run --rm -v "$PWD/config.yaml:/etc/tessera/config.yaml:ro" \
  ghcr.io/gtriggiano/tessera:{{VERSION}} config validate
```

```sh [Binary]
tessera config validate --config config.yaml
```

:::

```text
configuration valid
```

The image reads its configuration from `/etc/tessera/config.yaml`, so the Docker command needs no `--config` ([Container image](../reference/container-image.md)).

## Decide a request without Envoy

`tessera eval` decides the request that its flags describe, and shows the result of each rule:

::: code-group

```sh [Docker]
docker run --rm -v "$PWD/config.yaml:/etc/tessera/config.yaml:ro" \
  ghcr.io/gtriggiano/tessera:{{VERSION}} \
  eval --ip 192.0.2.10 --host www.example.com --path /
```

```sh [Binary]
tessera eval --config config.yaml --ip 192.0.2.10 --host www.example.com --path /
```

:::

```text
client.ip       192.0.2.10
request.host    "www.example.com"
request.method  "GET"
request.path    "/"
ua.bot.name     ""
ua.is_bot       false

ai-crawlers  false          AI crawlers stay out of the site.
admin        false          The admin pages, from the office only.
public-site  true -> allow  The public site, read only.

decision: allow (rule public-site, reason rule)
```

The same request from GPTBot, OpenAI's crawler, stops at the first rule. Add its header to the command, with `--header 'user-agent: Mozilla/5.0 AppleWebKit/537.36 (KHTML, like Gecko; compatible; GPTBot/1.2; +https://openai.com/gptbot)'`:

```text
ua.bot.name  "OpenAI GPTBot"
ua.is_bot    true

ai-crawlers  true -> deny  AI crawlers stay out of the site.

decision: deny (rule ai-crawlers, reason rule)
response: status 403
```

The [CLI reference](../reference/cli.md#tessera-eval) describes every flag of `tessera eval`.

## Put Envoy in front of tessera

Envoy asks tessera about each request through its `ext_authz` filter. Create `envoy.yaml` next to `config.yaml`. To keep the example to two containers, Envoy answers the allowed requests itself, in place of an upstream:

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
                route_config:
                  virtual_hosts:
                    - name: all
                      domains: ["*"]
                      routes:
                        # In place of an upstream: Envoy answers the requests
                        # that tessera allows.
                        - match: { prefix: "/" }
                          direct_response:
                            status: 200
                            body: { inline_string: "Hello from behind tessera.\n" }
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

The `ext_authz` filter calls the cluster `tessera`, port `9001` of the `tessera` container, before the router handles the request. [Connect Envoy](./connect-envoy.md) explains each setting.

Then create `compose.yaml`:

```yaml [compose.yaml]
services:
  tessera:
    image: ghcr.io/gtriggiano/tessera:{{VERSION}}
    read_only: true
    volumes:
      - ./config.yaml:/etc/tessera/config.yaml:ro
    ports:
      - "127.0.0.1:9090:9090"
    stop_grace_period: 30s
  envoy:
    image: envoyproxy/envoy:v1.40.2
    command: ["envoy", "-c", "/etc/envoy/envoy.yaml", "--log-level", "warn"]
    volumes:
      - ./envoy.yaml:/etc/envoy/envoy.yaml:ro
    ports:
      - "127.0.0.1:8080:8080"
    depends_on:
      - tessera
```

- tessera writes nothing to disk, so its container runs with a read-only file system.
- Port `9001`, the gRPC listener, is not published: only Envoy reaches it, on the Compose network.
- Port `9090`, the admin listener, is published on the loopback address of your machine only. Neither listener has authentication.
- `stop_grace_period` gives tessera 30 seconds to shut down before Docker kills it. With the defaults, a graceful shutdown takes up to 25 seconds, [`server.drain_delay`](../reference/configuration.md#server-drain-delay) plus [`server.shutdown_timeout`](../reference/configuration.md#server-shutdown-timeout). Docker's default of 10 seconds can cut it short.

Start both containers:

```sh
docker compose up -d
```

Compose pulls the two images and starts the containers. Check that tessera is ready:

```sh
curl http://127.0.0.1:9090/readyz
```

```text
ready
```

Envoy can take a few more seconds to start. If a request below fails with an error such as `curl: (52) Empty reply from server`, send it again.

## Send requests through Envoy

A read of the public site is allowed, and Envoy answers it:

```sh
curl -i -H 'Host: www.example.com' http://127.0.0.1:8080/
```

```text
HTTP/1.1 200 OK
content-length: 27
content-type: text/plain
date: Tue, 01 Dec 2026 14:31:57 GMT
server: envoy

Hello from behind tessera.
```

A request from GPTBot gets the response of the rule `ai-crawlers`:

```sh
curl -i -H 'Host: www.example.com' \
  -A 'Mozilla/5.0 AppleWebKit/537.36 (KHTML, like Gecko; compatible; GPTBot/1.2; +https://openai.com/gptbot)' \
  http://127.0.0.1:8080/docs
```

```text
HTTP/1.1 403 Forbidden
content-length: 23
content-type: text/plain
date: Tue, 01 Dec 2026 14:31:57 GMT
server: envoy

No AI crawlers, please.
```

The admin pages get the 404 of the rule `admin`, because the request does not come from an office network:

```sh
curl -i -H 'Host: www.example.com' http://127.0.0.1:8080/admin/users
```

```text
HTTP/1.1 404 Not Found
date: Tue, 01 Dec 2026 14:31:57 GMT
server: envoy
content-length: 0
```

A `POST` matches no rule, and the default action denies it with 403:

```sh
curl -i -X POST -H 'Host: www.example.com' http://127.0.0.1:8080/
```

```text
HTTP/1.1 403 Forbidden
date: Tue, 01 Dec 2026 14:31:57 GMT
server: envoy
content-length: 0
```

## See what tessera decided

tessera writes a [`decision`](../reference/logs.md#decision) log event for each denial. Read the logs of its container:

```sh
docker compose logs --no-log-prefix tessera
```

```text
...
ts=2026-12-01T14:31:51.279Z level=info msg=listening listener=grpc address=[::]:9001
ts=2026-12-01T14:31:51.279Z level=info msg=listening listener=admin address=[::]:9090
ts=2026-12-01T14:31:51.279Z level=info msg=ready
ts=2026-12-01T14:31:57.475Z level=warn msg=decision request_id=45f2a354-2d37-4f5c-8d3d-23ddcc6e6ff6 host=www.example.com method=GET path=/docs client_ip=172.21.0.1 action=deny enforced=true rule=ai-crawlers reason=rule duration_ms=0.291
ts=2026-12-01T14:31:57.508Z level=warn msg=decision request_id=d7b45250-d6fd-47c0-90b0-23c0d9b5795f host=www.example.com method=GET path=/admin/users client_ip=172.21.0.1 action=deny enforced=true rule=admin reason=rule duration_ms=0.062
ts=2026-12-01T14:31:57.537Z level=warn msg=decision request_id=06b3ee12-c26d-49b1-b8a0-07ce4dc9d318 host=www.example.com method=POST path=/ client_ip=172.21.0.1 action=deny enforced=true rule=default reason=default duration_ms=0.034
```

The allowed request has no event, because [`log.decisions`](../reference/configuration.md#log-decisions) logs only the denials by default. The `client_ip` field holds the gateway address of the Docker network, through which `curl` reaches Envoy. By default, tessera takes the client address from the connection to Envoy: [Set the client address](./client-address.md) shows how to read it behind proxies.

The admin listener counts every decision in the metric [`tessera_decisions_total`](../reference/metrics.md#tessera-decisions-total):

```sh
curl -s http://127.0.0.1:9090/metrics | grep '^tessera_decisions_total'
```

```text
tessera_decisions_total{action="allow",enforced="true",reason="rule",rule="public-site"} 1
tessera_decisions_total{action="deny",enforced="true",reason="default",rule="default"} 1
tessera_decisions_total{action="deny",enforced="true",reason="error",rule="admin"} 0
tessera_decisions_total{action="deny",enforced="true",reason="error",rule="ai-crawlers"} 0
tessera_decisions_total{action="deny",enforced="true",reason="rule",rule="admin"} 1
tessera_decisions_total{action="deny",enforced="true",reason="rule",rule="ai-crawlers"} 1
```

Each rule and the default action have their series from the start, at zero until a request counts in them.

## See what happens without tessera

Stop tessera, and send the first request again:

```sh
docker compose stop tessera
curl -i -H 'Host: www.example.com' http://127.0.0.1:8080/
```

```text
HTTP/1.1 403 Forbidden
date: Tue, 01 Dec 2026 14:32:07 GMT
server: envoy
content-length: 0
```

Envoy gets no decision, and `failure_mode_allow: false` makes it deny the request ([Connect Envoy](./connect-envoy.md#deny-when-tessera-does-not-answer)). The stop takes about five seconds, because tessera keeps answering during `server.drain_delay` before it closes its listeners.

## Clean up

```sh
docker compose down
```

Compose removes the two containers and their network.

## Next steps

- [Installation](./installation.md): the release binaries, their verification, and the build from source.
- [Connect Envoy](./connect-envoy.md): add tessera to your own Envoy configuration.
- [Deploy and shut down](./deployment.md): run tessera in production, with probes and a shutdown that cuts no request.
- [Write policy rules](./policy-rules.md): order the rules, try them in audit mode, and add sets and enrichments.
