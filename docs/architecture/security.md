---
description: "What tessera trusts and what it never trusts, what Envoy and your deployment must guarantee, the bounds on a hostile client, and how to verify a release."
---

# Security model

**tessera** decides which requests reach your services, so a decision is only as sound as what tessera trusts. This page names each party, the rule that holds at each boundary, and the page that states each fact in full.

## Trust boundaries

| Party | Controls | Trusted |
| --- | --- | --- |
| HTTP clients | The method, host, path, query and headers of a request, `user-agent` and `x-forwarded-for` included | No |
| Proxies in front of Envoy | The client address, in the entries they append to `X-Forwarded-For` or in the header they set | Only those that [`client_ip`](../reference/configuration.md#client-ip) declares |
| Envoy | Which requests tessera decides, the description of each request, and what happens to the answer | Yes |
| The operator | The configuration file and its environment variables, the set files, the databases, the certificates, and who reaches each listener | Yes |
| Readers of the admin listener | Nothing: they read the probes and the metrics | To read only |

tessera answers, and Envoy enforces. A request that Envoy does not ask about is never decided, and an answer that Envoy ignores protects nothing.

## What a client cannot change

A client writes its request, and tessera reads it as Envoy describes it ([Attributes](../reference/expressions.md#attributes)). The rules decide on what the client sent, within these limits:

- **The client address.** tessera reads it from the one source that `client_ip.from` declares, and never falls back on another. With `x_forwarded_for`, it skips `client_ip.trusted_hops` entries from the right, and never reads the entries further left, which the client writes ([Set the client address](../guide/client-address.md)). This holds only when clients reach Envoy through the proxies that `client_ip` counts. A client that connects to Envoy directly writes the entry that tessera reads ([Clients come through proxies that append to X-Forwarded-For](../guide/client-address.md#clients-come-through-proxies-that-append-to-x-forwarded-for)). With `from: header`, a header that the proxy does not replace lets the client choose its address. So does `x-envoy-external-address` on a request that Envoy considers internal ([Clients come through a proxy that sets a header](../guide/client-address.md#clients-come-through-a-proxy-that-sets-a-header)).
- **The upstream headers.** Envoy replaces a header of the same name, and removes an upstream header that tessera does not set. A value that the client sends under that name never reaches the upstream ([Authorization service](../reference/grpc-api.md#authorization-service)).
- **The outcome of missing data.** A header that the client leaves out makes a condition indeterminate, and so does a value that fails a conversion. Such a condition counts against allowing ([Failure behavior](./failure-behavior.md)).
- **The built-in metrics.** Nothing a client writes becomes a label of a built-in metric. A custom metric has the labels that your expressions compute, with a ceiling of series ([Custom metrics](../reference/expressions.md#custom-metrics)).

::: danger A header is what the client says
`user-agent`, and so `ua`, and every other header hold what the client chose to write. Use them to deny or to sort clients, never as the only reason to allow one. To allow a client, check something that it cannot write, such as its address in a [set](../guide/sets.md) ([Recognize the client software](../guide/enrichments.md#recognize-the-client-software)).
:::

`geo` and `asn` describe the client address, from databases that you supply. A client that goes through another network, such as a VPN, has the address of that network.

## What Envoy must do

tessera relies on Envoy for what it cannot see. [What Envoy needs](../reference/grpc-api.md#what-envoy-needs) lists every setting, and [Connect Envoy](../guide/connect-envoy.md) shows them. These settings protect the decisions:

| Setting | Without it |
| --- | --- |
| The `ext_authz` filter on every listener whose requests tessera decides ([Add the filter](../guide/connect-envoy.md#add-the-filter)) | Envoy sends the requests of a listener without it on, undecided. So does a route that disables the filter. |
| `failure_mode_allow: false` ([Deny when tessera does not answer](../guide/connect-envoy.md#deny-when-tessera-does-not-answer)) | Envoy allows every request that it gets no decision for. A client that makes tessera slow or unreachable gets through. |
| `shadow_mode` unset or `false` ([Keep shadow mode off](../guide/connect-envoy.md#keep-shadow-mode-off)) | Envoy sends on every request, those that tessera denies included, whatever `failure_mode_allow` says. |
| `allowed_headers` and `disallowed_headers` unset ([Send every header to tessera](../guide/connect-envoy.md#send-every-header-to-tessera)) | tessera decides as if the client had not sent the headers that they leave out. |
| Path normalization ([Normalize the path](../guide/connect-envoy.md#normalize-the-path)) | tessera decides on a path other than the one the upstream serves, such as `/public/../admin`. The same section covers a path in another case. |
| `headers_with_underscores_action: REJECT_REQUEST` ([Reject header names with underscores](../guide/connect-envoy.md#reject-header-names-with-underscores)) | A client header such as `x_client_country` can stand for the upstream header `x-client-country`. |
| The default `max_request_headers_kb`, or lower ([Keep the limit on header size](../guide/connect-envoy.md#keep-the-limit-on-header-size)) | A condition that reads a header does work that grows with it, up to the cost limit. |
| The client address configured as `client_ip` expects, with clients that reach Envoy only through the proxies that it counts ([Set the client address](../guide/client-address.md)) | tessera reads the address of a proxy, or one that the client wrote. |
| TLS to tessera on a network that others share ([Encrypt the connection with TLS](../guide/connect-envoy.md#encrypt-the-connection-with-tls)) | Another workload can read the requests that Envoy describes, or answer in place of tessera. |

[Use tessera with Istio](../guide/istio.md), [Use tessera with Envoy Gateway](../guide/envoy-gateway.md) and [Use tessera with Contour](../guide/contour.md) show how each of these products sets them.

## The listeners

The gRPC listener answers whoever reaches it. Such a client can ask for decisions, to learn your policy, and use capacity up to the [limits](../reference/grpc-api.md#limits). It cannot change what tessera answers Envoy. It can still write `decision` events and raise `tessera_decisions_total`, fill a custom metric up to its `max_series`, and hold connections up to `server.max_connections`. By default, the listener has no TLS and no authentication: let only Envoy reach it. With [`server.tls.client_ca_file`](../reference/configuration.md#server-tls-client-ca-file), it accepts only a client certificate that your authority signs.

The admin listener serves `/livez`, `/readyz` and `/metrics` in cleartext HTTP/1.1, without authentication. It has no other route, no debug or profiling endpoint, and fixed limits of its own. Nothing that it does is on the path of a decision ([Admin endpoints](../reference/admin-endpoints.md)).

::: danger Keep the admin listener private
Whoever reaches the admin listener reads the version of tessera, the hash of its configuration, and the names of the rules, sets and upstream headers. They also read the label values of the custom metrics, which your expressions can compute from what clients send. Let only your probes and Prometheus reach it ([Expose each port to its clients only](../guide/deployment.md#expose-each-port-to-its-clients-only), [Keep private values off `/metrics`](../guide/custom-metrics.md#keep-private-values-off-metrics)).
:::

## Configuration and secrets

The configuration file and its environment are trusted: tessera does what they say. Whoever can change them changes the decisions. tessera reads the file strictly, and checks all of it before it opens a socket ([Startup](./lifecycle.md#startup)).

- **Substitutions.** `${NAME}` inserts the value of an environment variable. In an expression, the value becomes part of the expression: substitute there only values without quotes or backslashes ([Environment variables](../reference/configuration.md#environment-variables)).
- **Redaction.** [`tessera config print`](../reference/cli.md#tessera-config-print) shows every substituted value as `[REDACTED]`. [`tessera eval`](../reference/cli.md#the-output) does so for the descriptions of the rules, the responses and the upstream headers, and shows the labels of the custom metrics as it computes them. A configuration error names a key and its position, never a configured value ([Error messages](../reference/configuration.md#error-messages)).
- **Secret headers.** No log event holds the value of a [secret header](../reference/configuration.md#secret-headers). A decision field or a custom metric cannot read them, and `tessera eval` redacts them.
- **The query.** No log event holds the query. A decision field or a custom metric cannot read it, nor the `:path` pseudo-header and `x-envoy-original-path`, which hold it too ([What is never logged](../reference/logs.md#what-is-never-logged)).
- **What tessera writes.** The [decision fields](../reference/configuration.md#log-decision-fields) are few, and each value is cut at a fixed length. So is a [custom metric label](../reference/expressions.md#custom-metrics), and a metric has at most its `max_series` series. A log value never starts a new line ([Format](../reference/logs.md#format)).

An upstream header can read a secret header: tessera sends what you declare to the upstream.

## Data files

Whoever writes a set file or a database writes part of the policy. With valid content, a new file changes what the rules decide: it can take an address off a block list, or move an address to another country. Protect the files, and the volumes that hold them, as you protect the configuration file.

A replaced or corrupted file cannot do more than its content says:

- tessera uses a file only when all of it is valid, within its ceilings. Otherwise it keeps the copy in use ([All or nothing](./sets-and-refresh.md#all-or-nothing)).
- The ceilings are those of [`sets.<name>.file`](../reference/configuration.md#sets-name-file), [`sets.<name>.max_entries`](../reference/configuration.md#sets-name-max-entries), the [database files](../reference/configuration.md#database-files) and [`server.tls`](../reference/configuration.md#server-tls).
- A failure inside tessera while it parses a set file or a database rejects the file, and the process goes on.
- A decision never reads a copy in the middle of its replacement: it reads one snapshot of the sets and the databases ([Copies in use and snapshots](./sets-and-refresh.md#copies-in-use-and-snapshots)).
- A database record that tessera cannot decode makes the condition indeterminate, with the cause `database_error`.
- An error names the key of the file, never its path or its content.

A file written in place can be read half written, and an empty file is a valid empty set. Rename a new file over the old one ([Update the file of a set](../guide/sets.md#update-the-file-of-a-set)). A set file that stays unreadable makes its set unavailable after `max_staleness`, and the set then fails closed by default.

## Bounds on a hostile client

A client chooses the size and the number of its requests. Every resource that it can make tessera spend has a ceiling, and tessera refuses work beyond it instead of queueing it:

| Resource | Bound |
| --- | --- |
| Work of one evaluation | The [cost limit](../reference/expressions.md#limits). tessera checks the cost of `matches` before its regular expression runs. |
| A check request | The [size of a message, the connections, the calls and the handshakes](../reference/grpc-api.md#limits) of the gRPC listener |
| The `user-agent` header | A fixed prefix of the header, and a cache of [`enrichment.user_agent.cache_entries`](../reference/configuration.md#enrichment-user-agent-cache-entries) entries ([The user-agent cache](./sets-and-refresh.md#the-user-agent-cache)) |
| Decision events | A [queue](../reference/logs.md#the-queue-of-decision-events) bounded in events and in bytes |
| Custom metrics | A [queue](../reference/metrics.md#when-tessera-counts) bounded in decisions and in bytes, and [`max_series`](../reference/configuration.md#metrics-custom-name-max-series) series per metric |
| Reports of failures | [`evaluation_error`](../reference/logs.md#evaluation-error) events at a bounded rate for each rule and cause |
| The admin listener | Its [fixed limits](../reference/admin-endpoints.md#fixed-limits) |

A bound never turns a denial into an allow. A full queue drops an event or a count, and a refused call gets no decision, which Envoy denies with `failure_mode_allow: false` ([Overload](./failure-behavior.md#overload)).

## The release chain

The Release workflow of the repository builds each release from its tag. It builds archives for Linux and macOS, and an image for linux/amd64 and linux/arm64. The image holds the binary of the Linux archive for its platform. It runs as a non-root user, on a distroless base pinned by digest, without a shell ([Container image](../reference/container-image.md#contents)).

- **Provenance.** GitHub signs a provenance attestation for each archive and for the image. It ties the file or the image to the Release workflow, the ref it ran on, and the commit.
- **SBOM.** Each archive has an SPDX software bill of materials, a file of the release. The image carries its own, as an attestation in the registry.
- **Checks before publication.** The workflow verifies the attestations of the image and of the Linux archives, and runs them on amd64 and arm64. The checksums file covers every archive and SBOM. The workflow publishes a release only when the draft holds exactly the files that it verified. The floating tags then move to the verified digest.
- **The digest.** The release notes give the digest of the image. Deploy by digest for a reference that never changes ([Tags](../reference/container-image.md#tags)).

[Verify a release](../guide/installation.md#verify-a-release) checks an archive and the image, and accepts only an attestation of the Release workflow run on `main` or on a release tag. [Provenance and SBOM](../reference/container-image.md#provenance-and-sbom) checks the image alone. To report a vulnerability, follow the [security policy](https://github.com/gtriggiano/tessera/security/policy).

## Related pages

- [Failure behavior](./failure-behavior.md): how tessera fails closed, from one condition to an instance that Envoy cannot reach.
- [Deploy and shut down](../guide/deployment.md#security-checklist): the security checklist of a deployment.
- [Connect Envoy](../guide/connect-envoy.md): the Envoy settings that this page names.
