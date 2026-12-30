---
description: "Every key of the tessera configuration file, with its type, default and allowed values, and how the file is read."
---

# Configuration reference

**tessera** reads its configuration from one YAML file. This page describes how the file is read, and lists every key with its type, default and allowed values. The configuration file is part of the [public interface](./versioning.md#public-interface). The [CLI reference](./cli.md) describes the commands that read it.

For AI coding agents, the site publishes `https://gtriggiano.github.io/tessera/llms.txt`: an index of these pages, each available as Markdown.

## JSON Schema

tessera publishes a JSON Schema of the configuration file. Name it in a comment on the first line of your file, and an editor with the YAML language server completes the keys and marks the errors as you type. The smallest valid configuration, with that comment:

<<< @/examples/minimal.yaml{yaml}

- The schema of the latest release is at `https://gtriggiano.github.io/tessera/config.schema.json`.
- The schema of each minor version is at `https://gtriggiano.github.io/tessera/v<major>.<minor>/config.schema.json`.

The schema does not check the rules between two keys, nor values that contain `${NAME}`. `tessera config validate` checks them.

## Loading

### The file

- The command line selects the file: see [Configuration file](./cli.md#configuration-file) in the CLI reference. tessera reads it once.
- The file is a regular file of at most 1 MiB, and holds exactly one YAML document, whose root is a mapping. An empty file, or one with only comments, is an error.

### Format

- Keys are plain strings. A key that this page does not list, and a key repeated in the same mapping, are errors.
- YAML aliases (`*name`), merge keys (`<<`) and custom tags (`!tag`) are errors, so anchors (`&name`) have no use. Standard tags such as `!!str` are accepted when they match the type of the key.
- An explicit null (`key: null`, `key: ~`, or `key:` without a value) is an error. Omit the key to use its default.
- Values are not converted between types:

| Type | Accepted | Rejected |
| --- | --- | --- |
| string | A YAML string. Quote a value that YAML reads as another type: `"8080"`. | `8080` (an integer), `true` (a boolean) |
| integer | A decimal YAML integer, without a sign other than `-` and without leading zeros. | `0x10`, `1_000`, `+5`, `007`, `1.0`, `"16"` |
| duration | A string of decimal numbers, each followed by a unit: `ns`, `us` (or `µs`), `ms`, `s`, `m` or `h`. Fractions (`1.5s`, `.5s`) and a leading sign are accepted, and units combine: `1h30m`. Write zero as `0s`. | `5`, `"0"`, `1d` |
| expression | A string that holds an expression of the [expression language](./expressions.md). Write it in a literal block (`\|`), which YAML never reads otherwise, or in quotes, when YAML would read it as something else: when it starts with a character that YAML reserves (`!`, `&`, `*`, `\|`, `>`, `'`, `"`, `%`, `@`, a backtick, `#`, `,`, `[`, `]`, `{`, `}`, or `-`, `?` or `:` followed by a space), when it contains `: ` or ` #`, or when it is `true` or `false`. | `true` (a boolean), `!has(client.ip)` (a tag) |
| list | A YAML sequence of mappings. | A mapping, a string |
| list of values | A YAML sequence of strings; in an `asn` set, of strings and integers. | A mapping, a string |
| list of strings | A YAML sequence of strings. | A mapping, a string, an item that is not a string |
| mapping of strings | A YAML mapping from strings to strings. | A list, a value that is not a string |
| mapping of expressions | A YAML mapping from names to expressions, each written as an expression. | A list, a value that is not a string |
| mapping of mappings | A YAML mapping from names to mappings. | A list, a value that is not a mapping |

No key accepts a negative duration.

### Environment variables

`${NAME}` in a string or duration value is replaced with the value of the environment variable `NAME`. `NAME` starts with a letter or an underscore, followed by letters, digits or underscores.

```yaml [config.yaml]
log:
  level: ${LOG_LEVEL:-info}
```

- `${NAME:-default}` inserts `default` when `NAME` is not set or is empty. The default is inserted as written: it cannot contain `}`, and it is not substituted again.
- `$${` writes a literal `${`. Any other `$` is kept as written: `$HOME` stays `$HOME`, and `$$` stays `$$`.
- A variable that is not set, without a default, is an error that names the variable. A variable set to the empty string inserts an empty string. An unclosed `${` and an invalid name are errors.
- Substitution applies to values only, not to keys or integers.
- It happens after YAML parsing: the inserted text is never read as YAML, and is checked as the value of the key.
- A substitution in an expression becomes part of the expression, which tessera then compiles. Substitute there only values without quotes or backslashes.
- `tessera config print` shows every value that contains a substitution as `[REDACTED]`, even when the substitution inserted its default. [`tessera eval`](./cli.md#the-output) shows them as `[REDACTED]` in the descriptions of the rules, the responses and the upstream headers.

### Relative paths

A relative path is relative to the directory of the configuration file, not to the working directory. The paths are:

- the socket in [`server.listen`](#server-listen);
- the files of the listener's TLS, [`server.tls.cert_file`](#server-tls-cert-file), [`server.tls.key_file`](#server-tls-key-file) and [`server.tls.client_ca_file`](#server-tls-client-ca-file);
- the database files, [`enrichment.geo.database`](#enrichment-geo-database) and [`enrichment.asn.database`](#enrichment-asn-database);
- the set files, [`sets.<name>.file`](#sets-name-file).

### Error messages

An invalid configuration stops the command with exit status 2. The message names the key and, when the key is in the file, its position; an error about the whole file names `configuration` or `configuration file` instead of a key:

```text
tessera: server.drain_delay (line 3, column 16): expected a duration with units, such as 5s
```

- tessera reports the first error it finds.
- A required key that is missing has the position of the nearest block that is in the file, or no position: `policy.default_action: required`.
- A YAML syntax error reports the line where the parser stopped, which can be before the mistake, with column 1: `configuration (line 2, column 1): invalid YAML syntax`. Some syntax errors, such as invalid UTF-8, have no line: `configuration: invalid YAML syntax`.
- An unknown key is reported by its path, unless it is not a lowercase name of letters, digits and underscores: then it is reported as `<unknown>`.
- The path of an item of a list has its index, from 0: `policy.rules[2].name`. An error about a key of a mapping of strings or of expressions, such as a header name, names the mapping and has the position of the key. An error in an expression of a mapping of expressions names the mapping too, such as `upstream.headers`, and has the position of the error in the expression.
- The path of a key of a set has the name of the set: `sets.partners.file`. An invalid set name is reported as `sets`, at the position of the name. The same holds for a custom metric: `metrics.custom.denials.max_series`, and `metrics.custom` for an invalid name.
- A required key of a block that the file writes, such as `enrichment.geo.database`, has the position of the key of the block when it is missing.
- Messages never repeat a configured value. They name keys, and the variable of a failed substitution. The one exception is an error in an expression, which can name an identifier or a type of the expression, such as `undefined field 'hots'`, but never a literal of it: a syntax error has only its position (see [`policy.rules[].when`](#policy-rules-when)).

## `server`

**Type:** mapping\
**Default:** `{}`

The gRPC listener for Envoy. The [gRPC API reference](./grpc-api.md) describes what it serves.

| Key | Type | Default | Allowed |
| --- | --- | --- | --- |
| [`server.listen`](#server-listen) | string | `":9001"` | `host:port`, or `unix:` followed by a path |
| [`server.max_connections`](#server-max-connections) | integer | `1024` | `1` to `65536` |
| [`server.max_concurrent_streams`](#server-max-concurrent-streams) | integer | `1024` | `1` to `4294967295` |
| [`server.max_connection_age`](#server-max-connection-age) | duration | `0s` | zero or positive |
| [`server.drain_delay`](#server-drain-delay) | duration | `5s` | zero or positive |
| [`server.shutdown_timeout`](#server-shutdown-timeout) | duration | `20s` | positive |
| [`server.tls`](#server-tls) | mapping | none |  |
| [`server.tls.cert_file`](#server-tls-cert-file) | string | required | nonempty; a path |
| [`server.tls.key_file`](#server-tls-key-file) | string | required | nonempty; a path |
| [`server.tls.client_ca_file`](#server-tls-client-ca-file) | string | none | nonempty; a path |
| [`server.tls.min_version`](#server-tls-min-version) | string | `"1.2"` | `"1.2"`, `"1.3"` |

### `server.listen`

**Type:** string\
**Default:** `":9001"`\
**Allowed:** `host:port`, or `unix:` followed by a path

The address of the gRPC listener for Envoy.

- `host:port` listens on TCP. The host is empty, for every address, an IP address, such as `127.0.0.1` or `[::1]`, or a DNS name, such as `localhost`. A name whose last label is all digits, such as `127.1`, is an error: write the address in full. The port is a decimal number from `1` to `65535`, without a sign or leading zeros.
- `unix:` followed by a path listens on a Unix socket: `unix:/run/tessera/grpc.sock`. A relative path is [relative to the configuration file](#relative-paths). The path has no control characters, does not start with `@`, since abstract sockets are not supported, and once absolute is at most 107 bytes long on Linux and 103 on macOS. tessera creates the socket when it starts and removes it when it stops; a file that already exists at the path stops the startup.

On TCP, the address must not compete for a socket with [`admin.listen`](#admin-listen): the two are an error when their ports are equal and their hosts are equal, either host is empty or unspecified (`0.0.0.0`, `::`), or both hosts are loopback (`localhost`, `127.0.0.1`, `::1`).

The default, `:9001`, listens on every interface. Without [`server.tls`](#server-tls), the listener has no TLS and no authentication: let only Envoy reach it (see [The listener](./grpc-api.md#the-listener)).

### `server.max_connections`

**Type:** integer\
**Default:** `1024`\
**Allowed:** `1` to `65536`

The largest number of open connections from Envoy to the gRPC listener, those still in their handshake included. tessera refuses the excess instead of letting it wait: a connection beyond the limit is closed as soon as it is accepted, before any HTTP/2 exchange. Envoy sees the connection close at once and fails the call as it fails any call that cannot reach tessera (see [What Envoy needs](./grpc-api.md#what-envoy-needs)), and [`tessera_grpc_connections_refused_total`](./metrics.md#tessera-grpc-connections-refused-total) counts the refusal.

Envoy opens about one HTTP/2 connection to tessera per worker thread, so a replica of tessera needs about the number of worker threads of all the Envoy instances that reach it, with room for the connections of Envoy instances that start while others stop.

### `server.max_concurrent_streams`

**Type:** integer\
**Default:** `1024`\
**Allowed:** `1` to `4294967295`

The largest number of concurrent calls on one connection from Envoy. tessera announces it to Envoy when the connection opens, and refuses a call beyond it (see [Limits](./grpc-api.md#limits)).

### `server.max_connection_age`

**Type:** duration\
**Default:** `0s`\
**Allowed:** zero or positive

The age at which a connection from Envoy is closed gracefully, so that Envoy opens a new one and the load spreads across replicas. tessera adds a random variation of up to 10%, asks Envoy to close the connection, and lets the calls in progress on it finish. `0s` sets no limit. With [`server.tls`](#server-tls), a connection keeps its certificate while it stays open: the age also bounds how long a replaced certificate stays in use.

### `server.drain_delay`

**Type:** duration\
**Default:** `5s`\
**Allowed:** zero or positive

At shutdown, the time between reporting not ready and closing the gRPC listener. During this time tessera keeps answering on both listeners, so that Envoy and the orchestrator see that it is not ready and stop sending it requests. See [Signals of `serve`](./cli.md#signals-of-serve).

### `server.shutdown_timeout`

**Type:** duration\
**Default:** `20s`\
**Allowed:** positive

At shutdown, the longest time to finish the calls in progress, counted from the end of [`server.drain_delay`](#server-drain-delay). It bounds the admin requests in progress too. When it passes, tessera cancels what is left, closes every connection and exits with status 1.

### `server.tls`

**Type:** mapping\
**Default:** none

TLS on the gRPC listener. Without this block, the listener speaks cleartext HTTP/2. With it, the listener speaks TLS only: a client without TLS fails its handshake. [`server.tls.client_ca_file`](#server-tls-client-ca-file) requires a client certificate from Envoy too, which makes the TLS mutual.

```yaml [config.yaml]
server:
  tls:
    cert_file: /etc/tessera/tls/tls.crt
    key_file: /etc/tessera/tls/tls.key
    client_ca_file: /etc/tessera/tls/ca.crt
policy:
  default_action: deny
```

The listener offers the ALPN protocol `h2`, and accepts only a client that offers it too, as gRPC requires. It resumes no TLS session: every new connection has a full handshake. [Connect Envoy](../guide/connect-envoy.md#encrypt-the-connection-with-tls) shows the settings of Envoy.

`tessera serve` reads the files when it starts, before it opens a socket, and so does `tessera config validate`. A file that cannot be read, or whose content is invalid, is a configuration error. The error names the key and its position, never the path of the file or its content:

```text
tessera: server.tls.key_file (line 4, column 15): the private key does not match the certificate
```

A certificate that has expired, or that is not valid yet, is a warning, at the position of [`server.tls.cert_file`](#server-tls-cert-file): `the certificate has expired` or `the certificate is not valid yet`. tessera starts all the same, and serves the certificate, which Envoy refuses. [`tessera config validate`](./cli.md#tessera-config-validate) prints the warning, and `tessera serve` writes it as a [`config_warning`](./logs.md#config-warning) event.

tessera checks the files again in the handshake of each new connection, without a timer:

- tessera compares the device, the inode, the size and the modification time of each file with those of the version in use. When none changed, the connection gets the certificate in use, and tessera reads nothing.
- When a file changed, tessera reads the files again. Content equal to the content in use changes nothing, and tessera does not parse it. Other content is checked as at startup. Valid content replaces the content in use, atomically, for this connection and the next ones.
- Invalid content, and a file that is missing or cannot be read, leave the certificate, the key and the client certificate authorities in use. tessera does not read a rejected version of the files again until a file changes.
- A file modified less than 2 seconds before tessera read it can change without a new modification time, as a set file can (see [`sets.<name>.refresh`](#sets-name-refresh)). tessera reads such a version again at a new connection, at most once a second, until a read starts 2 seconds after its modification. A change written in place within these 2 seconds reaches new connections within about a second.
- A modification time in the future, from a clock ahead on the machine that writes the files, counts as less than 2 seconds old. tessera reads such files at most once a second, until its own clock passes that time by 2 seconds.
- One connection at a time checks the files. The connections that arrive meanwhile wait for that check, at most 1 second, then get the certificate in use. They read nothing when the files have not changed again.
- A check lasts at most 1 second, the wait included, well within the 5 seconds that a connection has for its handshake. A read of the files that lasts longer fails the check with the problem `reading the file took too long`. The certificate in use stays, and the connection gets it. For the next second, new connections get the certificate in use at once, without a check.
- tessera stops a read between two reads of the volume. It does not bound the description of a file, nor a read that the operating system does not return from. On a volume that does not answer, the handshakes wait for it, and their connections count in [`server.max_connections`](#server-max-connections) until it answers. A handshake that ends after its 5 seconds fails.

[`certificate_loaded`](./logs.md#certificate-loaded) reports a new certificate in use, and [`certificate_load_failed`](./logs.md#certificate-load-failed) a new failure. [`tessera_tls_certificate_not_after_timestamp_seconds`](./metrics.md#tessera-tls-certificate-not-after-timestamp-seconds) has the expiry of the certificate in use. A certificate that tessera reads after the startup is used even when it has expired or is not valid yet: the metric shows its date.

A connection keeps the certificate and the client certificate authorities of its handshake for as long as it is open. Envoy keeps its connections open: set [`server.max_connection_age`](#server-max-connection-age), such as `1h`, so that Envoy opens new connections, which get the files in use.

Replace a file by renaming a new file over it, in the same directory, as a Kubernetes Secret volume does. A file written in place can be read while it is half written: tessera usually rejects it, and reads the file again at the next connection after the write ends. Replace the certificate and the key together. A connection between the two changes finds a key that does not match: tessera keeps the certificate in use, and writes a `certificate_load_failed` event. The second change makes tessera read the files again.

### `server.tls.cert_file`

**Type:** string\
**Default:** required\
**Allowed:** nonempty; a path

The path of the certificate file of the listener, relative to the directory of the configuration file when it is not absolute. The file is a regular file, or a symbolic link to one, of at most 1 MiB. It holds the certificate of the listener in PEM, followed by the intermediate certificates that Envoy needs to verify it. tessera reads the `CERTIFICATE` blocks in order, and skips blocks of other types.

The certificate names the host that Envoy checks, in its subject alternative names. tessera does not check them, nor the dates of the intermediate certificates.

A file of [`server.tls`](#server-tls) that tessera cannot use gives one of these problems, at startup in the configuration error, and later in [`certificate_load_failed`](./logs.md#certificate-load-failed):

| Problem | The file |
| --- | --- |
| `the file does not exist`, `not a regular file`, `the file cannot be opened: permission denied`, `the file cannot be opened`, `the file cannot be read` | Cannot be read. |
| `the file is larger than 1 MiB` | Is larger than the ceiling. |
| `reading the file took too long` | Was not read within the 1 second of a check, the wait for a check in progress included, in the handshake of a new connection. |
| `the file has an incomplete PEM block` | Has a PEM block without its end, such as the last block of a file read while it is written. Text outside the blocks is ignored. |
| `the file has no PEM certificate` | Has no `CERTIFICATE` block: for [`server.tls.cert_file`](#server-tls-cert-file) and [`server.tls.client_ca_file`](#server-tls-client-ca-file). |
| `certificate <n> of the file is not a valid X.509 certificate` | Has a `CERTIFICATE` block that is not a certificate, the `<n>`th of the file, from 1. |

[`server.tls.key_file`](#server-tls-key-file) lists the problems of a key.

### `server.tls.key_file`

**Type:** string\
**Default:** required\
**Allowed:** nonempty; a path

The path of the private key file of the certificate, relative to the directory of the configuration file when it is not absolute. The file is a regular file, or a symbolic link to one, of at most 1 MiB. It holds the key in PEM, not encrypted, in one of these formats:

- PKCS #8, a `PRIVATE KEY` block, as `openssl genpkey` writes it;
- PKCS #1, an `RSA PRIVATE KEY` block;
- SEC 1, an `EC PRIVATE KEY` block.

tessera reads the first block of these types, and skips the others. The key is an RSA, ECDSA or Ed25519 key, the key of the certificate of [`server.tls.cert_file`](#server-tls-cert-file). Beyond the problems of a file that [`server.tls.cert_file`](#server-tls-cert-file) lists, a key gives these:

| Problem | The file |
| --- | --- |
| `the file has no PEM private key` | Has no block of these types. |
| `the private key is encrypted` | Holds an encrypted key, an `ENCRYPTED PRIVATE KEY` block or a block with an encryption header. |
| `the private key is not valid` | Has a block that is not a key of its format. |
| `the private key is of a type that TLS cannot use` | Holds a key that cannot sign, such as an X25519 key. |
| `the private key does not match the certificate` | Holds the key of another certificate. |

### `server.tls.client_ca_file`

**Type:** string\
**Default:** none\
**Allowed:** nonempty; a path

The path of a file of certificate authorities, relative to the directory of the configuration file when it is not absolute. With it, the listener requires a client certificate, and a client without one fails its handshake. The certificate must chain to an authority of the file, through the intermediate certificates that the client presents with it. It must be within its dates, and allow client authentication: an extended key usage of `clientAuth`, or none.

tessera does not read the names of the client certificate. So it accepts every client certificate that an authority of the file signs, with that usage or none. Name an authority that signs only the client certificates of Envoy: one that signs certificates for other workloads lets each of them call tessera.

Without the key, the listener asks for no client certificate. An empty value is an error, so that an environment variable set to the empty string cannot turn the check off.

The file has the format of [`server.tls.cert_file`](#server-tls-cert-file), with its problems: certificates in PEM, at most 1 MiB in all. tessera trusts each certificate of the file as an authority, and checks the file at each new connection, as the other files of [`server.tls`](#server-tls).

### `server.tls.min_version`

**Type:** string\
**Default:** `"1.2"`\
**Allowed:** `"1.2"`, `"1.3"`

The lowest version of TLS that the listener accepts. Write the value in quotes: YAML reads `1.3` without quotes as a number, which is a configuration error.

- `"1.2"` is a minimum: a client that offers TLS 1.3 negotiates TLS 1.3. Envoy offers TLS 1.2 at most toward an upstream unless its configuration says otherwise, so `"1.2"` works with its defaults ([Connect Envoy](../guide/connect-envoy.md#encrypt-the-connection-with-tls)).
- `"1.3"` refuses a client that offers TLS 1.2 at most: its handshake fails.

TLS 1.2, as tessera serves it, uses only ECDHE key exchange, with AES-GCM or ChaCha20-Poly1305. tessera offers no RSA key exchange and no CBC cipher suite.

## `admin`

**Type:** mapping\
**Default:** `{}`

The listener of the health checks and the metrics. The [admin endpoints reference](./admin-endpoints.md) describes what it serves.

| Key | Type | Default | Allowed |
| --- | --- | --- | --- |
| [`admin.listen`](#admin-listen) | string | `":9090"` | `host:port` |

### `admin.listen`

**Type:** string\
**Default:** `":9090"`\
**Allowed:** `host:port`

The address of the admin listener, in the `host:port` form of [`server.listen`](#server-listen). A Unix socket is not allowed.

The default, `:9090`, listens on every interface. The admin endpoints have no authentication: bind the listener to a private address, or restrict it with your network controls (see [Admin endpoints](./admin-endpoints.md)).

## `log`

**Type:** mapping\
**Default:** `{}`

The log events, written to standard output. The [log reference](./logs.md) lists every event, and [Log the decisions](../guide/responses-and-logs.md#log-the-decisions) shows how to choose the `decision` events and their fields.

| Key | Type | Default | Allowed |
| --- | --- | --- | --- |
| [`log.level`](#log-level) | string | `info` | `debug`, `info`, `warn`, `error` |
| [`log.format`](#log-format) | string | `logfmt` | `logfmt`, `json` |
| [`log.decisions`](#log-decisions) | string | `deny` | `none`, `deny`, `all` |
| [`log.decision_fields`](#log-decision-fields) | mapping of expressions | `{}` | at most 32 fields; names of lowercase letters, digits and underscores |

### `log.level`

**Type:** string\
**Default:** `info`\
**Allowed:** `debug`, `info`, `warn`, `error`

The lowest level of the events that are written.

### `log.format`

**Type:** string\
**Default:** `logfmt`\
**Allowed:** `logfmt`, `json`

The format of the events: `logfmt` writes one line of `key=value` pairs per event, `json` one JSON object per line.

### `log.decisions`

**Type:** string\
**Default:** `deny`\
**Allowed:** `none`, `deny`, `all`

The decisions that tessera reports with a [`decision`](./logs.md#decision) event:

| Value | Decisions logged |
| --- | --- |
| `none` | None. |
| `deny` | Every denial, also one that [`policy.mode: audit`](#policy-mode) does not enforce, and every allow in which a rule in `audit` mode with `action: deny` matched. |
| `all` | Every decision. |

[`log.level`](#log-level) applies too: a `decision` event has the level `info` when its action is `allow`, and `warn` when it is `deny`, so `log.level: warn` leaves out the allows.

### `log.decision_fields`

**Type:** mapping of expressions\
**Default:** `{}`\
**Allowed:** at most 32 fields; names of lowercase letters, digits and underscores

Fields that every [`decision`](./logs.md#decision) event adds, from the name of each field to an [expression](./expressions.md#decision-fields) whose result is a string, its value:

```yaml [config.yaml]
enrichment:
  geo:
    database: geo.mmdb
log:
  decisions: all
  decision_fields:
    agent: request.headers["user-agent"]
    country: geo.country.code
```

The fields follow `duration_ms`, in the order of their names (see [`decision`](./logs.md#decision)).

- A name starts with a lowercase letter, followed by lowercase letters, digits and underscores, at most 63 characters, and is not the name of a field of the `decision` event: `ts`, `level`, `msg`, `request_id`, `host`, `method`, `path`, `client_ip`, `action`, `enforced`, `rule`, `reason`, `audit_rules`, `indeterminate_rules`, `error` and `duration_ms`. A field that a later release adds to the `decision` event never makes your configuration invalid: a decision field that you declared with the same name takes precedence over it ([Compatible additions](./versioning.md#compatible-additions)).
- tessera compiles each expression when it reads the configuration, as it compiles a condition (see [`policy.rules[].when`](#policy-rules-when)): its result is a string, such as `string(asn.number)` for a number. An error in it names `log.decision_fields`, at its position in the expression.
- An expression cannot read the query of the request, a [secret header](#secret-headers), nor the map of the headers otherwise than by a literal name, which tessera never logs. The `:path` pseudo-header and the `x-envoy-original-path` header hold the query too: an expression cannot read them either. See [Decision fields](./expressions.md#decision-fields).
- tessera computes the fields only for the events that it writes, those that [`log.decisions`](#log-decisions) and [`log.level`](#log-level) select, after the decision and with what it read: the same sets and databases, and the records of the enrichments that a rule computed.
- A field whose expression fails, such as one that reads a missing header, is empty, and nothing counts or reports the failure. A value longer than 1024 bytes is cut at a character boundary.

## `client_ip`

**Type:** mapping\
**Default:** `{}`

Where tessera reads the address of the client that sent a request. tessera reads it from the one source that [`client_ip.from`](#client-ip-from) selects, and never from another. When that source gives no address, the request has no client address, even when another source has one. Conditions read the address as [`client.ip`](./expressions.md#attributes), absent when the request has none. [Set the client address](../guide/client-address.md) explains which source to choose for where Envoy runs.

| Key | Type | Default | Allowed |
| --- | --- | --- | --- |
| [`client_ip.from`](#client-ip-from) | string | `peer` | `peer`, `header`, `x_forwarded_for` |
| [`client_ip.header`](#client-ip-header) | string | required when `client_ip.from` is `header` | a header name; only when `client_ip.from` is `header` |
| [`client_ip.trusted_hops`](#client-ip-trusted-hops) | integer | required when `client_ip.from` is `x_forwarded_for` | zero or positive; only when `client_ip.from` is `x_forwarded_for` |

### `client_ip.from`

**Type:** string\
**Default:** `peer`\
**Allowed:** `peer`, `header`, `x_forwarded_for`

The source of the client address:

| Value | The client address is |
| --- | --- |
| `peer` | The address of the connection that Envoy received the request on, which Envoy sends in the check request. tessera reads no header. |
| `header` | The value of the header that [`client_ip.header`](#client-ip-header) names. |
| `x_forwarded_for` | An entry of the `X-Forwarded-For` header, counted from the right end: see [`client_ip.trusted_hops`](#client-ip-trusted-hops). |

Each source gives an address in one of these forms, with any spaces or tabs around it:

- an IPv4 or IPv6 address: `203.0.113.10`, `2001:db8::10`;
- an IPv4 address with a port: `203.0.113.10:4711`;
- an IPv6 address in brackets, with or without a port: `[2001:db8::10]`, `[2001:db8::10]:443`.

tessera drops the port, and reads an IPv4-mapped IPv6 address, such as `::ffff:203.0.113.10`, as the IPv4 address `203.0.113.10`. Anything else gives no address, for example an empty value, a host name, `unknown`, an obfuscated identifier such as `_hidden`, the form of the `Forwarded` header `for=203.0.113.10`, an IPv4 address with leading zeros such as `203.0.113.010`, an IPv4 address in brackets, an IPv6 address with a zone such as `fe80::1%eth0`, and the unspecified addresses `0.0.0.0` and `::`.

### `client_ip.header`

**Type:** string\
**Default:** required when `client_ip.from` is `header`\
**Allowed:** a header name; only when `client_ip.from` is `header`

The header that holds the client address, such as `x-client-address`. tessera compares the name without regard to case. The name is an HTTP field name: letters, digits and the characters ``!#$%&'*+-.^_`|~``; a pseudo-header such as `:authority` is an error.

The header holds exactly one address, in a form that [`client_ip.from`](#client-ip-from) lists. A header that is missing or empty gives no client address, and so does a header that a request repeats: Envoy joins the values of a repeated header with commas, and a list is not one address.

::: danger Trust only a header that a proxy sets
tessera takes the address in the header as it arrives. Name a header that Envoy, or a proxy in front of Envoy that every request passes through, sets on every request, replacing any value that the client sent. A header that the client can write lets the client choose its address.
:::

### `client_ip.trusted_hops`

**Type:** integer\
**Default:** required when `client_ip.from` is `x_forwarded_for`\
**Allowed:** zero or positive; only when `client_ip.from` is `x_forwarded_for`

The number of entries at the right end of `X-Forwarded-For` that proxies you trust appended after the client address. tessera splits the header at its commas, skips this number of entries from the right end, and reads the next entry; it never reads the entries further left, which the client can write. `0` reads the last entry.

With `trusted_hops: 1`, the header `192.0.2.66, 203.0.113.10, 198.51.100.5` gives the client address `203.0.113.10`.

A header that is missing, or that has no more than `trusted_hops` entries, gives no client address, and so does an entry in that position that is not an address in a form that [`client_ip.from`](#client-ip-from) lists: tessera does not look for another entry. A request with several `X-Forwarded-For` headers has one list, since Envoy joins their values with commas.

## `secret_headers`

**Type:** list of strings\
**Default:** `[]`\
**Allowed:** at most 64 headers; header names, not `authorization`, `proxy-authorization` or `cookie`

The headers of a request whose values are secret, such as an API key, in addition to `authorization`, `proxy-authorization` and `cookie`, which are always secret:

```yaml [config.yaml]
secret_headers:
  - x-api-key
  - x-session-token
```

tessera reads a secret header as any other: conditions and [upstream headers](#upstream-headers) read its value. Its value is kept out of what tessera writes:

- a [decision field](#log-decision-fields) cannot read it, so a [`decision`](./logs.md#decision) event never holds it, and no other event does either (see [What is never logged](./logs.md#what-is-never-logged));
- the expressions of a [custom metric](#metrics-custom) cannot read it either, so no label of a metric holds it;
- [`tessera eval`](./cli.md#the-output) shows its value as `[REDACTED]`, and the value of an upstream header whose expression reads it too.

Only the value of the header is secret: what tessera derives from it is not. With `user-agent` in `secret_headers`, the attributes of [`ua`](./expressions.md#ua), which tessera derives from that header, stay readable everywhere: a decision field can read them, so a `decision` event can hold them, and `tessera eval` shows them as they are.

A name is an HTTP field name, in any case: letters, digits and the characters ``!#$%&'*+-.^_`|~``. Each problem is an error at the position of the item, which never repeats the name: `expected a header name`; `this header is always secret` for `authorization`, `proxy-authorization` and `cookie`; `the same header twice`, and `the same header twice, in different cases` for two names that differ only in case; `more than 64 headers`.

## `enrichment`

**Type:** mapping\
**Default:** `{}`

The enrichments describe the client address and the client software. The attributes [`geo`](./expressions.md#geo) and [`asn`](./expressions.md#asn) read databases, which describe the client address. The attribute [`ua`](./expressions.md#ua) reads the analysis of the user-agent header, which describes the client software. The databases are files in the MaxMind DB format (MMDB), from MaxMind or from another provider that writes the same schema:

- [`enrichment.geo`](#enrichment-geo) is a database with the schema of GeoIP2 or GeoLite2 City or Country;
- [`enrichment.asn`](#enrichment-asn) is a database with the schema of GeoLite2 ASN.

[`enrichment.user_agent`](#enrichment-user-agent) has no file. [Enrich requests](../guide/enrichments.md) shows how to get the files, keep them up to date and use the enrichments.

```yaml [config.yaml]
enrichment:
  geo:
    database: geo.mmdb
  asn:
    database: asn.mmdb
  user_agent: {}
policy:
  default_action: deny
  rules:
    - name: hosting-networks
      action: deny
      when: asn.number in [64500, 64501]
    - name: bots
      action: deny
      when: ua.is_bot
    - name: european-union
      action: allow
      when: geo.country.in_eu
```

Each block is absent by default. Without it, its attribute does not exist, and a condition that reads it is a configuration error, at the position of the attribute. Without `enrichment.geo`, the file above stops with:

```text
tessera: policy.rules[2].when (line 16, column 13): geo is not available: the configuration has no enrichment.geo
```

A database that no rule, [upstream header](#upstream-headers), [decision field](#log-decision-fields) or [custom metric](#metrics-custom) reads is read and checked all the same, and `tessera config validate` warns about it (see [`tessera config validate`](./cli.md#tessera-config-validate)); it warns about `enrichment.user_agent` too when nothing reads `ua`. While it runs, `tessera serve` checks each database file every [`enrichment.geo.refresh`](#enrichment-geo-refresh) or [`enrichment.asn.refresh`](#enrichment-asn-refresh), and replaces the copy in use when the file has new valid content.

| Key | Type | Default | Allowed |
| --- | --- | --- | --- |
| [`enrichment.geo`](#enrichment-geo) | mapping | none |  |
| [`enrichment.geo.database`](#enrichment-geo-database) | string | required | nonempty; a path |
| [`enrichment.geo.refresh`](#enrichment-geo-refresh) | duration | `1m` | positive; at least `1s` |
| [`enrichment.asn`](#enrichment-asn) | mapping | none |  |
| [`enrichment.asn.database`](#enrichment-asn-database) | string | required | nonempty; a path |
| [`enrichment.asn.refresh`](#enrichment-asn-refresh) | duration | `1m` | positive; at least `1s` |
| [`enrichment.user_agent`](#enrichment-user-agent) | mapping | none |  |
| [`enrichment.user_agent.cache_entries`](#enrichment-user-agent-cache-entries) | integer | `10000` | `0` to `1000000`; `0` disables the cache |

### Database files

The files of [`enrichment.geo.database`](#enrichment-geo-database) and [`enrichment.asn.database`](#enrichment-asn-database) follow the same rules. A path is relative to the directory of the configuration file when it is not absolute. The file is a regular file, or a symbolic link to one, of at most 512 MiB. Its format is MaxMind DB: binary format 2, a tree of IPv4 or of IPv6 addresses, and records of 24, 28 or 32 bits.

tessera reads each database whole into memory when `tessera serve` starts, before it opens a socket, and so do `tessera config validate` and `tessera eval`. A database takes about the memory of its file. While tessera reads a new version of the file, the copy in use and the new one are both in memory.

A file that tessera cannot use is a configuration error at startup. The error names the key and its position, never the path of the file:

```text
tessera: enrichment.geo.database (line 3, column 15): the file is not a valid MMDB database
```

After startup, [`database_load_failed`](./logs.md#database-load-failed) reports such a file. These are the problems of a file:

| Problem | The file |
| --- | --- |
| `the file does not exist`, `not a regular file`, `the file cannot be opened: permission denied`, `the file cannot be opened`, `the file cannot be read` | Cannot be read. |
| `the file is larger than 512 MiB` | Is larger than the ceiling. |
| `the file is not a valid MMDB database` | Is not a database, is a database of another format, or has a search tree or a record that tessera cannot read. |

A file whose records do not have the schema of its key gives the problem that [`enrichment.geo.database`](#enrichment-geo-database) or [`enrichment.asn.database`](#enrichment-asn-database) names.

These checks are light. tessera checks the metadata of the database and decodes the records of its first networks, not every record. At least one of these records must have a key of the schema of the database. So a database of the other kind, such as an ASN file configured as `enrichment.geo`, is rejected, instead of answering that it has no address. A record that tessera cannot decode when a condition reads it makes the condition indeterminate, with the cause `database_error` (see [Indeterminate conditions](./expressions.md#indeterminate-conditions)).

### `enrichment.geo`

**Type:** mapping\
**Default:** none

The database that [`geo`](./expressions.md#geo) reads: a database with the schema of GeoIP2 or GeoLite2 City or Country. From the record of the client address, tessera reads the country, whether it is in the European Union, the continent, the subdivisions, the city, the postal code, the time zone and the location. A Country database has no subdivisions, city, postal code, time zone or location. tessera does not check the type of the database that its metadata names: any database with this schema works.

### `enrichment.geo.database`

**Type:** string\
**Default:** required\
**Allowed:** nonempty; a path

The path of the database file of `geo`, with the rules of [Database files](#database-files). A record whose fields have other types than in the schema of GeoIP2 City or Country gives the problem `a record of the database does not have the schema of a GeoIP2 City or Country database`. So do records that tessera checks without any key of this schema, as in a database of the other kind. The keys of this schema are `continent`, `country`, `registered_country`, `represented_country`, `city`, `location`, `subdivisions` and `postal`.

tessera decodes at most 16 subdivisions of a record. A record with more cannot be decoded, so a condition that reads it is indeterminate ([Database files](#database-files)). Among the records that tessera checks when it reads the database, such a record makes the whole database invalid.

### `enrichment.geo.refresh`

**Type:** duration\
**Default:** `1m`\
**Allowed:** positive; at least `1s`

How often tessera checks the file of the database, counted from the end of the previous check. tessera starts the checks once it is ready, and the first comes `refresh` later. A check works as for a set file, which [`sets.<name>.refresh`](#sets-name-refresh) describes: a file that is unchanged is not read again, and a file with new content is read whole and checked as at startup.

- Valid content that differs from that of the copy in use replaces the copy, atomically: the decisions in progress finish with the copy they had, and the next decisions read the new one, without a restart.
- Content equal to that of the copy in use changes nothing.
- Invalid content, a database of the other kind, and a file larger than 512 MiB, reject the file, and the copy in use stays; tessera does not read that version of the file again until it changes.
- A file that does not exist, cannot be opened or read, or is not a regular file fails the check, and the copy in use stays.

A database has no limit of age and is never unavailable: once loaded at startup, the last valid copy stays in use until a new one replaces it. [`tessera_enrichment_database_refreshes_total`](./metrics.md#tessera-enrichment-database-refreshes-total) counts every check by its result, and the events [`database_loaded`](./logs.md#database-loaded) and [`database_load_failed`](./logs.md#database-load-failed) report a new copy and a new failure. Replace the file by renaming a new file over it, in the same directory. A file written in place can be read while it is half written. tessera usually rejects it. It can accept a file whose end, with the metadata, is already written while the records are not complete. Conditions then fail with `database_error` or read old records, until a later check reads the complete file. A change of the size or of the modification time of the file makes tessera read it again, and so does a version modified less than 2 seconds before tessera read it (see [`sets.<name>.refresh`](#sets-name-refresh)).

### `enrichment.asn`

**Type:** mapping\
**Default:** none

The database that [`asn`](./expressions.md#asn) reads: a database with the schema of GeoLite2 ASN. From the record of the client address, tessera reads the autonomous system number and the name of its organization. tessera does not check the type of the database that its metadata names.

### `enrichment.asn.database`

**Type:** string\
**Default:** required\
**Allowed:** nonempty; a path

The path of the database file of `asn`, with the rules of [Database files](#database-files). A record whose fields have other types than in the schema of GeoLite2 ASN gives the problem `a record of the database does not have the schema of a GeoLite2 ASN database`. So do records that tessera checks without any key of this schema, as in a database of the other kind. The keys of this schema are `autonomous_system_number` and `autonomous_system_organization`.

### `enrichment.asn.refresh`

**Type:** duration\
**Default:** `1m`\
**Allowed:** positive; at least `1s`

How often tessera checks the file of the database, as [`enrichment.geo.refresh`](#enrichment-geo-refresh) describes.

### `enrichment.user_agent`

**Type:** mapping\
**Default:** none

The analysis of the user-agent header that [`ua`](./expressions.md#ua) reads: the browser, the operating system and the kind of device that the header names, and whether the client is a bot, with the name and the description of the bot. It has no file and no key that it requires: write `user_agent: {}` to turn it on with its defaults.

```yaml [config.yaml]
enrichment:
  user_agent: {}
policy:
  default_action: allow
  rules:
    - name: bots
      action: deny
      when: ua.is_bot && request.path.startsWith("/checkout")
```

tessera analyzes the first 512 bytes of the value of the `user-agent` header only, as Envoy gives it, and the record of a header depends on them only. The analysis reads memory only and never fails: a header that tessera does not recognize gives empty names and the device `unknown`. [`ua`](./expressions.md#ua) lists the attributes, the names that they take, and when tessera computes them.

### `enrichment.user_agent.cache_entries`

**Type:** integer\
**Default:** `10000`\
**Allowed:** `0` to `1000000`; `0` disables the cache

The largest number of analyzed headers that tessera keeps in memory, in a cache that every decision of the process shares: a header already in the cache is not analyzed again. The key of an entry is the first 512 bytes of the header, so an entry holds at most 512 bytes of the header and its record. When the cache has no room for a new header, its record takes the place of one that no decision has found recently: the records that decisions keep finding stay. The cache can make room this way before it holds this number of entries. The number of entries never exceeds this limit, however many different headers clients send. A decision never waits to store its record: when other decisions are using that part of the cache at that moment, tessera does not keep the record, and a later decision analyzes the header again. A lookup in the cache can wait, briefly, for another decision that is storing a record. `0` disables the cache: tessera analyzes the header of every decision that reads `ua`.

An entry takes about 400 bytes with the header of a browser, and up to about 800 bytes with a header of 512 bytes or more. The default cache then takes about 4 MB, and a cache of `1000000` entries up to about 800 MB.

[`tessera_enrichment_user_agent_cache_lookups_total`](./metrics.md#tessera-enrichment-user-agent-cache-lookups-total) counts the lookups in the cache, and [`tessera_enrichment_user_agent_cache_entries`](./metrics.md#tessera-enrichment-user-agent-cache-entries) reports its entries.

## `sets`

**Type:** mapping of mappings\
**Default:** `{}`

The named sets that the conditions of the rules read with [`sets.<name>.contains(value)`](./expressions.md#sets): lists of networks, autonomous system numbers or strings, and geographic areas, kept apart from the rules. Each key of `sets` is the name of a set, and its value declares the set: a type, and one source, the `values` written in this file or a `file`; an area set has a `file` only.

```yaml [config.yaml]
sets:
  office:
    type: cidr
    values:
      - 203.0.113.0/24
      - 2001:db8:cafe::/48
  partners:
    type: string
    file: partners.txt
policy:
  default_action: deny
  rules:
    - name: partners-from-the-office
      action: allow
      when: sets.partners.contains(request.host) && sets.office.contains(client.ip)
```

A name starts with a lowercase letter, followed by lowercase letters, digits and underscores, has at most 63 characters, and is not a reserved word of the expression language: `as`, `break`, `const`, `continue`, `else`, `false`, `for`, `function`, `if`, `import`, `in`, `let`, `loop`, `namespace`, `null`, `package`, `return`, `true`, `var`, `void`, `while`. A condition reads the set `partners` as `sets.partners`.

tessera reads every set when `tessera serve` starts, before it opens a socket, and so do `tessera config validate` and `tessera eval`, but for the sets that [`--set`](./cli.md#sets) replaces. A file that does not exist or cannot be read, an invalid value and a ceiling exceeded are configuration errors, which name the key and its position and, for a file, the line of the file and the problem, never the content of the file or its path:

```text
tessera: sets.partners.file (line 9, column 11): line 12 of the file: the value has a control character
```

For the GeoJSON document of an area set, the error names the line and the column of the problem in the file, in characters. When the problem is inside a feature or a geometry, the error also names its place in the document, each counted from `1`: the feature of a `FeatureCollection`, the polygon of a `MultiPolygon`, the ring, where `1` is the exterior one, and the position:

```text
tessera: sets.stores.file (line 9, column 11): line 3, column 88 of the file: feature 3, polygon 1, ring 2: the ring is not closed: its last position differs from its first
```

A set that no rule, [upstream header](#upstream-headers), [decision field](#log-decision-fields) or [custom metric](#metrics-custom) reads is read and checked all the same, and `tessera config validate` warns about it (see [`tessera config validate`](./cli.md#tessera-config-validate)). While it runs, `tessera serve` checks each set file every [`sets.<name>.refresh`](#sets-name-refresh), and replaces the copy of the set when the file has new valid content. [Use sets](../guide/sets.md) shows how to declare, use and update sets.

| Key | Type | Default | Allowed |
| --- | --- | --- | --- |
| [`sets.<name>.type`](#sets-name-type) | string | required | `cidr`, `asn`, `string`, `area` |
| [`sets.<name>.values`](#sets-name-values) | list of values | required unless `sets.<name>.file` is set | values of the type, each at most 4 KiB; not with `file`, nor with type `area` |
| [`sets.<name>.file`](#sets-name-file) | string | required unless `sets.<name>.values` is set | nonempty; a path, not with `values` |
| [`sets.<name>.refresh`](#sets-name-refresh) | duration | `10s` | positive; at least `1s`, only with `file` |
| [`sets.<name>.max_staleness`](#sets-name-max-staleness) | duration | `0s` | zero or longer than `sets.<name>.refresh`; only with `file` |
| [`sets.<name>.on_unavailable`](#sets-name-on-unavailable) | string | `fail` | `fail`, `match`, `no_match`; only with `file` |
| [`sets.<name>.max_entries`](#sets-name-max-entries) | integer | `1000000` | positive |

### `sets.<name>.type`

**Type:** string\
**Default:** required\
**Allowed:** `cidr`, `asn`, `string`, `area`

The type of the values of the set, which is also the type of the argument of `contains`:

| Type | A value is | `contains` takes |
| --- | --- | --- |
| `cidr` | An IPv4 or IPv6 network, such as `203.0.113.0/24` or `2001:db8::/32`, or an address, such as `203.0.113.7`, which is the network of that one address (`/32` or `/128`). | An address, such as `client.ip`. |
| `asn` | An autonomous system number from `1` to `4294967295`, with or without the prefix `AS` in any case: `64496`, `AS64496`, `as64496`. | An `int`. |
| `string` | Any text, compared exactly, case included. | A `string`. |
| `area` | A polygon, with its holes, read from a GeoJSON document: see [`sets.<name>.file`](#sets-name-file). | A location, `geo.location`. |

- **`cidr`.** A network with bits set after its prefix length, such as `192.0.2.1/24`, is an error: write its first address, `192.0.2.0/24`. An IPv4-mapped IPv6 address or network, such as `::ffff:192.0.2.0/120`, is the IPv4 network it maps, `192.0.2.0/24`. An IPv6 zone, such as `fe80::1%eth0`, is an error. IPv4 and IPv6 values mix in one set, and networks can overlap. An IPv4 address is never in an IPv6 network, `::/0` included.
- **`asn`.** The number has no sign and no leading zeros: `+64496`, `064496` and `AS 64496` are errors. `0`, or `AS0`, is an error.
- **`string`.** An empty value, invalid UTF-8 and a control character, a tab included, are errors.
- **`area`.** The set reads a [`file`](#sets-name-file), whose GeoJSON document holds its polygons; it has no `values`.

Spaces and tabs around a value are ignored, for every type that has values.

### `sets.<name>.values`

**Type:** list of values\
**Default:** required unless `sets.<name>.file` is set\
**Allowed:** values of the type, each at most 4 KiB; not with `file`, nor with type `area`

The values of the set, written in the configuration file, one item each, in the forms of [`sets.<name>.type`](#sets-name-type). An area set has no values: it reads a [`file`](#sets-name-file). An item is a YAML string, which can be quoted; in an `asn` set, it can be a YAML integer too, such as `64496`. `#` is part of a value here, not a comment. `values: []` declares an empty set.

A set of values is always available: [`sets.<name>.refresh`](#sets-name-refresh), [`sets.<name>.max_staleness`](#sets-name-max-staleness) and [`sets.<name>.on_unavailable`](#sets-name-on-unavailable) are errors with `values`.

### `sets.<name>.file`

**Type:** string\
**Default:** required unless `sets.<name>.values` is set\
**Allowed:** nonempty; a path, not with `values`

The path of a file that holds the values of the set, or the polygons of an area set, relative to the directory of the configuration file when it is not absolute. The file is a regular file, or a symbolic link to one, of at most 256 MiB. The file of a `cidr`, `asn` or `string` set has one value per line, in the forms of [`sets.<name>.type`](#sets-name-type):

- a UTF-8 byte order mark at the start of the file is ignored;
- a blank line is ignored;
- `#` starts a comment that runs to the end of the line, in a set of each of these types: a `string` value cannot hold `#`;
- spaces and tabs around a value are ignored, and so is the carriage return of a line that ends with CR LF;
- any other line is a value.

```text [partners.txt]
# The partners that call the API.
api.partner-one.example.com
api.partner-two.example.com   # since November
```

A line has at most 4 KiB, its comment included. An invalid value, a line longer than 4 KiB, a file larger than 256 MiB and more values than [`sets.<name>.max_entries`](#sets-name-max-entries) make the whole file invalid: tessera never uses part of a file.

The file of an area set is a GeoJSON document, as [RFC 7946](https://www.rfc-editor.org/rfc/rfc7946) describes it, of at most 256 MiB, which tessera reads more strictly than the RFC:

- the document is a `FeatureCollection`, a `Feature`, a `Polygon` or a `MultiPolygon`. The geometry of a `Feature` is a `Polygon` or a `MultiPolygon`: a `null` geometry, a `Point`, a `MultiPoint`, a `LineString`, a `MultiLineString` and a `GeometryCollection` are errors. A `FeatureCollection` whose `features` is `[]` is an empty set;
- a `Polygon` has at least one ring, the exterior one, followed by its holes, and a `MultiPolygon` at least one polygon;
- a ring is closed, its last position equal to its first, and has at least 4 positions;
- a position has 2 numbers, the longitude, from `-180` to `180`, then the latitude, from `-90` to `90`; a third number, the altitude, is read and ignored, and a fourth is an error. A number beyond the range of a `double`, such as `1e999`, is an error, and so is a number of a position longer than 64 characters;
- two consecutive positions of a ring are at most 180 degrees of longitude apart: an area that crosses the antimeridian, longitude 180, is two polygons, one on each side;
- the content is JSON in UTF-8, nested at most 64 levels; a UTF-8 byte order mark at the start is ignored. Member names are case-sensitive: `Type` is not `type`;
- an object has the GeoJSON members of its type only, among `features`, `geometry` and `coordinates`: a `coordinates` member in a `Feature` is an error. Any other member, such as `properties`, `bbox`, `crs`, `id` or a foreign member, is read as JSON and ignored, and so is the order of the members;
- a `FeatureCollection`, a `Feature` or a geometry has each of the members that tessera reads, `type`, `features`, `geometry` and `coordinates`, at most once. tessera does not look for repeated names among the members that it ignores, nor inside them, such as in `properties`;
- the document has at most 10000000 positions, the last one of each ring included.

tessera does not check the orientation of the rings, whether a ring crosses itself, whether a hole is inside its exterior ring, or repeated positions. A point is in the set when it is inside the exterior ring of a polygon and outside each of its holes, with the even-odd rule. A point exactly on an edge can be inside or outside, always the same for the same point; a point of an edge that two polygons share, between its ends, is in one of them only.

```json [stores.geojson]
{
  "type": "FeatureCollection",
  "features": [
    {
      "type": "Feature",
      "properties": { "name": "Rome" },
      "geometry": {
        "type": "Polygon",
        "coordinates": [
          [[12.485, 41.795], [12.612, 41.868], [12.585, 41.965], [12.418, 41.968], [12.365, 41.885], [12.485, 41.795]]
        ]
      }
    }
  ]
}
```

An invalid document, a ceiling exceeded and more polygons than [`sets.<name>.max_entries`](#sets-name-max-entries) make the whole file invalid, as for the other types.

### `sets.<name>.refresh`

**Type:** duration\
**Default:** `10s`\
**Allowed:** positive; at least `1s`, only with `file`

How often tessera checks the file of the set, counted from the end of the previous check. tessera starts the checks once it is ready, and the first comes `refresh` later. A check reads the state of the file, following symbolic links. A file with the device, inode, size and modification time of the one that the copy in use was read from is unchanged, and is not read, once tessera trusts that state (see below). Any other file is read whole, as at startup:

- valid content that differs from that of the copy in use replaces the copy, atomically: the decisions in progress finish with the copy they had;
- content equal to that of the copy in use changes nothing, as when a Kubernetes ConfigMap changes another of its files;
- invalid content, a ceiling exceeded or more entries than [`sets.<name>.max_entries`](#sets-name-max-entries) reject the whole file, and the copy in use stays; tessera does not read that version of the file again until it changes;
- a file that does not exist, cannot be opened or read, or is not a regular file fails the check, and the copy in use stays.

Some file systems record the modification time to the second, or to two seconds: a file rewritten in place with the same size, within that time, keeps the same state. So tessera trusts the state of a version of the file only once its modification time is at least 2 seconds older than the moment tessera started to read it: until then, each check reads the file whole again, and a content equal to that of the copy in use changes nothing. A modification time in the future, as a clock ahead on a network file system gives, keeps the file read at each check until the clock of tessera passes it by 2 seconds.

A check that finds the file unchanged, or that replaces the copy, is successful. [`tessera_set_refreshes_total`](./metrics.md#tessera-set-refreshes-total) counts every check by its result, and the events [`set_loaded`](./logs.md#set-loaded) and [`set_load_failed`](./logs.md#set-load-failed) report a new copy and a new failure. A file written in place can be read while it is half written: see [Update the file of a set](../guide/sets.md#update-the-file-of-a-set).

### `sets.<name>.max_staleness`

**Type:** duration\
**Default:** `0s`\
**Allowed:** zero or longer than `sets.<name>.refresh`; only with `file`

How long the copy of the set in use stays valid since the last successful check of the file (see [`sets.<name>.refresh`](#sets-name-refresh)): beyond that age, the set is unavailable, and `contains` answers what [`sets.<name>.on_unavailable`](#sets-name-on-unavailable) says. A check that finds the file unchanged is successful, so the age grows only while the file is missing, unreadable or invalid. Until the first check, the age counts from when tessera starts the checks, once it is ready, not from when it read the file at startup. `0s` sets no limit: the last valid copy stays in use until a new one replaces it.

The set becomes unavailable as soon as its age passes the limit, between two checks too, and available again at the next successful check. [`tessera_set_available`](./metrics.md#tessera-set-available) and the events [`set_unavailable`](./logs.md#set-unavailable) and [`set_available`](./logs.md#set-available) report each change. A limit must be longer than [`sets.<name>.refresh`](#sets-name-refresh): a shorter one would make the set unavailable before each check, so it is a configuration error.

### `sets.<name>.on_unavailable`

**Type:** string\
**Default:** `fail`\
**Allowed:** `fail`, `match`, `no_match`; only with `file`

What `contains` answers when the set is unavailable, because its last successful check is older than [`sets.<name>.max_staleness`](#sets-name-max-staleness), whatever its argument; on an area set, an absent `geo.location` is still in no area, and `contains` answers `false` for it:

| Value | `contains` |
| --- | --- |
| `fail` | Fails, and the condition is indeterminate with the cause `set_unavailable`, unless `&&` or `\|\|` absorbs the failure: a `deny` rule that depends on the set denies, an `allow` rule does not match. See [Indeterminate conditions](./expressions.md#indeterminate-conditions). |
| `match` | Answers `true`. |
| `no_match` | Answers `false`. |

### `sets.<name>.max_entries`

**Type:** integer\
**Default:** `1000000`\
**Allowed:** positive

The largest number of entries of the set. An entry is a value of the source: an item of `values`, or a line of `file` that holds a value. A value written twice counts twice, so the limit bounds both the memory of the set and the work of reading it. In an area set, an entry is a polygon: a `Polygon` counts one, and a `MultiPolygon` one for each of its polygons. More entries make the whole source invalid, at the first value or polygon beyond the limit.

An entry takes memory as long as the set is in use. These figures are the memory that one copy holds. They are measured with `cidr` sets of 1,000 to one million entries, `asn` and `string` sets of one million entries, and GeoJSON documents of 300,000 to 500,000 vertices:

| Type | Memory of an entry |
| --- | --- |
| `cidr` | Up to about 100 bytes per entry, in a set of single IPv4 addresses or of IPv6 `/64` networks. Networks close to each other share memory: in a set of one million IPv4 `/24` networks, each entry takes about 20 bytes. |
| `asn` | About 20 bytes. |
| `string` | About 60 bytes, plus the bytes of the string. |
| `area` | About 18 bytes for each vertex of small polygons, such as circles of 50 vertices, and about 30 bytes for each vertex of polygons of thousands of vertices. |

While tessera reads a new version of the file, the copy in use and the new one are both in memory. [Size the memory](../guide/kubernetes.md#size-the-memory) adds up the sets with the rest of the data.

## `policy`

**Type:** mapping\
**Default:** required

How tessera decides. tessera evaluates the rules in the order of [`policy.rules`](#policy-rules): the first whose condition is true decides, and a request that no rule decides gets [`policy.default_action`](#policy-default-action). [Write policy rules](../guide/policy-rules.md) explains how to build a policy, and the [expression language reference](./expressions.md) describes the conditions.

| Key | Type | Default | Allowed |
| --- | --- | --- | --- |
| [`policy.mode`](#policy-mode) | string | `enforce` | `enforce`, `audit` |
| [`policy.default_action`](#policy-default-action) | string | required | `allow`, `deny` |
| [`policy.deny_response`](#policy-deny-response) | mapping | `{}` |  |
| [`policy.deny_response.status`](#policy-deny-response-status) | integer | `403` | `400` to `599` |
| [`policy.deny_response.body`](#policy-deny-response-body) | string | `""` | at most 8 KiB |
| [`policy.deny_response.headers`](#policy-deny-response-headers) | mapping of strings | `{}` | header names and values |
| [`policy.rules`](#policy-rules) | list | `[]` | at most 1000 rules |
| [`policy.rules[].name`](#policy-rules-name) | string | required | lowercase letters, digits and hyphens, starting with a letter; unique, at most 63 characters, not `default` |
| [`policy.rules[].description`](#policy-rules-description) | string | `""` | at most 1024 bytes |
| [`policy.rules[].action`](#policy-rules-action) | string | required | `allow`, `deny` |
| [`policy.rules[].mode`](#policy-rules-mode) | string | `enforce` | `enforce`, `audit` |
| [`policy.rules[].when`](#policy-rules-when) | expression | `"true"` | a condition of at most 8192 characters |
| [`policy.rules[].response`](#policy-rules-response) | mapping | `{}` | only when `action` is `deny` |
| [`policy.rules[].response.status`](#policy-rules-response-status) | integer | inherited from `policy.deny_response.status` | `400` to `599` |
| [`policy.rules[].response.body`](#policy-rules-response-body) | string | inherited from `policy.deny_response.body` | at most 8 KiB |
| [`policy.rules[].response.headers`](#policy-rules-response-headers) | mapping of strings | inherited from `policy.deny_response.headers` | header names and values |

### `policy.mode`

**Type:** string\
**Default:** `enforce`\
**Allowed:** `enforce`, `audit`

`enforce` applies the decisions. `audit` allows every request, while tessera decides each one as it would in `enforce` mode and reports a denial that it did not enforce with `enforced=false`, in the [`decision`](./logs.md#decision) event and in [`tessera_decisions_total`](./metrics.md#tessera-decisions-total). Try a policy on real traffic this way before you enforce it: see [Audit a policy](../guide/policy-rules.md#audit-a-policy). [`tessera_policy_audit_mode`](./metrics.md#tessera-policy-audit-mode) is `1` in `audit` mode.

### `policy.default_action`

**Type:** string\
**Default:** required\
**Allowed:** `allow`, `deny`

The decision for a request that no rule decides: `allow` lets Envoy send the request on, `deny` makes Envoy answer with [`policy.deny_response`](#policy-deny-response). It has no default, so that every configuration states whether such requests are allowed or denied.

### `policy.deny_response`

**Type:** mapping\
**Default:** `{}`

What Envoy answers the client when tessera denies a request, unless the rule that denies it has a [`response`](#policy-rules-response) of its own. The [gRPC API reference](./grpc-api.md#authorization-service) describes how tessera sends it to Envoy, and [Choose what Envoy answers](../guide/responses-and-logs.md#choose-what-envoy-answers) shows an example.

### `policy.deny_response.status`

**Type:** integer\
**Default:** `403`\
**Allowed:** `400` to `599`

The HTTP status of a denial. Envoy sends any status from `400` to `599`, also one that HTTP does not define, such as `451`.

### `policy.deny_response.body`

**Type:** string\
**Default:** `""`\
**Allowed:** at most 8 KiB

The body of a denial, at most 8192 bytes. When the body is not empty and [`policy.deny_response.headers`](#policy-deny-response-headers) has no `content-type`, Envoy sends `content-type: text/plain`.

### `policy.deny_response.headers`

**Type:** mapping of strings\
**Default:** `{}`\
**Allowed:** header names and values

The headers of a denial, from each name to its value:

```yaml [config.yaml]
policy:
  default_action: deny
  deny_response:
    status: 403
    body: '{"error": "forbidden"}'
    headers:
      content-type: application/json
      cache-control: no-store
```

- A name is an HTTP field name, in any case: letters, digits and the characters ``!#$%&'*+-.^_`|~``. tessera sends it in lowercase. Two names that differ only in case are an error.
- A value has no ASCII control character other than the horizontal tab: no character below `0x20` but the tab, and no `0x7f`.
- These headers are not allowed, because Envoy sets them itself or they describe the connection rather than the response: `connection`, `content-length`, `keep-alive`, `proxy-connection`, `te`, `trailer`, `transfer-encoding`, `upgrade`.

Envoy adds headers of its own to a denial, such as `date`, and by default replaces `server` with its own.

### `policy.rules`

**Type:** list\
**Default:** `[]`\
**Allowed:** at most 1000 rules

The rules, in the order in which tessera evaluates them. Each rule has a name, optionally a description, an action, optionally a mode, a condition and, for a `deny` rule, a response. The examples of this documentation write the keys of a rule in that order:

```yaml [config.yaml]
policy:
  default_action: deny
  rules:
    - name: blocked-networks
      action: deny
      when: client.ip.inCidr("198.51.100.0/24")
    - name: office
      description: The office network reaches every host.
      action: allow
      when: has(client.ip) && client.ip.inCidr("203.0.113.0/24")
```

A policy has at most 1000 rules, so that the work of one decision stays bounded. A rule that matches every request, without `when` or with `when: "true"`, and in `enforce` mode, decides every request that reaches it: the rules after it would never be evaluated, so they are an error. Such a rule can only be the last one, or in `audit` mode.

### `policy.rules[].name`

**Type:** string\
**Default:** required\
**Allowed:** lowercase letters, digits and hyphens, starting with a letter; unique, at most 63 characters, not `default`

The name of the rule, which the decisions report. `default` names the decision of `policy.default_action`, and no rule can take it.

### `policy.rules[].description`

**Type:** string\
**Default:** `""`\
**Allowed:** at most 1024 bytes

A description of the rule, for the people who read the configuration.

### `policy.rules[].action`

**Type:** string\
**Default:** required\
**Allowed:** `allow`, `deny`

What the rule does with a request whose condition is true. A condition that cannot be evaluated counts against allowing: a `deny` rule denies, an `allow` rule does not match. See [Indeterminate conditions](./expressions.md#indeterminate-conditions).

### `policy.rules[].mode`

**Type:** string\
**Default:** `enforce`\
**Allowed:** `enforce`, `audit`

`enforce` lets the rule decide. A rule in `audit` mode never decides: when its condition is true, tessera reports the match, in `audit_rules` of the [`decision`](./logs.md#decision) event and in [`tessera_audit_matches_total`](./metrics.md#tessera-audit-matches-total), and goes on to the next rule; when its condition cannot be evaluated, tessera counts it in [`tessera_rule_evaluation_errors_total`](./metrics.md#tessera-rule-evaluation-errors-total) and goes on too. See [Audit a rule](../guide/policy-rules.md#audit-a-rule).

### `policy.rules[].when`

**Type:** expression\
**Default:** `"true"`\
**Allowed:** a condition of at most 8192 characters

The condition of the rule: an expression whose result is a bool, written in the [expression language](./expressions.md). A rule without `when` matches every request.

tessera compiles every condition when it reads the configuration: a syntax error, an unknown attribute or a wrong type is an error at its position in the file, as in `policy.rules[2].when (line 14, column 31): undefined field 'hots'`. A syntax error reports `syntax error in the expression` and its position only, since the parser would quote the text where it stopped, which can be a string of the expression. When the file does not hold the expression as it is, because it is in a folded block (`>`), spans lines outside a literal block (`|`), contains escapes or takes text from an environment variable, the position is that of the value, followed by the position in the expression. An expression that takes text from an environment variable reports `invalid expression`, without the message of the expression language, which could repeat that text.

### `policy.rules[].response`

**Type:** mapping\
**Default:** `{}`\
**Allowed:** only when `action` is `deny`

The response of a `deny` rule. Each of its keys that the rule does not write takes the value of the same key in [`policy.deny_response`](#policy-deny-response). On an `allow` rule, `response` is an error.

```yaml [config.yaml]
policy:
  default_action: allow
  deny_response:
    body: Forbidden.
  rules:
    - name: admin-from-outside
      action: deny
      when: request.path.startsWith("/admin") && !client.ip.inCidr("192.0.2.0/24")
      response:
        status: 404
```

A request denied by `admin-from-outside` gets the status `404` and the body `Forbidden.`.

### `policy.rules[].response.status`

**Type:** integer\
**Default:** inherited from `policy.deny_response.status`\
**Allowed:** `400` to `599`

The HTTP status of a denial by this rule, as in [`policy.deny_response.status`](#policy-deny-response-status).

### `policy.rules[].response.body`

**Type:** string\
**Default:** inherited from `policy.deny_response.body`\
**Allowed:** at most 8 KiB

The body of a denial by this rule, as in [`policy.deny_response.body`](#policy-deny-response-body). `body: ""` sends no body, whatever `policy.deny_response.body` is.

### `policy.rules[].response.headers`

**Type:** mapping of strings\
**Default:** inherited from `policy.deny_response.headers`\
**Allowed:** header names and values

The headers of a denial by this rule, with the rules of [`policy.deny_response.headers`](#policy-deny-response-headers). They replace `policy.deny_response.headers` as a whole, and are not merged with them: write every header that the denial needs, or `headers: {}` for none.

## `upstream`

**Type:** mapping\
**Default:** `{}`

What tessera adds to the requests that Envoy sends on to the upstream, the service behind Envoy. [Send headers to the upstream](../guide/responses-and-logs.md#send-headers-to-the-upstream) shows how to use it.

| Key | Type | Default | Allowed |
| --- | --- | --- | --- |
| [`upstream.headers`](#upstream-headers) | mapping of expressions | `{}` | at most 64 headers; header names |

### `upstream.headers`

**Type:** mapping of expressions\
**Default:** `{}`\
**Allowed:** at most 64 headers; header names

The headers that tessera sets on the requests that Envoy sends on, from the name of each header to an [expression](./expressions.md#upstream-headers) whose result is a string, its value:

```yaml [config.yaml]
enrichment:
  geo:
    database: geo.mmdb
  asn:
    database: asn.mmdb
upstream:
  headers:
    x-client-country: geo.country.code
    x-client-asn: 'asn.found ? string(asn.number) : ""'
```

- tessera computes the headers for every request that Envoy sends on: an allowed request, and a denied request that [`policy.mode: audit`](#policy-mode) lets through. A denial has none. It computes them after the decision, with what the rules read: the same sets and databases, and the records of the enrichments that a rule computed.
- A header declared here belongs to tessera: its value replaces the one that the client sent, and when tessera has no value for it, tessera asks Envoy to remove the header that the client sent. Either way, the value of the client does not reach the upstream.
- tessera removes the header when its expression gives an empty string, fails, or gives a value that cannot be sent: longer than 4096 bytes, with an ASCII control character other than the horizontal tab, or not valid UTF-8. The decision does not change. [`tessera_upstream_header_errors_total`](./metrics.md#tessera-upstream-header-errors-total) counts the failures and the invalid values, but not an empty string, which removes the header on purpose: `asn.found ? string(asn.number) : ""` sends no header for an address that the database does not have.
- A name is an HTTP field name, in any case: letters, digits and the characters ``!#$%&'*+-.^_`|~``. tessera sends it in lowercase. Two names that differ only in case are an error.
- These headers are not allowed, because they change the meaning of the request, hold its credentials, or belong to Envoy: `host`, `content-length`, `transfer-encoding`, `connection`, `authorization`, `proxy-authorization`, `cookie`, `keep-alive`, `proxy-connection`, `te`, `trailer`, `upgrade`, and every name that starts with `x-envoy-`.
- tessera compiles each expression when it reads the configuration, as it compiles a condition (see [`policy.rules[].when`](#policy-rules-when)): its result is a string. An error in it names `upstream.headers`, at its position in the expression. An expression can read every attribute, the query and the [secret headers](#secret-headers) included.
- Set Envoy to reject or drop the headers whose names have underscores, so that a client cannot send a header whose name differs from an upstream header only by underscores: see [Reject header names with underscores](../guide/connect-envoy.md#reject-header-names-with-underscores).

The [gRPC API reference](./grpc-api.md#authorization-service) describes how tessera sends the headers to Envoy, and [`tessera eval`](./cli.md#upstream-headers) shows them for a request.

## `metrics`

**Type:** mapping\
**Default:** `{}`

The metrics that the configuration defines, in addition to those of the [metrics reference](./metrics.md), which tessera always exports on the [admin listener](./admin-endpoints.md).

| Key | Type | Default | Allowed |
| --- | --- | --- | --- |
| [`metrics.custom`](#metrics-custom) | mapping of mappings | `{}` | at most 8 metrics; names of lowercase letters, digits and underscores |
| [`metrics.custom.<name>.description`](#metrics-custom-name-description) | string | `""` | at most 1024 bytes |
| [`metrics.custom.<name>.when`](#metrics-custom-name-when) | expression | `"true"` | a condition of at most 8192 characters |
| [`metrics.custom.<name>.labels`](#metrics-custom-name-labels) | mapping of expressions | required | 1 to 10 labels; names of lowercase letters, digits and underscores, not `job`, `instance`, `le` or `quantile` |
| [`metrics.custom.<name>.max_series`](#metrics-custom-name-max-series) | integer | required | `1` to `100000`; at most `150000` for all the metrics together |

### `metrics.custom`

**Type:** mapping of mappings\
**Default:** `{}`\
**Allowed:** at most 8 metrics; names of lowercase letters, digits and underscores

The custom metrics: a map from the name of each metric to its definition. Each is a counter of decisions, which tessera exports on [`/metrics`](./admin-endpoints.md#metrics) as `tessera_x_<name>_total`, with one series for each combination of label values that it counts:

```yaml [config.yaml]
enrichment:
  geo:
    database: geo.mmdb
metrics:
  custom:
    country_decisions:
      description: Decisions by country and action.
      labels:
        country: geo.country.code
        action: decision.action
      max_series: 1000
```

An allowed request from Italy counts one in `tessera_x_country_decisions_total{action="allow",country="IT"}`. The examples of this documentation write the keys of a metric in the order `description`, `when`, `labels`, `max_series`.

- A name starts with a lowercase letter, followed by lowercase letters, digits and underscores, and has at most 63 characters. No built-in metric starts with `tessera_x_`.
- tessera evaluates the custom metrics after every decision, an allow or a denial, with what the decision read: the same request, the same sets and databases, and the enrichment records that a rule computed. The [`decision` attributes](./expressions.md#decision) read the outcome. A metric counts the decision when its [`when`](#metrics-custom-name-when) is true, in the series of the values of its [labels](#metrics-custom-name-labels). A metric never changes the decision, and tessera counts it in the background, after it answers Envoy: see [When tessera counts](./metrics.md#when-tessera-counts).
- A series appears when tessera counts the first decision in it, not at startup, and never goes away: a metric has at most [`max_series`](#metrics-custom-name-max-series) series.
- tessera compiles the expressions of every metric when it reads the configuration, as it compiles a condition (see [`policy.rules[].when`](#policy-rules-when)).
- [`tessera eval`](./cli.md#custom-metrics) shows the series that each metric would count for a request, with the labels that failed and their causes, and [`tessera config validate`](./cli.md#tessera-config-validate) prints the largest number of series of each metric and of all of them.

[Count decisions with custom metrics](../guide/custom-metrics.md) gives recipes and shows how to keep the series few, and [Custom metrics](./metrics.md#custom-metrics) in the metrics reference describes how tessera exports them.

### `metrics.custom.<name>.description`

**Type:** string\
**Default:** `""`\
**Allowed:** at most 1024 bytes

The text of the `# HELP` line of the metric on `/metrics`. Without it, the text is `Decisions counted by metrics.custom.<name>.`, with the name of the metric.

### `metrics.custom.<name>.when`

**Type:** expression\
**Default:** `"true"`\
**Allowed:** a condition of at most 8192 characters

The condition that selects the decisions that the metric counts: an expression whose result is a bool, as the condition of a rule (see [`policy.rules[].when`](#policy-rules-when)). A metric without `when` counts every decision.

```yaml [config.yaml]
metrics:
  custom:
    denials:
      description: Denials by rule.
      when: decision.action == "deny"
      labels:
        rule: decision.rule
      max_series: 100
```

- The condition can read the [attributes of `decision`](./expressions.md#decision), and cannot read what a decision field cannot read: see [Custom metrics](./expressions.md#custom-metrics). An error in it names `metrics.custom.<name>.when`, at its position in the expression.
- A condition that cannot be evaluated, for one of the reasons of [Indeterminate conditions](./expressions.md#indeterminate-conditions), leaves the decision out of the metric, and tessera counts the failure in [`tessera_custom_metric_errors_total`](./metrics.md#tessera-custom-metric-errors-total), with `expression="when"`.

### `metrics.custom.<name>.labels`

**Type:** mapping of expressions\
**Default:** required\
**Allowed:** 1 to 10 labels; names of lowercase letters, digits and underscores, not `job`, `instance`, `le` or `quantile`

The labels of the metric, from the name of each label to an expression whose result is a string, its value. A decision that the metric counts is counted in the series of the values of its labels.

- A name starts with a lowercase letter, followed by lowercase letters, digits and underscores, and has at most 63 characters. `job`, `instance`, `le` and `quantile` are not allowed: Prometheus gives them a meaning of its own.
- tessera compiles each expression when it reads the configuration, as it compiles a condition: its result is a string, such as `string(asn.number)` for a number. An error in it names `metrics.custom.<name>.labels`, at its position in the expression. An expression can read the [attributes of `decision`](./expressions.md#decision), and cannot read what a decision field cannot read: the query, also through the `:path` pseudo-header and the `x-envoy-original-path` header, a [secret header](#secret-headers), and the map of the headers otherwise than by a literal name (see [Custom metrics](./expressions.md#custom-metrics)).
- A label whose expression gives an empty string, fails, or gives a string that is not valid UTF-8 has the value `-`, and the decision is counted all the same. tessera counts the failures and the strings that are not valid UTF-8 in [`tessera_custom_metric_errors_total`](./metrics.md#tessera-custom-metric-errors-total), with `expression="labels.<label>"`, but not an empty string. An expression that gives `-` gives the same value as a label without one.
- A value longer than 128 bytes is cut at a character boundary.

The series of a metric are at most the product of the numbers of distinct values of its labels. A label whose values clients choose, such as `request.host`, has as many values as clients send, and only [`max_series`](#metrics-custom-name-max-series) bounds its series. `tessera config validate` and `tessera serve` warn about a label whose value can be such an attribute, with `the label reads <attribute>, whose values clients choose: only max_series bounds its series`, at the position of its expression. The attributes whose values clients choose, by what they send or by the address they send it from, are `request.host`, `request.path`, `request.method`, `request.id`, the headers, which the warning names `request.headers`, `client.ip`, `asn.number`, `asn.organization`, `geo.city`, `geo.postal_code`, `geo.subdivisions`, `geo.location`, and the versions of `ua.browser` and `ua.os`: `version`, `major` and `minor`. tessera recognizes as bounded:

- a string literal;
- an attribute whose values come from a list that tessera, a database or the configuration fixes: `geo.country.code`, `geo.country.name`, `geo.continent.code`, `geo.continent.name`, `geo.timezone`, `request.scheme`, `ua.device`, `ua.bot.name`, `ua.browser.name`, `ua.os.name`, `decision.action`, `decision.rule` and `decision.reason`;
- an attribute in the branch of `? :` in which the condition holds it to a list of values. An attribute is held:
  - by `contains` on a set of type `string` or `asn`, by `in` on a list of literals and by `==` on a literal, when they are true;
  - by `!=` on a literal, when it is false;
  - by `&&`, when it is true if one of its sides holds the attribute, and when it is false if both do;
  - by `||`, when it is false if one of its sides holds the attribute, and when it is true if both do.

  `!` swaps true and false. `sets.served_hosts.contains(request.host) ? request.host : "other"` gives the hosts of the set and `other`. So do `!sets.served_hosts.contains(request.host) ? "other" : request.host`, and `sets.served_hosts.contains(request.host) || sets.shop_hosts.contains(request.host) ? request.host : "other"` with the hosts of both sets. `request.host != "www.example.com" ? "other" : request.host` gives two values. `contains` on a set of type `cidr` or `area` holds nothing. A network or an area holds countless addresses or locations, so `sets.office.contains(client.ip) ? string(client.ip) : "outside"` warns;

- `string()` of a bool, such as `string(ua.is_bot)`, or of a bounded value;
- `c ? a : b` and `a + b`, when `a` and `b` are bounded, whatever `c` reads.

tessera warns when the value can be an attribute whose values clients choose, directly or through `? :`, `+` or `string()`, as `request.host`, `string(client.ip)` and `geo.found ? geo.city : "unknown"` can. It does not warn about a value that it does not recognize, such as one that reads an attribute only in a condition, as `request.path.startsWith("/api/") ? "api" : "site"` does.

::: danger The labels are published
`/metrics` has no authentication: anyone who reaches the admin listener reads the values of the labels. A label on `client.ip` or on a header publishes the addresses of the clients or what they send.
:::

### `metrics.custom.<name>.max_series`

**Type:** integer\
**Default:** required\
**Allowed:** `1` to `100000`; at most `150000` for all the metrics together

The largest number of series of the metric, its distinct combinations of the values of its labels. When the metric has `max_series` series, a decision with a new combination is not counted in it, and tessera counts it in [`tessera_custom_metric_overflow_total`](./metrics.md#tessera-custom-metric-overflow-total) and reports it in [`custom_metric_overflow`](./logs.md#custom-metric-overflow); the existing series go on counting. The `max_series` of all the metrics add up to at most `150000`, or the configuration is invalid. [`tessera config validate`](./cli.md#tessera-config-validate) prints the `max_series` of each metric and their sum, the largest number of series that the custom metrics add to `/metrics`. A series takes about 130 bytes of memory with five labels of 12 bytes, and about 1,500 bytes with ten labels of 128 bytes, the longest value.
