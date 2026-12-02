---
description: "Every command of the tessera binary, with its flags, output and exit status."
---

# CLI reference

The **tessera** binary has a command that answers Envoy's authorization requests, a command that shows how the policy decides a request, commands that check and print a configuration file, and commands that print help and build information.

| Command | What it does |
| --- | --- |
| [`tessera serve`](#tessera-serve) | Answer Envoy's authorization requests |
| [`tessera eval`](#tessera-eval) | Show how the policy decides a request |
| [`tessera config validate`](#tessera-config-validate) | Check a configuration file |
| [`tessera config print`](#tessera-config-print) | Print a configuration file with its defaults applied |
| [`tessera version`](#tessera-version) | Print build information |
| [`tessera`, `tessera help`](#tessera-and-tessera-help) | Print help |

Only `tessera serve` opens sockets. `tessera config print` reads one file, the configuration. `tessera serve`, `tessera eval` and `tessera config validate` also read its [set](./configuration.md#sets) and [database](./configuration.md#enrichment) files. `tessera serve` and `tessera config validate` read the files of [`server.tls`](./configuration.md#server-tls) too.

## Synopsis

```text
tessera serve [--config <path>]
tessera eval [--config <path>] [--ip <address>] [--host <host>] [--method <method>] [--path <path>] [--query <query>] [--scheme <scheme>] [--header '<name>: <value>']... [--set '<name>=<value>,<value>']... [--output text|json]
tessera config validate [--config <path>]
tessera config print [--config <path>]
tessera version [--output text|json]
tessera help [command]
tessera [--help]
```

## Common behavior

### Flags and arguments

| Flag | Commands | Meaning |
| --- | --- | --- |
| `--config <path>` | `serve`, `eval`, `config` and its subcommands | The configuration file. Overrides `TESSERA_CONFIG`. If repeated, the last value wins. |
| `--output <format>` | `version`, `eval` | `text` (default) or `json`. |
| `-h`, `--help` | Every command | Print the command's help and exit with status 0. |

The other flags of `tessera eval` describe the request and replace sets: see [The request](#the-request) and [Sets](#sets).

Only `tessera help` takes positional arguments: the name of a command. An extra argument, including an unknown command name after `tessera` or `tessera config`, fails with `unexpected arguments; see --help`; an unknown flag, or a flag without its value, fails with `invalid command flags; see --help`. Both exit with status 2. Error messages do not repeat the offending argument, which could be a credential pasted by mistake.

### Configuration file

`tessera serve`, `tessera eval`, `tessera config validate` and `tessera config print` read exactly one configuration file:

1. the one named by `--config`, when the flag is present;
2. otherwise, the one named by the `TESSERA_CONFIG` environment variable, when it is set.

With neither, the command fails with `no configuration file; use --config or TESSERA_CONFIG`. An empty value fails with `configuration file path must not be empty`. A path that is missing, unreadable or not a regular file, such as a directory or a named pipe, is an error too, and so is an invalid configuration. No other location is searched. The [container image](./container-image.md) sets `TESSERA_CONFIG` to `/etc/tessera/config.yaml`, so a command run in it reads that file without `--config`. The [configuration reference](./configuration.md#loading) describes how the file is read and checked.

### Output streams

- Standard output carries the result of the command: help, build information, the evaluation of `tessera eval`, `configuration valid`, the printed configuration, and the [log events](./logs.md) of `tessera serve`, its errors included.
- Standard error carries the errors of the command line, one line each: `tessera: <message>`, and the warnings of [`tessera config validate`](#tessera-config-validate): `tessera: warning: <message>`. `tessera serve` writes there only the errors found before it reads its configuration, its sets, its databases and its certificate.

### Exit status

| Status | Meaning |
| --- | --- |
| 0 | Success. For `tessera serve`, a shutdown in which every call finished. |
| 1 | Runtime failure: the output could not be written, or `tessera serve` could not open a listener, a listener failed, or its shutdown was forced (see [Exit status of `serve`](#exit-status-of-serve)). |
| 2 | Usage or configuration error: an unknown command, argument or flag, an invalid flag value, a configuration file that is not selected, missing, unreadable or invalid, or a set, a database or a file of `server.tls` that cannot be read or is invalid. |

### Signals

The binary handles SIGINT and SIGTERM itself. `tessera serve` shuts down on the first signal and closes every connection at once on another (see [Signals of `serve`](#signals-of-serve)). The other commands wait on nothing, so they finish normally when a signal arrives.

## `tessera serve`

```sh
tessera serve --config config.yaml
```

Answers Envoy's external authorization requests on the gRPC listener, at [`server.listen`](./configuration.md#server-listen), and serves the health checks and the metrics on the admin listener, at [`admin.listen`](./configuration.md#admin-listen). It decides each request with the rules of [`policy`](./configuration.md#policy). The [gRPC API reference](./grpc-api.md) describes the services and the responses, and the [admin endpoints reference](./admin-endpoints.md) the admin listener. In the container image, `serve` is the default command.

### Startup

1. Reads the [selected file](#configuration-file) and checks it like `tessera config validate`. It loads every [set](./configuration.md#sets), reading its file when it has one, reads every [database](./configuration.md#enrichment), and reads the files of [`server.tls`](./configuration.md#server-tls). An error here, an invalid set, database or certificate included, prints `tessera: <message>` and exits with status 2, before anything opens.
2. Logs [`starting`](./logs.md#starting), then a [`config_warning`](./logs.md#config-warning) for each warning of the configuration, then a [`set_loaded`](./logs.md#set-loaded) for each set, a [`database_loaded`](./logs.md#database-loaded) for each database, and a [`certificate_loaded`](./logs.md#certificate-loaded) with `server.tls`.
3. Opens the gRPC listener, then the admin listener, within 10 seconds for both, the time to resolve their host names included. If one cannot open, or does not open in time, the other is closed, [`startup_failed`](./logs.md#startup-failed) is logged and the exit status is 1. A signal stops a listener that is still resolving its host name in the same way.
4. Logs [`listening`](./logs.md#listening) for each listener, reports ready, on `/readyz` and through the gRPC health service, logs [`ready`](./logs.md#ready), starts checking each set file every [`sets.<name>.refresh`](./configuration.md#sets-name-refresh) and each database file every [`enrichment.geo.refresh`](./configuration.md#enrichment-geo-refresh) or [`enrichment.asn.refresh`](./configuration.md#enrichment-asn-refresh), and starts answering. From then on, the handshake of each new connection checks the files of `server.tls`.

### Output

`serve` writes its [log events](./logs.md) to standard output, one line each, in the format of [`log.format`](./configuration.md#log-format), and nothing else. An error before the configuration and its sets are read, which has no format yet, is a plain `tessera: <message>` line on standard error. A standard output that is closed or cannot be written loses the events, and does not stop `serve` or change its exit status.

### Signals of `serve`

SIGTERM or SIGINT starts a graceful shutdown:

1. [`shutdown_started`](./logs.md#shutdown-started) is logged. `/readyz` answers 503 and the gRPC health service `NOT_SERVING`, and [`not_ready`](./logs.md#not-ready) is logged.
2. For [`server.drain_delay`](./configuration.md#server-drain-delay), both listeners keep answering as before, so that Envoy and the orchestrator see the change and stop sending requests.
3. The gRPC listener closes, every client is asked to close its connection, and the calls in progress finish, for at most [`server.shutdown_timeout`](./configuration.md#server-shutdown-timeout). A connection whose client has sent nothing is closed at once.
4. The [custom metrics](./metrics.md#when-tessera-counts) stop counting: the decisions still in their queue are not counted. The checks of the set and database files stop, within the same deadline. A check in progress is cut short, and changes nothing.
5. The admin listener closes, within the same deadline. A connection that has not sent a request is closed at once.
6. The [`decision`](./logs.md#decision) events still in their [queue](./logs.md#the-queue-of-decision-events) are written, within the same deadline.
7. [`shutdown_complete`](./logs.md#shutdown-complete) is logged with `outcome=drained`.

If the deadline passes before the calls, the checks of the sets and of the databases and the admin requests in progress finish, they are cancelled and every connection is closed: `shutdown_complete` reports `outcome=forced forced_by=timeout`. The same happens when the deadline passes before the queued `decision` events are written: the events left are dropped. Another signal during the shutdown does the same at once, at any step: `shutdown_complete` reports `outcome=forced forced_by=signal`. A listener that fails while tessera runs logs [`listener_failed`](./logs.md#listener-failed) and starts the same shutdown; one that fails during the shutdown is logged at its end, and the exit status is 1. Any other signal received during the startup starts the shutdown as soon as both listeners are open.

::: tip
Give the orchestrator a grace period longer than `server.drain_delay` plus `server.shutdown_timeout` between its signal and a forced kill: 25 seconds with the defaults.
:::

### Exit status of `serve`

| Situation | Logged event | Exit status |
| --- | --- | --- |
| Shutdown after a signal, every call finished | `shutdown_complete outcome=drained` | 0 |
| Shutdown cut by `server.shutdown_timeout` | `shutdown_complete outcome=forced forced_by=timeout` | 1 |
| Shutdown cut by another signal | `shutdown_complete outcome=forced forced_by=signal` | 1 |
| A listener could not open | `startup_failed` | 1 |
| A listener failed while serving or during the shutdown | `listener_failed` | 1 |
| Invalid usage or configuration, an invalid set, database or certificate included | None: `tessera: <message>` | 2 |

## `tessera eval`

Shows how the policy of a configuration decides a request that the flags describe, without Envoy. It prints:

- the attributes that the rules read;
- the outcome of each rule, up to the one that decides;
- the decision;
- the [upstream headers](#upstream-headers) of a request that Envoy sends on;
- the series that each [custom metric](#custom-metrics) counts the decision in.

It loads the [sets](#sets) and the [enrichments](#enrichments) as `tessera serve` does, writes no [log event](./logs.md), changes no [metric](./metrics.md), and opens no socket.

With the configuration of [A complete example](../guide/policy-rules.md#a-complete-example), in a file named `rules.yaml`:

```sh
tessera eval --config rules.yaml \
  --ip 203.0.113.7 --host api.example.com --method POST --path /v1/webhooks \
  --header 'authorization: Bearer k-123' --header 'user-agent: curl/8.0'
```

```text
client.ip                         203.0.113.7
request.headers["authorization"]  [REDACTED]
request.headers["user-agent"]     "curl/8.0"
request.host                      "api.example.com"
request.method                    "POST"
request.path                      "/v1/webhooks"

health-checks      false          The load balancer checks Envoy without X-Forwarded-For.
blocked-networks   false          Networks blocked during an incident.
scanners           false (audit)
admin-from-office  false
admin              false
public-site        false
api                true -> allow

decision: allow (rule api, reason rule)
```

A request to the admin pages from outside the office, by a scanner:

```sh
tessera eval --config rules.yaml \
  --ip 192.0.2.10 --host www.example.com --path /admin/users --header 'user-agent: sqlmap/1.8'
```

```text
client.ip                      192.0.2.10
request.headers["user-agent"]  "sqlmap/1.8"
request.path                   "/admin/users"

health-checks      false         The load balancer checks Envoy without X-Forwarded-For.
blocked-networks   false         Networks blocked during an incident.
scanners           true (audit)
admin-from-office  false
admin              true -> deny

decision: deny (rule admin, reason rule)
response: status 404
```

### The request

| Flag | Attribute | Default |
| --- | --- | --- |
| `--ip <address>` | `client.ip` | Missing. |
| `--host <host>` | `request.host` | Empty. |
| `--method <method>` | `request.method` | `GET` |
| `--path <path>` | `request.path`, without `?` | `/` |
| `--query <query>` | `request.query`, written without `?` | Empty. |
| `--scheme <scheme>` | `request.scheme` | `https` |
| `--header '<name>: <value>'` | `request.headers`; repeat the flag for each header | None. |

- tessera normalizes the request as it normalizes a request from Envoy (see [Attributes](./expressions.md#attributes)): `--host API.example.com:443` gives `request.host == "api.example.com"`, and two `--header` flags with the same name give one value, joined with a comma.
- `--ip` sets `client.ip` directly: [`client_ip`](./configuration.md#client-ip) does not apply. The address has the forms that [`client_ip.from`](./configuration.md#client-ip-from) accepts. Without `--ip`, the request has no client address.
- `request.headers` holds only the headers of the flags, and `request.id` is the value of an `x-request-id` header among them, empty without it.
- A `?` in `--path` fails with `invalid --path; write the query with --query`: write the query with `--query`.

### Sets

`tessera eval` loads the [sets](./configuration.md#sets) of the configuration as `tessera serve` does, their files included: a file that is missing or invalid is a configuration error. `--set '<name>=<value>,<value>'` replaces the content of the set `<name>` for the evaluation, and its file is not read, so that `eval` works without the files of the server:

- the values are separated by commas, and read as the [`values`](./configuration.md#sets-name-values) of the type of the set, with the spaces around them ignored: a value of a `string` set cannot hold a comma;
- `--set '<name>='` makes the set empty, and is the only form for an [area set](./configuration.md#sets-name-type), which has no values: it makes an empty area, which contains no point;
- `--set` replaces one set, and is given once for each set that you replace.

With this configuration in a file named `sets.yaml`, and the file of its set `blocked`, `blocked.txt`, next to it:

<<< @/examples/sets.yaml{yaml}

<<< @/examples/blocked.txt{text}

```sh
tessera eval --config sets.yaml --ip 198.51.100.7 --host admin.example.com
```

```text
client.ip  198.51.100.7

blocked-networks  true -> deny  Networks blocked during an incident.

decision: deny (rule blocked-networks, reason rule)
response: status 403
```

The same request, with the set `blocked` empty and the network of the client in `office`:

```sh
tessera eval --config sets.yaml --set blocked= --set office=198.51.100.0/24 \
  --ip 198.51.100.7 --host admin.example.com
```

```text
client.ip     198.51.100.7
request.host  "admin.example.com"

blocked-networks  false  Networks blocked during an incident.
internal-hosts    false  The internal hosts, from the office only.

decision: allow (rule default, reason default)
```

An area set reads the location of [`geo`](./expressions.md#geo), which `tessera eval` computes for the address of `--ip`. With this configuration in a file named `area.yaml`, and the database `geo.mmdb` and the areas `cities.geojson` next to it:

<<< @/examples/area.yaml{yaml}

<<< @/examples/cities.geojson{json}

```sh
tessera eval --config area.yaml --ip 192.0.2.7
```

```text
geo.location  {lat: 41.8919, lon: 12.5113}

no-location    false (audit)  Addresses that the database does not place on a map.
office-cities  true -> allow  Rome and Milan, inside their ring roads.

decision: allow (rule office-cities, reason rule)
```

An address whose record has no location is in no area:

```sh
tessera eval --config area.yaml --ip 203.0.113.7
```

```text
geo.location  missing

no-location    true (audit)  Addresses that the database does not place on a map.
office-cities  false         Rome and Milan, inside their ring roads.

decision: deny (rule default, reason default)
response: status 403
```

### Enrichments

`tessera eval` reads the databases of the [enrichments](./configuration.md#enrichment) of the configuration as `tessera serve` does: a file that is missing or invalid is a configuration error. It computes the attributes of [`geo`](./expressions.md#geo) and [`asn`](./expressions.md#asn) that the rules read for the address of `--ip`.

With this configuration in a file named `enrichment.yaml`, and the databases `geo.mmdb` and `asn.mmdb` next to it:

<<< @/examples/enrichment.yaml{yaml}

```sh
tessera eval --config enrichment.yaml --ip 192.0.2.7
```

```text
asn.number        64496
geo.country.code  "IT"
geo.found         true
geo.subdivisions  [{code: "62", name: "Lazio"}, {code: "RM", name: "Rome"}]

hosting-networks   false          Networks of hosting providers.
unknown-addresses  false (audit)  Addresses that the database does not locate.
lazio              true -> allow  The region of the office, Lazio in Italy.

decision: allow (rule lazio, reason rule)
```

An address whose record has no subdivisions and no location, outside the European Union, and in no network of the asn database:

```sh
tessera eval --config enrichment.yaml --ip 203.0.113.7
```

```text
asn.number         0
geo.country.code   "JP"
geo.country.in_eu  false
geo.found          true
geo.location       missing
geo.location.lat   missing
geo.location.lon   missing
geo.subdivisions   []

hosting-networks   false          Networks of hosting providers.
unknown-addresses  false (audit)  Addresses that the database does not locate.
lazio              false          The region of the office, Lazio in Italy.
european-union     false
rome-office        false          The surroundings of the office in Rome, outside the European Union too.

decision: deny (rule default, reason default)
response: status 403
```

`tessera eval` analyzes the `user-agent` header of `--header` as `tessera serve` does, without a cache, and shows the attributes of [`ua`](./expressions.md#ua) that the rules read. Without the header, they are those of a request without it: empty strings, numbers `0`, `ua.browser.detected`, `ua.os.detected` and `ua.is_bot` `false`, and `ua.device` `unknown`.

With this configuration in a file named `user-agent.yaml`:

<<< @/examples/user-agent.yaml{yaml}

A version of Safari that the checkout pages do not support:

```sh
tessera eval --config user-agent.yaml --path /checkout/pay \
  --header 'user-agent: Mozilla/5.0 (iPhone; CPU iPhone OS 14_8 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/14.1.2 Mobile/15E148 Safari/604.1'
```

```text
request.path      "/checkout/pay"
ua.browser.major  14
ua.browser.name   "Safari"
ua.is_bot         false

checkout-bots  false         Crawlers and scripts on the checkout pages.
old-safari     true -> deny  Versions of Safari that the checkout pages do not support.

decision: deny (rule old-safari, reason rule)
response: status 400
```

A request from `curl`, with `--output json`:

```sh
tessera eval --config user-agent.yaml --path /checkout/pay --header 'user-agent: curl/8.7.1' --output json
```

```json
{"attributes":[{"name":"request.path","value":"/checkout/pay"},{"name":"ua.is_bot","value":"true"}],"rules":[{"name":"checkout-bots","description":"Crawlers and scripts on the checkout pages.","action":"deny","mode":"enforce","result":"true"}],"decision":{"action":"deny","enforced":true,"rule":"checkout-bots","reason":"rule","response":{"status":403,"body":"","headers":{}}}}
```

### Upstream headers

For a request that Envoy sends on, an allowed request or a denied request that [`policy.mode: audit`](./configuration.md#policy-mode) lets through, `tessera eval` shows the headers of [`upstream.headers`](./configuration.md#upstream-headers) in a block of their own, after the decision: each header, in the order of the names, with the value that tessera sets, or `removed` when tessera removes it. A denial has no such block, and neither has a configuration without upstream headers.

With this configuration in a file named `upstream.yaml`, and the databases `geo.mmdb` and `asn.mmdb` next to it:

<<< @/examples/upstream.yaml{yaml}

```sh
tessera eval --config upstream.yaml --ip 192.0.2.7
```

```text
asn.number  64496

hosting-networks  false  Networks of hosting providers.

decision: allow (rule default, reason default)

x-client-asn      "64496"
x-client-city     "Rome"
x-client-country  "IT"
```

An address whose record has no city, in no network of the asn database: tessera removes the headers whose value is empty.

```sh
tessera eval --config upstream.yaml --ip 203.0.113.7
```

```text
asn.number  0

hosting-networks  false  Networks of hosting providers.

decision: allow (rule default, reason default)

x-client-asn      removed
x-client-city     removed
x-client-country  "JP"
```

The same request, with `--output json`:

```sh
tessera eval --config upstream.yaml --ip 203.0.113.7 --output json
```

```json
{"attributes":[{"name":"asn.number","value":"0"}],"rules":[{"name":"hosting-networks","description":"Networks of hosting providers.","action":"deny","mode":"enforce","result":"false"}],"decision":{"action":"allow","enforced":true,"rule":"default","reason":"default"},"upstream":{"set":{"x-client-country":"JP"},"remove":["x-client-asn","x-client-city"]}}
```

### Custom metrics

For every decision, an allow or a denial, `tessera eval` shows what each custom metric of [`metrics.custom`](./configuration.md#metrics-custom) counts, in a last block, after the upstream headers or after the decision: one line for each metric, in the order of the names. A metric that counts the decision shows the series that it counts it in, as `/metrics` writes it: the exported name, then the labels in the order of their names, each with its value in double quotes. When the expression of a label failed, or gave a string that is not valid UTF-8, the series is followed by two spaces, `failed: `, and each such label with its cause, in the order of their names: `failed: country (client_ip_missing), tag (expression)`. A label whose value is `-` because its expression gave an empty string is not listed. A metric that does not count it shows its name, two spaces, and `not counted (when is false)`, or `not counted (when is indeterminate: <cause>)` when its [`when`](./configuration.md#metrics-custom-name-when) cannot be evaluated. A configuration without custom metrics has no such block.

With this configuration in a file named `custom-metrics.yaml`, and the databases `geo.mmdb` and `asn.mmdb` next to it:

<<< @/examples/custom-metrics.yaml{yaml}

```sh
tessera eval --config custom-metrics.yaml --ip 192.0.2.7 --host www.example.com
```

```text
asn.number  64496

hosting-networks  false  Networks of hosting providers.

decision: allow (rule default, reason default)

tessera_x_asn_denials_total  not counted (when is false)
tessera_x_geo_decisions_total{action="allow",continent="EU",country="IT",host="www.example.com"}
```

A denial, from a network of hosting providers, to a host that the set `served_hosts` does not hold:

```sh
tessera eval --config custom-metrics.yaml --ip 198.51.100.7 --host api.example.com
```

```text
asn.number  64500

hosting-networks  true -> deny  Networks of hosting providers.

decision: deny (rule hosting-networks, reason rule)
response: status 403

tessera_x_asn_denials_total{asn="64500",host="other",rule="hosting-networks"}
tessera_x_geo_decisions_total{action="deny",continent="NA",country="US",host="other"}
```

Without `--ip`, the request has no client address: the expressions that read `geo` or `asn` fail, a label whose expression fails has the value `-`, and the line names it with its cause.

```sh
tessera eval --config custom-metrics.yaml --host www.example.com
```

```text
asn.number  missing

hosting-networks  indeterminate: client_ip_missing -> deny  Networks of hosting providers.

decision: deny (rule hosting-networks, reason error: client_ip_missing)
response: status 403

tessera_x_asn_denials_total{asn="-",host="www.example.com",rule="hosting-networks"}  failed: asn (client_ip_missing)
tessera_x_geo_decisions_total{action="deny",continent="-",country="-",host="www.example.com"}  failed: continent (client_ip_missing), country (client_ip_missing)
```

The same request, with `--output json`:

```sh
tessera eval --config custom-metrics.yaml --host www.example.com --output json
```

```json
{"attributes":[{"name":"asn.number","missing":true}],"rules":[{"name":"hosting-networks","description":"Networks of hosting providers.","action":"deny","mode":"enforce","result":"indeterminate","cause":"client_ip_missing"}],"decision":{"action":"deny","enforced":true,"rule":"hosting-networks","reason":"error","error":"client_ip_missing","response":{"status":403,"body":"","headers":{}}},"metrics":[{"name":"tessera_x_asn_denials_total","counted":true,"labels":{"asn":"-","host":"www.example.com","rule":"hosting-networks"},"errors":{"asn":"client_ip_missing"}},{"name":"tessera_x_geo_decisions_total","counted":true,"labels":{"action":"deny","continent":"-","country":"-","host":"www.example.com"},"errors":{"continent":"client_ip_missing","country":"client_ip_missing"}}]}
```

The denial from the network of hosting providers, with `--output json`:

```sh
tessera eval --config custom-metrics.yaml --ip 198.51.100.7 --host api.example.com --output json
```

```json
{"attributes":[{"name":"asn.number","value":"64500"}],"rules":[{"name":"hosting-networks","description":"Networks of hosting providers.","action":"deny","mode":"enforce","result":"true"}],"decision":{"action":"deny","enforced":true,"rule":"hosting-networks","reason":"rule","response":{"status":403,"body":"","headers":{}}},"metrics":[{"name":"tessera_x_asn_denials_total","counted":true,"labels":{"asn":"64500","host":"other","rule":"hosting-networks"}},{"name":"tessera_x_geo_decisions_total","counted":true,"labels":{"action":"deny","continent":"NA","country":"US","host":"other"}}]}
```

`tessera eval` evaluates the metrics of one decision, at once: it shows the series that a metric counts the decision in even when the metric already has [`max_series`](./configuration.md#metrics-custom-name-max-series) series on a server, which would not count it.

### The output

The text output has three blocks, a fourth for the upstream headers, and a last one for the custom metrics:

1. **The attributes** that the conditions of the rules evaluated read, sorted by name, with their values:
   - a string in double quotes;
   - `client.ip`, a bool and an integer without quotes;
   - a number without quotes, always with a decimal point, as a CEL `double` literal has one: `52.0`, not `52`, also inside an object;
   - an object or a list of [`geo`](./expressions.md#geo), or an object of [`ua`](./expressions.md#ua), that a rule reads whole, as a CEL literal without quotes around it, with its strings in double quotes. A rule reads one whole in `has(geo.location)`, in `geo.subdivisions` with `exists`, or in `ua.browser == ua.browser`. For example:
     - `{code: "IT", name: "Italy", in_eu: true}` for `geo.country`;
     - `{code: "EU", name: "Europe"}` for `geo.continent`;
     - `{lat: 41.8919, lon: 12.5113}` for `geo.location`;
     - `[{code: "62", name: "Lazio"}, {code: "RM", name: "Rome"}]` or `[]` for `geo.subdivisions`;
     - `{detected: true, name: "Chrome", version: "131.0.6778", major: 131, minor: 0}` for `ua.browser`;
     - `{detected: true, name: "Windows", version: "10.0.0", major: 10, minor: 0}` for `ua.os`;
     - `{name: "", description: ""}` for `ua.bot` of a client that is not a bot;
   - `missing` for an attribute or a header that the request does not have.

   A field of an object shows under its own name, such as `geo.country.code` or `ua.browser.name`, and a read of an item of `geo.subdivisions`, such as `geo.subdivisions[0].code`, shows the whole list. An attribute of `geo` or `asn` is `missing` without a client address, or when tessera cannot read the record of the address in the database, and `geo.location` and its coordinates are `missing` for a record without a location. An attribute of `ua` is `missing` only when tessera fails while it analyzes the header. A rule that reads the whole map `request.headers`, such as with `exists`, shows every header. The values of the [secret headers](./configuration.md#secret-headers) are shown as `[REDACTED]`.

2. **The rules**, in order, up to the one that decides, on one line each: the outcome of the condition, then `-> allow` or `-> deny` for the rule that decides, or `(audit)` for a rule in `audit` mode, then the description. The outcome is `true`, `false`, or `indeterminate` followed by its cause: `client_ip_missing`, `expression`, `panic`, `set_unavailable` or `database_error`.
3. **The decision**: its action, the rule that decided or `default`, and the reason (`rule`, `default`, or `error` followed by the cause), with `not enforced: policy.mode is audit` when [`policy.mode: audit`](./configuration.md#policy-mode) allows a denied request; for a denial, the status of the response.
4. **The upstream headers**, for a request that Envoy sends on, when the configuration has some: each header, in the order of the names, with its value in double quotes, or `removed` when its expression gives an empty string, fails or gives a value that cannot be sent. The value of a header whose expression reads a secret header of the request, or reads the map `request.headers` otherwise than by a literal name, such as with `exists` or a key that is not a literal, is shown as `[REDACTED]`: Envoy receives the value, `tessera eval` does not print it.
5. **The custom metrics**, when the configuration has some: each metric, in the order of the names, with one of:
   - the series that it counts the decision in, `tessera_x_<name>_total{<label>="<value>",...}`, with its labels in the order of their names, their values escaped as `/metrics` escapes them (a backslash as `\\`, a double quote as `\"` and a line feed as `\n`), and `-` for a label without a value. When some labels failed, two spaces, `failed: ` and each of them with its cause, `<label> (<cause>)`, follow, in the order of their names and separated by `, `;
   - the name followed by `not counted (when is false)` or `not counted (when is indeterminate: <cause>)`.

`--output json` writes one JSON object on one line:

```sh
tessera eval --config rules.yaml \
  --ip 192.0.2.10 --host www.example.com --path /admin/users --header 'user-agent: sqlmap/1.8' \
  --output json
```

```json
{"attributes":[{"name":"client.ip","value":"192.0.2.10"},{"name":"request.headers[\"user-agent\"]","value":"sqlmap/1.8"},{"name":"request.path","value":"/admin/users"}],"rules":[{"name":"health-checks","description":"The load balancer checks Envoy without X-Forwarded-For.","action":"allow","mode":"enforce","result":"false"},{"name":"blocked-networks","description":"Networks blocked during an incident.","action":"deny","mode":"enforce","result":"false"},{"name":"scanners","action":"deny","mode":"audit","result":"true"},{"name":"admin-from-office","action":"allow","mode":"enforce","result":"false"},{"name":"admin","action":"deny","mode":"enforce","result":"true"}],"decision":{"action":"deny","enforced":true,"rule":"admin","reason":"rule","audit_rules":["scanners"],"response":{"status":404,"body":"Not found.","headers":{}}}}
```

| JSON field | Content |
| --- | --- |
| `attributes` | The attributes, as in the text output: each with `name` and `value`, always a string, such as `"true"`, `"64496"` or `"[{code: \"62\", name: \"Lazio\"}]"`, or `missing: true` without `value`. |
| `rules` | The rules evaluated, in order: `name`, `description` (absent when empty), `action`, `mode`, `result` (`true`, `false` or `indeterminate`), and `cause` with `indeterminate`. |
| `decision` | `action`, `enforced`, `rule`, `reason`; `error`, the cause, with the reason `error`; `audit_rules` and `indeterminate_rules`, absent when empty; `response`, for a denial: `status`, `body` and `headers`, by name. |
| `upstream` | Only for a request that Envoy sends on, when the configuration has upstream headers: `set`, the headers that tessera sets, by name, with their values, redacted as in the text output, and `remove`, the names of the headers that it removes, in the order of the names. Either can be empty. |
| `metrics` | Only for a configuration with custom metrics: one object for each metric, in the order of the names, with `name`, the exported name, and `counted`; with `counted: true`, `labels`, the values of the labels by name, and `errors`, the causes of the labels that failed, by name, absent when none did; otherwise `when`, `false` or `indeterminate`, and `cause` with `indeterminate`. |

Both outputs show these values as `[REDACTED]` when they contain an [environment variable substitution](./configuration.md#environment-variables), as `tessera config print` does:

- the description of a rule;
- the body and each header of a response, those that a rule takes from `policy.deny_response` included;
- the value of an upstream header whose expression contains a substitution.

A label of a custom metric shows the value that its expression computes, even when the expression contains a substitution.

The text and the JSON output are meant for reading and for trying a policy. They are not part of the [public interface](./versioning.md#public-interface): a new release can change their fields and their form.

### Exit status of `eval`

`tessera eval` exits with status 0 whatever the decision, with 2 for a usage or configuration error, and with 1 when it cannot write its output. An invalid `--ip`, `--header`, `--path` or `--output` fails with `invalid --ip; want an IP address`, `invalid --header; want 'name: value'`, `invalid --path; write the query with --query` or `invalid --output; want text or json`, without repeating the value. An invalid `--set` fails without repeating its text either, with one of:

| Error | Cause |
| --- | --- |
| `invalid --set; want name=value,value` | The flag has no `=`. |
| `invalid --set: the configuration declares no set of this name` | No set of [`sets`](./configuration.md#sets) has the name. |
| `invalid --set: the set <name> is given twice` | Two `--set` flags replace the same set. |
| `invalid --set for the set <name>: value <n>: <problem>` | The value in position `<n>`, from 1, is not a value of the type of the set, as for [`sets.<name>.values`](./configuration.md#sets-name-values). |
| `invalid --set for the set <name>: an area set takes no values; --set <name>= makes it empty` | The set is an area set, and the flag gives it values. |

## `tessera config validate`

```sh
tessera config validate --config config.yaml
```

Reads the [selected file](#configuration-file), checks it as the [configuration reference](./configuration.md) describes, compiles the conditions of the rules, the upstream headers, the decision fields and the expressions of the custom metrics. It reads the file of every [set](./configuration.md#sets) and every [database](./configuration.md#enrichment), and the files of [`server.tls`](./configuration.md#server-tls), then prints `configuration valid`. It opens no socket:

```text
configuration valid
```

An invalid configuration, or a file that is missing or invalid, prints its first error on standard error and exits with status 2:

```text
tessera: policy.default_action (line 2, column 19): expected allow or deny
```

```text
tessera: sets.partners.file (line 9, column 11): line 12 of the file: the value has a control character
```

```text
tessera: enrichment.geo.database (line 3, column 15): the file is not a valid MMDB database
```

```text
tessera: server.tls.key_file (line 4, column 15): the private key does not match the certificate
```

```text
tessera: sets.stores.file (line 9, column 11): line 3, column 88 of the file: feature 3, polygon 1, ring 2: the ring is not closed: its last position differs from its first
```

[Error messages](./configuration.md#error-messages) describes their form.

A warning is a problem that does not make the configuration invalid. `tessera config validate` prints each warning on standard error, in the order of the file, then `configuration valid` on standard output, and exits with status 0. The warnings are:

- a set or a database that no rule, [upstream header](./configuration.md#upstream-headers), [decision field](./configuration.md#log-decision-fields) or [custom metric](./configuration.md#metrics-custom) reads, which tessera loads and checks all the same;
- the analysis of the user-agent header, [`enrichment.user_agent`](./configuration.md#enrichment-user-agent), when none of them reads `ua`;
- a custom metric label whose value can be an attribute that clients choose, as [`metrics.custom.<name>.labels`](./configuration.md#metrics-custom-name-labels) describes;
- a certificate of [`server.tls`](./configuration.md#server-tls) that has expired, or that is not valid yet.

For example:

```text
tessera: warning: sets.office (line 3, column 3): the set is not used by any rule, upstream header, decision field or custom metric
tessera: warning: enrichment.asn (line 9, column 3): the database is not used by any rule, upstream header, decision field or custom metric
tessera: warning: enrichment.user_agent (line 11, column 3): the enrichment is not used by any rule, upstream header, decision field or custom metric
tessera: warning: metrics.custom.geo_decisions.labels.host (line 21, column 15): the label reads request.host, whose values clients choose: only max_series bounds its series
```

With custom metrics, `tessera config validate` prints on standard output, after the warnings and before `configuration valid`, the largest number of series of each metric, its [`max_series`](./configuration.md#metrics-custom-name-max-series), in the order of the names, then their sum, the largest number of series that the custom metrics add to `/metrics`. For `custom-metrics.yaml` of [Custom metrics](#custom-metrics):

```text
tessera_x_asn_denials_total: at most 2000 series
tessera_x_geo_decisions_total: at most 5000 series
custom metrics: at most 7000 series
configuration valid
```

`tessera serve` writes the same warnings as [`config_warning`](./logs.md#config-warning) events.

The output of `tessera config validate`, its warnings included, is not part of the [public interface](./versioning.md#public-interface): a new release can change its text. Its exit status is part of it.

## `tessera config print`

```sh
tessera config print --config config.yaml
```

Reads and checks the [selected file](#configuration-file) like `tessera config validate`, without reading the set, database and certificate files or printing the warnings, then prints the configuration as YAML, with every default applied and the keys in the order of the [configuration reference](./configuration.md). For a file that sets only `policy.default_action`:

```text
server:
  listen: :9001
  max_connections: 1024
  max_concurrent_streams: 1024
  max_connection_age: 0s
  drain_delay: 5s
  shutdown_timeout: 20s
admin:
  listen: :9090
log:
  level: info
  format: logfmt
  decisions: deny
  decision_fields: {}
client_ip:
  from: peer
secret_headers: []
enrichment: {}
sets: {}
policy:
  mode: enforce
  default_action: deny
  deny_response:
    status: 403
    body: ""
    headers: {}
  rules: []
upstream:
  headers: {}
metrics:
  custom: {}
```

- A value that contains an [environment variable substitution](./configuration.md#environment-variables) is printed as `'[REDACTED]'`.
- A literal `${` in a value is printed as `$${`, so that the value reads back as written.
- Durations are printed in a normal form: `90s` is printed as `1m30s`, `30m` as `30m0s`, and `500ms` as `500ms`.
- A relative socket path in `server.listen` is printed as an absolute path.
- `server.tls` and its `client_ca_file` show only when the file writes them. Their relative paths are printed as absolute paths, and `min_version` in quotes, such as `"1.2"`.
- `client_ip` shows the keys of its source only: `client_ip.from`, with `client_ip.header` or `client_ip.trusted_hops` when the source has one.
- `enrichment` shows only the databases that the file configures, each with its `database`, whose relative path is printed as an absolute path, and its `refresh`.
- The sets are sorted by name. Each shows the keys of its source only: `type`, `values` and `max_entries` for a set of values, and every key but `values` for a set with a file, whose relative path is printed as an absolute path. A value of `values` is printed as a string, `"64496"` for the integer `64496`.
- Each rule shows `name`, `description`, `action`, `mode` and `when`, in this order and with their defaults, and its `response` with only the keys that the file writes: the others come from `policy.deny_response`.
- The decision fields and the upstream headers are sorted by their names, which keep the case of the file.
- The custom metrics are sorted by name, each with `description`, `when`, with their defaults, `labels`, sorted by name, and `max_series`.

The output is meant for reading. Because of the redacted values, it is not always a valid configuration. It is not part of the [public interface](./versioning.md#public-interface): a new release can change its form.

## `tessera version`

```sh
tessera version
tessera version --output json
```

Prints the build information of the binary:

```text
tessera {{VERSION}} (revision 3c9d5e8f6a7b4c2d1e0f9a8b7c6d5e4f3a2b1c0d; go1.27.4; built 2026-11-21T10:15:00Z)
```

```json
{"version":"{{VERSION}}","revision":"3c9d5e8f6a7b4c2d1e0f9a8b7c6d5e4f3a2b1c0d","go_version":"go1.27.4","build_time":"2026-11-21T10:15:00Z"}
```

| JSON field | Content |
| --- | --- |
| `version` | The release, without a leading `v`. `dev` for a binary not built for a release. |
| `revision` | The commit the binary was built from. `unknown` when the build does not set it. |
| `go_version` | The Go version that compiled the binary. |
| `build_time` | The date of that commit, in UTC. Absent when the build does not set it, and then the text form has no `built` part. |

The JSON form is one object on one line. Neither form is part of the [public interface](./versioning.md#public-interface): a new release can add fields or change their form. An `--output` value other than `text` or `json` fails with `invalid --output; want text or json` and exit status 2.

## `tessera` and `tessera help`

```sh
tessera
tessera help config validate
```

`tessera`, `tessera --help` and `tessera help` print the general help. `tessera help <command>` prints the help of a command, like `tessera <command> --help`. An unknown command after `help` fails with `unknown command; see tessera --help` and exit status 2. `tessera config` without a subcommand prints the help of `config`.
