---
description: "How to count the decisions of tessera by host, country, autonomous system, bot or any other attribute with custom metrics, keep their series few, check them with tessera eval, and size Prometheus for them."
---

# Count decisions with custom metrics

This page shows how to count the decisions of **tessera** in metrics of your own, by host, continent and country, autonomous system, bot, rule or any other attribute that an expression reads, with [`metrics.custom`](../reference/configuration.md#metrics-custom): it gives recipes for the common cases, shows how to check a metric with `tessera eval`, how to keep its series few, and how to size Prometheus for them.

The [metrics of tessera's own](../reference/metrics.md) count the decisions by rule, action and reason, and never by a value that a client writes. A custom metric counts them by the values of labels that your expressions compute, which can be what a client writes, such as the host: you choose its labels, and tessera bounds its series with a ceiling that you set.

## Define a metric

Each metric under `metrics.custom` is a counter of the decisions, exported on `/metrics` as `tessera_x_<name>_total`. Its [`labels`](../reference/configuration.md#metrics-custom-name-labels) are expressions whose results are strings, its optional [`when`](../reference/configuration.md#metrics-custom-name-when) selects the decisions that it counts, and [`max_series`](../reference/configuration.md#metrics-custom-name-max-series) is the most series that it holds. The expressions read what a [decision field](../reference/configuration.md#log-decision-fields) reads, and the outcome of the decision, [`decision`](../reference/expressions.md#decision):

<<< @/examples/custom-metrics.yaml{yaml}

`geo_decisions` counts every decision, by host, continent, country and action; `asn_denials` counts the denials only, by host, watched autonomous system and rule. The hosts that the set `served_hosts` does not hold count as `other`, and so do the autonomous systems that `watched_asns` does not hold: each label has a bounded number of values.

tessera answers Envoy first, then counts the decision in the background: the response never waits for the custom metrics (see [When tessera counts](../reference/metrics.md#when-tessera-counts)). A label whose expression fails or gives an empty string has the value `-`: leave it out with a matcher such as `country!="-"`, as in `sum by (country) (rate(tessera_x_geo_decisions_total{action="deny",country!="-"}[5m]))`, the rate of the denials of each country.

## Check a metric

[`tessera eval`](../reference/cli.md#custom-metrics) shows, for a request that you describe, the series that each metric counts it in, with the labels whose expressions failed and their causes, or why a metric does not count it:

```sh
tessera eval --config custom-metrics.yaml --ip 198.51.100.7 --host api.example.com
```

[`tessera config validate`](../reference/cli.md#tessera-config-validate) warns about a label whose value can be an attribute whose values clients choose, such as `request.host`, and prints the largest number of series of each metric and of all of them.

## Recipes

Each recipe gives the labels or the condition to add to a metric. The series of a metric are at most the product of the numbers of values of its labels: see [Keep the series few](#keep-the-series-few).

### Every host

```yaml [config.yaml]
metrics:
  custom:
    host_decisions:
      description: Decisions by host and action.
      labels:
        host: request.host
        action: decision.action
      max_series: 2000
```

The host is what the client writes, so a client that sends random hosts adds series until the metric is full, and `tessera config validate` warns about it. Prefer the next recipe when you know your hosts.

### Only some hosts

Keep the hosts that you serve in a [`string` set](./sets.md), and count the others as `other`:

```yaml [config.yaml]
sets:
  served_hosts:
    type: string
    values: [www.example.com, shop.example.com, api.example.com]
metrics:
  custom:
    host_decisions:
      description: Decisions by host and action.
      labels:
        host: 'sets.served_hosts.contains(request.host) ? request.host : "other"'
        action: decision.action
      max_series: 8
```

The label has the values of the set and `other`: four hosts and two actions are at most eight series. Read the set from a [file](../reference/configuration.md#sets-name-file) to change the hosts without a restart.

### Hosts under a wildcard

Count every subdomain of a domain as one value:

```yaml [config.yaml]
metrics:
  custom:
    shop_decisions:
      description: Decisions by shop domain and action.
      labels:
        domain: 'request.host.endsWith(".shop.example.com") ? "*.shop.example.com" : "other"'
        action: decision.action
      max_series: 4
```

### Continent and country

```yaml [config.yaml]
enrichment:
  geo:
    database: geo.mmdb
metrics:
  custom:
    country_decisions:
      description: Decisions by continent, country and action.
      labels:
        continent: geo.continent.code
        country: 'geo.found ? geo.country.code : "unknown"'
        action: decision.action
      max_series: 1100
```

There are about 250 country codes. The continent is a function of the country, so it adds no series next to it: about 250 countries, `unknown` and `-`, by two actions, stay under 600 series. `unknown` is an address that the database does not have, and `-` a request without a client address, which [`tessera_custom_metric_errors_total`](../reference/metrics.md#tessera-custom-metric-errors-total) counts.

### Watched autonomous systems

Keep the autonomous systems that you watch in an [`asn` set](../reference/configuration.md#sets-name-type), and count the others as `other`:

```yaml [config.yaml]
enrichment:
  asn:
    database: asn.mmdb
sets:
  watched_asns:
    type: asn
    values: [64496, 64500, 64501]
metrics:
  custom:
    asn_decisions:
      description: Decisions by watched autonomous system and action.
      labels:
        asn: 'sets.watched_asns.contains(asn.number) ? string(asn.number) : "other"'
        action: decision.action
      max_series: 8
```

Never write `string(asn.number)` without a set: tens of thousands of autonomous systems announce routes on the internet, and a label on all of them fills any `max_series`.

### Groups of autonomous systems

Name a group of autonomous systems instead of each one, with a set for each group:

```yaml [config.yaml]
enrichment:
  asn:
    database: asn.mmdb
sets:
  hosting:
    type: asn
    values: [64500, 64501]
  partners:
    type: asn
    values: [64496]
metrics:
  custom:
    network_decisions:
      description: Decisions by group of networks and action.
      labels:
        network: 'sets.hosting.contains(asn.number) ? "hosting" : sets.partners.contains(asn.number) ? "partner" : "other"'
        action: decision.action
      max_series: 8
```

### Only the denials

Count only the decisions that [`when`](../reference/configuration.md#metrics-custom-name-when) selects, here the denials, by rule:

```yaml [config.yaml]
metrics:
  custom:
    denials:
      description: Denials by rule.
      when: decision.action == "deny"
      labels:
        rule: decision.rule
      max_series: 50
```

`decision.rule` has a value for each rule that can decide, and `default`. With [`policy.mode: audit`](../reference/configuration.md#policy-mode), tessera does not enforce the denials, and `decision.enforced` is `false`: add the label `enforced: string(decision.enforced)` to tell them apart.

### Bots

`string(ua.is_bot)` tells the bots from the other clients, with two values:

```yaml [config.yaml]
enrichment:
  user_agent: {}
metrics:
  custom:
    bot_decisions:
      description: Decisions of bots and of other clients, by action.
      labels:
        bot: string(ua.is_bot)
        action: decision.action
      max_series: 4
```

`ua.bot.name` names each bot, but has more than a thousand values, those of the [bot names reference](../reference/bot-names.md). Name only the bots that you watch, with a `string` set of their names:

```yaml [config.yaml]
enrichment:
  user_agent: {}
sets:
  watched_bots:
    type: string
    values: [Googlebot, Bing Bot, curl]
metrics:
  custom:
    bot_decisions:
      description: Decisions by watched bot and action.
      labels:
        bot: 'sets.watched_bots.contains(ua.bot.name) ? ua.bot.name : ua.is_bot ? "other" : "none"'
        action: decision.action
      max_series: 10
```

## Keep the series few

A series is a combination of the values of the labels of a metric: the series are at most the product of the numbers of values of the labels, and fewer when a label is a function of another, as the continent is of the country. Prometheus keeps each series of each replica of tessera, so count them before you add a label:

- **A label that clients choose** has as many values as they send: the host, the path, the method, a header, the client address, the city. Bound it with a set, a list or a `? :` that gives fixed values, as the recipes do, or count it in the [`decision`](../reference/logs.md#decision) events with [`log.decision_fields`](../reference/configuration.md#log-decision-fields) instead.
- **Two labels multiply.** Country and autonomous system are a true product: one autonomous system can appear in many countries.
- **A rule label** has a value for each rule; with `when` on the denials only, it multiplies only them.
- **`max_series` is the ceiling, not the target.** A metric that reaches it counts no new combination: [`tessera_custom_metric_overflow_total`](../reference/metrics.md#tessera-custom-metric-overflow-total) grows, and [`custom_metric_overflow`](../reference/logs.md#custom-metric-overflow) reports it. Which series a full metric holds depends on the order of the decisions, and differs between replicas.

Alert before a metric is full, with [`tessera_custom_metric_series`](../reference/metrics.md#tessera-custom-metric-series), such as `tessera_custom_metric_series{metric="geo_decisions"} > 4000` for a `max_series` of `5000`, and when it overflows, with `rate(tessera_custom_metric_overflow_total[5m]) > 0`.

## Keep private values off `/metrics`

`/metrics` has no authentication: anyone who reaches the admin listener reads the values of the labels. A label on `client.ip` or on a header publishes the addresses of the clients or what they send. The expressions of a custom metric cannot read the query or a [secret header](../reference/configuration.md#secret-headers), and read the other headers only by a literal name (see [Custom metrics](../reference/expressions.md#custom-metrics)).

## Size Prometheus

A scrape returns every series of tessera: those of its own, and at most the sum of the `max_series` of the custom metrics, which `tessera config validate` prints:

```text
tessera_x_asn_denials_total: at most 2000 series
tessera_x_geo_decisions_total: at most 5000 series
custom metrics: at most 7000 series
configuration valid
```

When a scrape returns more samples than the `sample_limit` of its scrape configuration, Prometheus drops the whole scrape, the metrics of tessera's own included. Set `sample_limit` above that sum plus the series of tessera's own, which a scrape of `/metrics` at startup counts:

```yaml [prometheus.yml]
scrape_configs:
  - job_name: tessera
    sample_limit: 10000
    static_configs:
      - targets: ["tessera.example.com:9090"]
```

## Under overload

The workers that count the custom metrics share the processors with the decisions. When the processors are saturated, the queue of the custom metrics fills up, and tessera drops decisions from it instead of slowing the responses: the custom metrics then count fewer decisions than [`tessera_decisions_total`](../reference/metrics.md#tessera-decisions-total), and [`tessera_custom_metric_dropped_total`](../reference/metrics.md#tessera-custom-metric-dropped-total) counts the difference. Alert on it, with `rate(tessera_custom_metric_dropped_total[5m]) > 0`, and read the custom metrics of a period with drops as a lower bound.

Fewer metrics and labels, or more processors, leave the workers more time. [When tessera counts](../reference/metrics.md#when-tessera-counts) describes the queue.
