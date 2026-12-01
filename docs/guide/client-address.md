---
description: "Choose where tessera reads the client address: the connection, X-Forwarded-For behind your proxies, or a proxy's header, and configure Envoy to match."
---

# Set the client address

Choose where **tessera** reads the address of the client that sent each request, and configure Envoy to match. At the end, `client.ip` and the `client_ip` field of the `decision` event hold the address of the client, not that of a proxy.

Rules read the client address as `client.ip`, and the enrichments `geo` and `asn` describe it ([How tessera works](./how-tessera-works.md#client-address)).

## Choose a source

tessera reads the client address from one source, which you declare in [`client_ip`](../reference/configuration.md#client-ip). Choose it for the way clients reach Envoy:

| Clients reach Envoy | Source | In Envoy |
| --- | --- | --- |
| Directly, or through a load balancer that sends the PROXY protocol | `peer`, the default | Nothing, or the PROXY protocol listener filter |
| Through proxies that append to `X-Forwarded-For` | `x_forwarded_for` | `use_remote_address: true` |
| Through a proxy that writes the client address in a header of its own | `header` | Nothing |

tessera never falls back on another source. When the source you declare gives no address, the request has no client address, and every condition that reads it counts against allowing ([Handle a missing client address](./policy-rules.md#handle-a-missing-client-address)). Choose the source that every request comes through.

## Clients connect to Envoy

Keep the default, `peer`. tessera reads the address of the connection that Envoy received the request on, and reads no header, so nothing that a client sends changes the address. You can leave out the `client_ip` block, or write the default:

```yaml [config.yaml]
client_ip:
  from: peer
```

When a load balancer in front of Envoy sends the PROXY protocol, add Envoy's [PROXY protocol listener filter](https://www.envoyproxy.io/docs/envoy/v1.40.2/configuration/listeners/listener_filters/proxy_protocol) to the listener. Envoy then reports the client address that the load balancer sends as the address of the connection, and `peer` reads it.

## Clients come through proxies that append to X-Forwarded-For

A proxy that forwards a request appends the address it received the request from to the `X-Forwarded-For` header. The entries at the right end of the header are those of the proxies you run, and the entries on the left are whatever the client sent. tessera reads the header from the right end, and skips the entries of the proxies you trust.

1. Check that every proxy between the clients and Envoy appends to `X-Forwarded-For`.
2. Make Envoy append the address of the connection it received the request on. In the HTTP connection manager, set `use_remote_address: true`, and leave `skip_xff_append` unset. Set `xff_num_trusted_hops` to the number of proxies in front of Envoy, so that Envoy trusts the same address as tessera:

   ```yaml [envoy.yaml]
   - name: envoy.filters.network.http_connection_manager
     typed_config:
       "@type": type.googleapis.com/envoy.extensions.filters.network.http_connection_manager.v3.HttpConnectionManager
       stat_prefix: ingress
       use_remote_address: true
       xff_num_trusted_hops: 1
   ```

3. Set [`client_ip.trusted_hops`](../reference/configuration.md#client-ip-trusted-hops) to the number of proxies in front of Envoy:

   ```yaml [config.yaml]
   client_ip:
     from: x_forwarded_for
     trusted_hops: 1
   ```

For example, a client at `203.0.113.10` reaches Envoy through one load balancer at `198.51.100.5`:

- The load balancer appends `203.0.113.10` to `X-Forwarded-For`, and Envoy appends `198.51.100.5`.
- The header that tessera receives lists `203.0.113.10`, then `198.51.100.5`. With `trusted_hops: 1`, tessera skips `198.51.100.5` and reads `203.0.113.10`.
- A client that sends its own `X-Forwarded-For: 192.0.2.66` only adds an entry on the left. The header lists `192.0.2.66`, `203.0.113.10` and `198.51.100.5`, and the client address stays `203.0.113.10`.

::: danger Count the proxies exactly
With a `trusted_hops` above the number of proxies in front of Envoy, tessera reads an entry that the client wrote, and the client chooses its address. A client that writes an address of your office then passes a rule on the office network. With a `trusted_hops` below the number of proxies, tessera reads the address of a proxy. When you add or remove a proxy, change `client_ip.trusted_hops` and `xff_num_trusted_hops` with it.

Let clients reach Envoy only through your proxies. A client that connects to Envoy directly writes the entry that tessera reads, and chooses its address.
:::

## Clients come through a proxy that sets a header

Some proxies write the client address in a header of their own. Name that header in [`client_ip.header`](../reference/configuration.md#client-ip-header) only when both hold:

- the proxy sets the header on every request, replacing any value that the client sent;
- clients cannot reach Envoy without going through the proxy.

Otherwise, a client can write the header and choose its address.

```yaml [config.yaml]
client_ip:
  from: header
  header: x-client-address
```

The header must hold exactly one address. A header that is missing, empty or repeated gives no client address.

::: warning x-envoy-external-address
With `use_remote_address: true`, Envoy sets `x-envoy-external-address` to the client address it trusts, replacing the value that the client sent. It does so only for a request that it considers external.

A request that Envoy considers [internal](https://www.envoyproxy.io/docs/envoy/v1.40.2/configuration/http/http_conn_man/headers#x-envoy-internal) keeps the value that the client sent, if any: a request without `X-Forwarded-For`, from an address that the `internal_address_config` of the HTTP connection manager lists. Name this header only when that list has no address that clients connect from.
:::

## Verify it

Send a request through your proxies, as a client does, and read the `client_ip` field of its [`decision`](../reference/logs.md#decision) event. The default [`log.decisions: deny`](../reference/configuration.md#log-decisions) writes the event for a denial only: set `log.decisions: all` while you check.

In the example above, with a rule `office` that allows `203.0.113.0/24`, a request from the client at `203.0.113.10` writes:

```text
ts=2026-11-30T16:13:12.500Z level=info msg=decision request_id=69cd02fd-198a-4497-ae8b-2088becaa0ac host=www.example.com method=GET path=/ client_ip=203.0.113.10 action=allow enforced=true rule=office reason=rule duration_ms=0.269
```

A request whose header holds only Envoy's entry has no client address, such as a request without `X-Forwarded-For` that reaches Envoy directly. Its condition on `client.ip` is indeterminate, and the `decision` event has `client_ip=""`:

```text
ts=2026-11-30T16:38:41.422Z level=warn msg=evaluation_error rule=office cause=client_ip_missing count=1
ts=2026-11-30T16:38:41.422Z level=warn msg=decision request_id=27cf6409-22bd-4dff-9b5e-3b380b011eab host=www.example.com method=GET path=/ client_ip="" action=deny enforced=true rule=default reason=default indeterminate_rules=office duration_ms=0.039
```

A `client_ip` that is the address of a proxy means that the source or `trusted_hops` is wrong ([Troubleshooting](./troubleshooting.md#a-rule-on-the-client-address-never-matches)).

## Next steps

- [Deploy and shut down](./deployment.md): run tessera in production, with probes and a clean shutdown.
- [Write policy rules](./policy-rules.md): rules on the client address, and on requests that have none.
- [Enrich requests](./enrichments.md): the country and the autonomous system of the client address.
