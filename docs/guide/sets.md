---
description: "Declare tessera sets, use them in rules, match locations in geographic areas, update set files safely, and choose what an unavailable set answers."
---

# Use sets

A set is a named list of networks, autonomous system numbers, strings or geographic areas, kept apart from the **tessera** rules that read it. Declare sets, use them in rules, and update their files while tessera runs, without a restart.

Rules look a value up in a set, such as the client address or its autonomous system ([How tessera works](./how-tessera-works.md#sets)). The [configuration reference](../reference/configuration.md#sets) describes every key.

## Declare a set

Each key of [`sets`](../reference/configuration.md#sets) is the name of a set, with its [type](../reference/configuration.md#sets-name-type) and one source:

- [`values`](../reference/configuration.md#sets-name-values) writes the values in the configuration file. Use it for short lists that change with the configuration, such as the networks of an office.
- [`file`](../reference/configuration.md#sets-name-file) reads them from a file, one value per line, or, for an area set, its polygons from a GeoJSON document. Use it for lists that change on their own, such as networks blocked during an incident, or that another system writes.

```yaml [config.yaml]
sets:
  office:
    type: cidr
    values:
      - 203.0.113.0/24
      - 2001:db8:cafe::/48
  blocked:
    type: cidr
    file: blocked.txt
```

```text [blocked.txt]
# Networks blocked during an incident.
198.51.100.0/24
2001:db8:bad::/48
192.0.2.66          # one address
```

A relative path is relative to the directory of the configuration file. tessera reads every set before it opens its listeners. A missing file or an invalid line stops the startup, with an error that names the key and the line in the file. Run [`tessera config validate`](../reference/cli.md#tessera-config-validate) to check the configuration and its files without starting.

## Use a set in a rule

A condition reads the set `blocked` as `sets.blocked`, and looks a value up with [`contains`](../reference/expressions.md#sets). The argument has the type of the set:

| Set type | Argument | Example |
| --- | --- | --- |
| `cidr` | An address, such as `client.ip` | `sets.blocked.contains(client.ip)` |
| `asn` | An `int`, such as [`asn.number`](../reference/expressions.md#asn) | `sets.hosting.contains(asn.number)` |
| `string` | A `string`, such as `request.host` | `sets.internal_hosts.contains(request.host)` |
| `area` | The location of the client, `geo.location` ([Match a location in an area](#match-a-location-in-an-area)) | `sets.cities.contains(geo.location)` |

```yaml [config.yaml]
sets:
  blocked:
    type: cidr
    file: blocked.txt
  office:
    type: cidr
    values: [203.0.113.0/24]
  internal_hosts:
    type: string
    values: [admin.example.com, grafana.example.com]
policy:
  default_action: allow
  rules:
    - name: blocked-networks
      action: deny
      when: sets.blocked.contains(client.ip)
    - name: internal-hosts
      action: deny
      when: sets.internal_hosts.contains(request.host) && !sets.office.contains(client.ip)
```

A decision reads every set as it was when the decision started. A file that changes during a decision does not change it.

## Match a location in an area

An area set holds polygons, read from a GeoJSON document. A rule looks the location of the client address up in them with `sets.<name>.contains(geo.location)`. Use it for a region that no country or subdivision describes, such as the cities of your offices.

The location comes from the database of [`enrichment.geo`](../reference/configuration.md#enrichment-geo). Configure it with a database that has locations, such as GeoLite2 City ([Choose the databases](./enrichments.md#choose-the-databases)).

Declare the set with `type: area` and a `file`. An area set has no `values`:

<<< @/examples/area.yaml{yaml}

The file is a GeoJSON document, as map tools such as QGIS export it. It holds one of:

- a `FeatureCollection` of features whose geometries are a `Polygon` or a `MultiPolygon`;
- a single `Feature`, `Polygon` or `MultiPolygon`.

A position is a longitude, then a latitude, and each ring ends with its first position. These areas are Rome and Milan, inside their ring roads, drawn with a few vertices each:

<<< @/examples/cities.geojson{json}

A location is in an area when it is inside the exterior ring of a polygon and outside each of its holes. A location exactly on an edge can be inside or outside. [`sets.<name>.file`](../reference/configuration.md#sets-name-file) lists the rules that tessera checks in the document. An invalid document stops the startup, as an invalid line does, with the line and the column of the problem in the file.

::: tip Draw large areas, with few vertices
A geolocation database places an address approximately: often at the center of its city or its region, and sometimes many kilometers away from the client. Draw areas no smaller than a city. Simplify their polygons to the vertices that the rule needs, with the simplification tool of your map editor: a boundary drawn to the meter adds vertices that an approximate location cannot use.
:::

An area that crosses the antimeridian, longitude 180, is two polygons, one on each side, such as the two polygons of a `MultiPolygon`. tessera rejects a ring whose consecutive positions are more than 180 degrees of longitude apart.

::: danger An address without a location is in no area
The record of an address has no location when the database places it only in a country, or when the database does not have the address. Then `geo.location` is absent, and `contains` answers `false`, without an error. A `deny` rule on an area does not deny such an address, and an `allow` rule does not allow it.

To decide on these addresses, write a rule on `!has(geo.location)` before the rule on the area, as `no-location` does above in `audit` mode. Without a client address, the condition is indeterminate, as every condition that reads `geo` is.
:::

## Update the file of a set

Write the new content to a temporary file in the same directory, then rename it over the set file:

```sh
cp blocked.txt blocked.txt.new
echo '203.0.113.99' >> blocked.txt.new
mv blocked.txt.new blocked.txt
```

At its next check, `tessera serve` uses the new content, without a restart, and logs a [`set_loaded`](../reference/logs.md#set-loaded) event with the new number of entries:

```text
ts=2026-11-30T16:07:24.724Z level=info msg=set_loaded set=blocked set_type=cidr set_source=file entries=4 duration_ms=1.625
```

A rename replaces the file at once: a check sees either the old file or the new one, whole. Editors that save to a new file and rename it work the same way.

tessera checks each set file every [`sets.<name>.refresh`](../reference/configuration.md#sets-name-refresh). A check reads the state of the file. It reads the content when the file has changed, or was modified too recently to trust its state.

New content that is invalid changes nothing: tessera keeps the copy in use, counts the check in [`tessera_set_refreshes_total`](../reference/metrics.md#tessera-set-refreshes-total) with `result="rejected"`, and reports it with [`set_load_failed`](../reference/logs.md#set-load-failed).

::: warning A file written in place can be read empty or half written
A program that writes the file in place first empties the file, then writes it: `cp` over `blocked.txt`, a shell redirection `> blocked.txt`, or an editor that saves into the same file. A check at that moment reads part of the new content, or none. For a file of values, one per line:

- a file of 0 bytes is a valid, empty set: tessera applies it until the next check, `refresh` later, and for that time a block list denies nothing;
- a file cut at the end of a line is valid too: until the next check, tessera uses the values read, and the rest are missing from the set;
- a file cut in the middle of a line usually has an invalid last line: the check rejects it, and a later check reads the whole file.

The GeoJSON document of an area set, empty or cut, is invalid: the check rejects it, and a later check reads the whole document.

Write a temporary file and rename it over the set file, as above.
:::

tessera tells a changed file from the same one by its device, inode, size and modification time. It also reads a recently modified file again at each check. A rewrite of the same size in place is then seen, even on a file system that records the modification time to the second. A program that writes new content of the same size in place, then sets the modification time back to an old one, hides the change: rename a new file instead.

## Read a set from a Kubernetes ConfigMap

Mount the ConfigMap as a volume, and point [`sets.<name>.file`](../reference/configuration.md#sets-name-file) at the file in the mount:

```yaml [deployment.yaml]
spec:
  containers:
    - name: tessera
      volumeMounts:
        - name: sets
          mountPath: /etc/tessera/sets
          readOnly: true
  volumes:
    - name: sets
      configMap:
        name: tessera-sets
```

```yaml [config.yaml]
sets:
  blocked:
    type: cidr
    file: /etc/tessera/sets/blocked.txt
```

In the volume, each file is a symbolic link to `..data/<name>`, and `..data` is a link to a directory of the current version. When the ConfigMap changes, the kubelet writes the new version to a new directory, and replaces the link `..data` at once. tessera follows the links, and sees the new file at its next check after the kubelet has updated the volume. A change to another file of the ConfigMap leaves this file with the same content: tessera keeps its copy, and writes no event.

::: warning A `subPath` mount never updates
The kubelet does not update a file mounted with `subPath`: tessera keeps reading the content it had when the container started. Mount the whole ConfigMap, as above.
:::

## Choose what an unavailable set answers

By default, a set read from a file is never unavailable. When its file disappears or becomes invalid, tessera keeps the last copy it loaded, for as long as it runs.

[`sets.<name>.max_staleness`](../reference/configuration.md#sets-name-max-staleness) limits the age of that copy. Once the last successful check of the file is older than `max_staleness`, the set is unavailable, until a check succeeds again. The age grows only while the checks fail. Choose a value several times `refresh`, and longer than the time you need to repair the file: with `refresh: 10s`, `max_staleness: 5m` makes a set unavailable five minutes after its last successful check.

[`sets.<name>.on_unavailable`](../reference/configuration.md#sets-name-on-unavailable) sets what `contains` answers on an unavailable set:

| `on_unavailable` | `contains` | Use it for |
| --- | --- | --- |
| `fail`, the default | Fails: the condition is indeterminate, with the cause `set_unavailable`. | A list whose loss must not let requests through, such as a block list. |
| `match` | Answers `true`. | A block list for which you prefer to deny everyone rather than let a blocked client through. |
| `no_match` | Answers `false`. | A list whose loss can be ignored, such as networks to watch in a rule in `audit` mode. |

::: danger The default denies the requests that depend on an unavailable set
With `on_unavailable: fail`, a condition that depends on an unavailable set is indeterminate:

- a `deny` rule whose condition depends on the set denies every request that reaches it;
- an `allow` rule whose condition depends on the set does not match, so a later rule or the default action decides.

Requests that the set would have let through are denied, with `reason=error` in [`decision`](../reference/logs.md#decision) ([Indeterminate conditions](../reference/expressions.md#indeterminate-conditions)). `&&` and `||` still decide without the set when their other operand is enough.
:::

The metrics and the events warn before a set read from a file becomes unavailable, from the first failed check. The metrics of the checks exist only for the sets read from a file, since a set of `values` is never checked again:

- [`tessera_set_refreshes_total`](../reference/metrics.md#tessera-set-refreshes-total) grows with `result="rejected"` or `result="error"` at each failed check, and [`set_load_failed`](../reference/logs.md#set-load-failed) reports the first one;
- `time() - tessera_set_last_refresh_success_timestamp_seconds` is the age of the copy, which grows towards `max_staleness`;
- [`tessera_set_available`](../reference/metrics.md#tessera-set-available) becomes `0`, and [`set_unavailable`](../reference/logs.md#set-unavailable) is logged, when the set becomes unavailable; [`set_available`](../reference/logs.md#set-available) is logged when it is available again.

[Monitor with Prometheus](./monitoring.md#alerts) has alerting rules on these metrics.

## Verify it

[`tessera eval`](../reference/cli.md#tessera-eval) shows how the rules decide a request, with the sets of the configuration. `--set` replaces the content of a set for the evaluation, without reading its file, so you can try the content of a file before you write it. With the configuration of [Use a set in a rule](#use-a-set-in-a-rule):

```sh
tessera eval --config config.yaml --set blocked=198.51.100.0/24,203.0.113.99 --ip 203.0.113.99
```

```text
client.ip  203.0.113.99

blocked-networks  true -> deny

decision: deny (rule blocked-networks, reason rule)
response: status 403
```

Without `--set`, tessera reads `blocked.txt`, which does not hold `203.0.113.99`, and the default action allows the request.

`--set blocked=` makes the set empty, and `--set cities=` makes an empty area, which contains no location: an area set takes no other values. [Sets](../reference/cli.md#sets) in the CLI reference has more examples.

## Next steps

- [Enrich requests](./enrichments.md): the autonomous system and the location that `asn` sets and area sets look up.
- [Shape responses and logs](./responses-and-logs.md): what a denied client gets, and what tessera logs.
- [Monitor with Prometheus](./monitoring.md): alerts on set checks that fail and on sets that become unavailable.
