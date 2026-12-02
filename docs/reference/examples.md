---
description: "Complete, tested tessera configuration files: rules, sets, areas, enrichments, upstream headers, the user-agent header, custom metrics and Kubernetes."
---

# Configuration examples

The repository ships complete configuration files in `docs/examples/`, with the files that they read. A test loads and validates each of them, so they stay valid as **tessera** changes. This page shows each file and what to change before you use it.

| File | What it shows | Guide |
| --- | --- | --- |
| [`minimal.yaml`](#minimal-configuration) | The smallest valid configuration | |
| [`quickstart.yaml`](#quickstart) | Three rules, a set and the analysis of the `user-agent` header | [Quickstart](../guide/quickstart.md) |
| [`rules.yaml`](#rules) | A policy behind a load balancer, with audit mode | [Write policy rules](../guide/policy-rules.md) |
| [`sets.yaml`](#sets) | Sets of networks and hosts, one read from a file | [Use sets](../guide/sets.md) |
| [`area.yaml`](#areas) | An area set read from a GeoJSON file | [Use sets](../guide/sets.md#match-a-location-in-an-area) |
| [`enrichment.yaml`](#enrichments) | Rules on location and autonomous system | [Enrich requests](../guide/enrichments.md) |
| [`upstream.yaml`](#upstream-headers-and-decision-fields) | Upstream headers and decision fields | [Shape responses and logs](../guide/responses-and-logs.md) |
| [`user-agent.yaml`](#client-software) | Rules on the client software | [Enrich requests](../guide/enrichments.md#recognize-the-client-software) |
| [`custom-metrics.yaml`](#custom-metrics) | Counters of decisions with labels | [Count decisions with custom metrics](../guide/custom-metrics.md) |
| [`kubernetes/`](#kubernetes) | Manifests of a central service, and of tessera next to Envoy | [Deploy on Kubernetes](../guide/kubernetes.md) |

The [configuration reference](./configuration.md) describes every key. The files of a release are in its [`docs/examples/` directory](https://github.com/gtriggiano/tessera/tree/v{{VERSION}}/docs/examples).

## Check a file

Check a file with `tessera config validate` before you run it, here `rules.yaml`:

```sh
tessera config validate --config rules.yaml
```

```text
configuration valid
```

`tessera config validate` reads the file, its sets and its databases, without starting the server. A relative path in the file is relative to the directory of the file ([Relative paths](./configuration.md#relative-paths)). [`tessera eval`](./cli.md#tessera-eval) then shows how the file decides a request.

## The example databases

`geo.mmdb` and `asn.mmdb` are small databases in the MaxMind DB format, with example data for a few networks of the documentation ranges, such as `192.0.2.0/24` in Rome. Before you use a file that reads them, replace them with real databases ([Choose the databases](../guide/enrichments.md#choose-the-databases)).

## Minimal configuration

<<< @/examples/minimal.yaml{yaml}

[`policy.default_action`](./configuration.md#policy-default-action) is the only required key. Without rules, it decides every request: this file denies them all. Every other key keeps its default, such as the gRPC listener on `:9001` and the admin listener on `:9090`, on every interface.

## Quickstart

<<< @/examples/quickstart.yaml{yaml}

The policy of the [Quickstart](../guide/quickstart.md) and of the home page. It denies four AI crawlers with 403, and answers 404 for the admin pages outside the office networks. It allows reads of `www.example.com`, and denies the rest. Adapt it: replace the [bot names](./bot-names.md), the networks, the path and the host with yours.

## Rules

<<< @/examples/rules.yaml{yaml}

A policy for a site whose clients reach Envoy through one load balancer. [A complete example](../guide/policy-rules.md#a-complete-example) explains it rule by rule:

- [`client_ip`](./configuration.md#client-ip) reads the client address from `X-Forwarded-For`, which the load balancer appends to.
- The rule `health-checks` allows the checks of the load balancer, which send no `X-Forwarded-For` and so have no client address.
- The rule `scanners` is in audit mode: tessera reports its matches without denying.
- [`policy.deny_response`](./configuration.md#policy-deny-response) answers 403 with a body.

Adapt it: set `client_ip.trusted_hops` to the number of proxies in front of Envoy, or remove the `client_ip` block when clients connect to Envoy directly ([Set the client address](../guide/client-address.md)). Replace the networks and the hosts with yours.

## Sets

<<< @/examples/sets.yaml{yaml}

`blocked.txt`, next to it:

<<< @/examples/blocked.txt{text}

Three [sets](./configuration.md#sets): the networks blocked during an incident, read from `blocked.txt`, the office networks, and the internal hosts. tessera checks `blocked.txt` again every [`sets.<name>.refresh`](./configuration.md#sets-name-refresh), and uses its new content without a restart. The default action is `allow`, so the file only denies. Adapt it: write your networks in `blocked.txt`, and your office networks and hosts in the configuration ([Use sets](../guide/sets.md)).

## Areas

<<< @/examples/area.yaml{yaml}

`cities.geojson`, next to it:

<<< @/examples/cities.geojson{json}

An [area set](./configuration.md#sets-name-type) of two polygons, Rome and Milan inside their ring roads. The rule `office-cities` allows the addresses that the `geo` database places inside them. The rule `no-location` audits the addresses that the database does not place on a map. Adapt it: replace `cities.geojson` with your areas, and `geo.mmdb` with a real database ([Match a location in an area](../guide/sets.md#match-a-location-in-an-area)).

## Enrichments

<<< @/examples/enrichment.yaml{yaml}

Rules on the [`geo`](./expressions.md#geo) and [`asn`](./expressions.md#asn) enrichments, read from `geo.mmdb` and `asn.mmdb`. They deny the networks of two hosting providers, audit the addresses that the database does not locate, and allow Lazio, the European Union and the surroundings of Rome. The default action denies the rest. Adapt it: replace both databases with real ones, and keep them up to date ([Enrich requests](../guide/enrichments.md)).

## Upstream headers and decision fields

<<< @/examples/upstream.yaml{yaml}

[`upstream.headers`](./configuration.md#upstream-headers) adds the autonomous system, the city and the country of the client to each allowed request, for the upstream. [`log.decision_fields`](./configuration.md#log-decision-fields) adds the `user-agent` header and the country to each `decision` event, and [`log.decisions`](./configuration.md#log-decisions) logs every decision. Adapt it: keep the headers that your upstream reads, and let Envoy [reject header names with underscores](../guide/connect-envoy.md#reject-header-names-with-underscores) ([Shape responses and logs](../guide/responses-and-logs.md)).

## Client software

<<< @/examples/user-agent.yaml{yaml}

[`enrichment.user_agent`](./configuration.md#enrichment-user-agent) turns on the analysis of the `user-agent` header, which [`ua`](./expressions.md#ua) reads. The rules deny bots and old versions of Safari on the checkout pages. The decision field `bot` names the bot of each decision, and the upstream header `x-client-device` sends the kind of device. Adapt it: replace the paths and the browser versions with yours ([Recognize the client software](../guide/enrichments.md#recognize-the-client-software)).

## Custom metrics

<<< @/examples/custom-metrics.yaml{yaml}

Two [custom metrics](./configuration.md#metrics-custom). `tessera_x_geo_decisions_total` counts the decisions by host, continent, country and action. `tessera_x_asn_denials_total` counts the denials by host, watched autonomous system and rule. The labels write `other` for a host or an autonomous system outside the sets, which bounds the series. Adapt it: list your hosts and autonomous systems in the sets, and size each `max_series` ([Count decisions with custom metrics](../guide/custom-metrics.md)).

## Kubernetes

`kubernetes/central/` and `kubernetes/sidecar/` hold the manifests of [Deploy on Kubernetes](../guide/kubernetes.md), which `kubectl apply --kustomize` reads. In each directory, `kustomization.yaml` puts the tessera configuration, `config.yaml`, in a ConfigMap. A test validates `config.yaml` as it validates the other examples. Its databases are the files that `geoipupdate` writes in the pod, which the test does not read. The manifests of a release name the image of that release. Adapt them: replace the policy, the selectors of the NetworkPolicies and the application behind Envoy.
