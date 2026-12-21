---
name: deploy-tessera
description: Configure and deploy tessera, the external authorization service for Envoy, on Kubernetes, Docker or a host, then verify the result. Use when asked to allow or deny the requests that reach Envoy by host, path, method, client address, network, location or client software with tessera, to write or review its config.yaml, its Envoy settings or its manifests, or to find out why tessera denies or allows a request.
license: Apache-2.0
---

# Deploy tessera

tessera is an external authorization service for Envoy. Envoy asks it about each HTTP request through its `ext_authz` filter, over gRPC. tessera allows or denies the request with ordered rules declared in one YAML file. It is a single binary, also published as the container image `ghcr.io/gtriggiano/tessera`. This skill takes you from "deny these requests" to a deployment that you have checked.

The documentation is the source of truth, and every page has a Markdown version. Start from the index, `https://gtriggiano.github.io/tessera/llms.txt`: it lists every page and names the current release. Read a page before you use a key, an attribute or a command from it. Do not write configuration keys or expressions from memory.

| You need | Read |
| --- | --- |
| Complete, tested configuration files | `https://gtriggiano.github.io/tessera/reference/examples.md` |
| Every key, with type, default and allowed values | `https://gtriggiano.github.io/tessera/reference/configuration.md` |
| Attributes, functions and limits of the conditions | `https://gtriggiano.github.io/tessera/reference/expressions.md` |
| Commands, flags, outputs and exit statuses | `https://gtriggiano.github.io/tessera/reference/cli.md` |
| The Envoy filter and cluster | `https://gtriggiano.github.io/tessera/guide/connect-envoy.md` |
| The client address behind proxies | `https://gtriggiano.github.io/tessera/guide/client-address.md` |
| Ports, probes, shutdown and the security checklist | `https://gtriggiano.github.io/tessera/guide/deployment.md` |
| What tessera trusts, and what Envoy must guarantee | `https://gtriggiano.github.io/tessera/architecture/security.md` |
| Kubernetes manifests and memory sizing | `https://gtriggiano.github.io/tessera/guide/kubernetes.md` |
| Istio: the extension provider and the `CUSTOM` authorization policy | `https://gtriggiano.github.io/tessera/guide/istio.md` |
| Envoy Gateway: the `SecurityPolicy` and the `ReferenceGrant` | `https://gtriggiano.github.io/tessera/guide/envoy-gateway.md` |
| Contour: the `ExtensionService` and the `HTTPProxy` | `https://gtriggiano.github.io/tessera/guide/contour.md` |
| Rules, audit mode, missing data | `https://gtriggiano.github.io/tessera/guide/policy-rules.md` |
| Sets, and their files | `https://gtriggiano.github.io/tessera/guide/sets.md` |
| The `geo`, `asn` and `ua` enrichments, and the MaxMind databases | `https://gtriggiano.github.io/tessera/guide/enrichments.md` |
| The container image, the release archives | `https://gtriggiano.github.io/tessera/guide/installation.md` |
| Metrics, queries and alerts | `https://gtriggiano.github.io/tessera/guide/monitoring.md` |
| Symptoms, causes and fixes | `https://gtriggiano.github.io/tessera/guide/troubleshooting.md` |

## 1. Gather the facts

Ask for what you cannot find in the user's repository or environment. Do not guess a value in this list.

- **Where Envoy runs:** an Envoy whose configuration the user writes, Envoy in a Kubernetes Deployment, or a gateway or a mesh built on Envoy. This decides the topology: tessera next to Envoy, on the same host or in the same pod, or tessera as a central service that every Envoy calls.
- **Where tessera runs:** Kubernetes, Docker or another container runtime, or a host with a supervisor such as systemd.
- **How clients reach Envoy:** directly; through a load balancer that sends the PROXY protocol; through proxies that append to `X-Forwarded-For`, and how many exactly; or through a proxy that writes the client address in a header of its own. Ask whether clients can reach Envoy without going through those proxies.
- **What to decide:** the hosts, paths and methods to allow or deny, and for whom: networks, autonomous systems, countries or areas, bots. The default action for every other request. The status and body of a denial, when 403 without a body does not suit.
- **The data:** which sets the rules need (networks, AS numbers, strings or areas), written in the configuration or read from files, and who writes those files. Whether the rules need `geo` or `asn`, which read MaxMind databases, and who holds the MaxMind account. Whether they need `ua`, the client software from the `user-agent` header.
- **The upstream:** whether it ignores case in paths, and the headers that tessera sets on the requests that Envoy sends on, such as the client's country.
- **Secrets in headers:** the headers that carry credentials, beyond `authorization`, `proxy-authorization` and `cookie`, such as an API key.
- **The network between Envoy and tessera:** private to them, or shared with other workloads. A shared network needs TLS with a client certificate: ask who issues and rotates the certificates of tessera and of Envoy.
- **Observability:** where Prometheus runs, and where the logs of tessera go.

## 2. Start from the matching example

Copy the complete example that is closest to the deployment, from the examples page, and change it. Do not assemble a file from fragments. The Markdown version of the examples page holds every file in full.

| You need | Example |
| --- | --- |
| The smallest valid file | Minimal configuration |
| A first policy: three rules, a set and the `user-agent` header | Quickstart |
| Clients behind a load balancer, audit mode, a denial with a body | Rules |
| Sets of networks and hosts, one read from a file | Sets |
| An area set read from a GeoJSON file | Areas |
| Rules on location and autonomous system | Enrichments |
| Upstream headers and decision fields | Upstream headers and decision fields |
| Rules on the client software | Client software |
| Counters of decisions with labels | Custom metrics |
| Kubernetes, as a central service or next to Envoy | Kubernetes, with the manifests of the Kubernetes guide |

- The databases of the examples hold example data only. Replace them with real databases before you deploy.
- The Kubernetes manifests name the image of the release that the documentation describes. Their tessera configuration is `config.yaml`, which `kustomization.yaml` puts in a ConfigMap. The Markdown version of the Kubernetes guide holds every manifest in full.
- For Envoy, start from "A complete example" in the Connect Envoy guide.

Keep the file small: a key that you leave out keeps its default, and the configuration reference documents every default.

## 3. Write the policy

- **Order the rules.** tessera tries the rules in order, and the first rule whose condition is true decides. `policy.default_action` is required, and decides every request that no rule decides. Write the rules from the most specific to the most general: the denials that nothing may override, then the exceptions that allow, then the wider denials, then the allows. The policy rules guide shows this order.
- **Look up each attribute.** Conditions are expressions on `request`, `client.ip`, `sets`, `geo`, `asn` and `ua`, in the expression language reference. A set is tested with `sets.<name>.contains(...)`.
- **Write header names in lowercase.** Write `request.headers["user-agent"]`. A header name written in a condition with an uppercase letter is a configuration error.
- **Write the pattern of `matches` as a string literal.** A pattern taken from the request is a configuration error. Anchor it with `^` and `$` to match the whole value.
- **Missing data counts against allowing.** A condition that cannot be evaluated makes a `deny` rule deny and an `allow` rule not match. Without a client address, every rule that reads `client.ip`, `geo` or `asn` counts against allowing. Test `has(client.ip)` in a rule above them to decide such requests yourself.
- **Quote expressions that YAML reads otherwise.** A condition that starts with `!` or `"`, or that contains `: ` or ` #`, needs quotes or a literal block (`|`).
- **Declare the secret headers.** List in `secret_headers` the headers that carry credentials. A decision field or a custom metric cannot read them, nor the query of the request.
- **Audit first.** Deploy a new policy with `policy.mode: audit`: tessera allows every request, and reports the denials it would have applied with `enforced=false`. Add a new rule to an enforced policy with `mode: audit` on that rule. Switch to `enforce` only when the reported denials are the expected ones.

## 4. Configure Envoy

tessera needs these settings of Envoy. The Connect Envoy guide shows each one in a complete Envoy configuration.

- **The filter.** The `ext_authz` HTTP filter, before the router, with `transport_api_version: V3`, and a `grpc_service` that calls the cluster of tessera with a `timeout`. Add it to every listener whose requests tessera must decide. A route that disables it with `ExtAuthzPerRoute` skips tessera.
- **The cluster.** HTTP/2, with `http2_protocol_options`: gRPC requires it.
- **`failure_mode_allow: false`.** Envoy then denies a request that it gets no decision for, when tessera is unreachable, too slow or fails the call. Never set it to `true`. To tell such a failure from a denial, set `status_on_error` to another status, such as `ServiceUnavailable`.
- **No `shadow_mode`.** Leave it unset. With `shadow_mode: true`, Envoy sends on every request, those that tessera denies and those it gets no decision for, whatever `failure_mode_allow` says. To try rules without denying, use `policy.mode: audit` instead.
- **Every header.** Leave `allowed_headers` and `disallowed_headers` unset. tessera never sees a header that they leave out, and decides as if the client had not sent it. Without `user-agent`, `ua.is_bot` is `false` for every request.
- **Normalize the path.** Set `normalize_path: true`, `merge_slashes: true` and `path_with_escaped_slashes_action: UNESCAPE_AND_REDIRECT`, or `REJECT_REQUEST`, in the HTTP connection manager. tessera decides the path as Envoy sends it. Without normalization, `/public/../admin/users` passes a rule on the paths that start with `/admin`, and an upstream that resolves `..` serves `/admin/users`. Normalization keeps the case: with `request.path.startsWith("/admin")`, tessera allows `/Admin/users`, and an upstream that ignores case serves it. For such an upstream, write the condition with a case-insensitive regular expression, such as `request.path.matches("(?i)^/admin(/|$)")`.
- **Reject header names with underscores** with `headers_with_underscores_action: REJECT_REQUEST` when the configuration has `upstream.headers`. Otherwise a client can send a header that the upstream reads as one of tessera's.
- **Leave the request body out.** Leave `with_request_body` unset: tessera does not read the body.
- **TLS.** With `server.tls`, give the cluster a TLS transport socket that checks the certificate and the name of tessera. With `server.tls.client_ca_file`, add the client certificate of Envoy. Envoy offers TLS 1.2 at most by default: with `server.tls.min_version: "1.3"`, raise its `tls_maximum_protocol_version`. "Encrypt the connection with TLS" in the Connect Envoy guide shows each setting.
- **The client address.** Match Envoy to the source of `client_ip`, as the next section describes.
- **A gateway or a mesh built on Envoy** exposes these settings in its own resources, and calls tessera as a central service. For Istio, Envoy Gateway and Contour, follow the guide of the product, in the table at the top, and check its traps below. For another product, find the equivalent of each setting in its documentation. When you find no equivalent of a setting, stop and tell the user which one.
- **Istio.** The `envoyExtAuthzGrpc` provider waits 600 seconds by default: set its `timeout`. A `CUSTOM` policy sends to tessera only the requests that its rules match: write `rules: [{}]`. Set `numTrustedProxies` of the gateway to the value of `client_ip.trusted_hops`. By default the gateway only resolves `.` and `..`: set `connectionSettings.profile: EDGE` in `meshConfig.defaultConfig`, then restart the gateway pods, to merge slashes, redirect encoded slashes and reject header names with underscores.
- **Envoy Gateway.** A `SecurityPolicy` on a route, on a listener (`sectionName`) or on a ListenerSet replaces the one of the Gateway: without its own `extAuth`, its requests skip tessera. Only a route policy can merge instead, with `mergeType: StrategicMerge`; elsewhere, repeat the `extAuth` block. The Gateway takes one `SecurityPolicy`: add `extAuth` to the one it has. Keep `failOpen: false`: with `true`, the proxies also skip tessera while the policy is invalid, such as when tessera has no ready pod. A policy that calls tessera in another namespace needs a `ReferenceGrant` there. Leave `headersToExtAuth` out: with a list, tessera sees only the headers that it names.
- **Contour.** An `HTTPProxy` takes `authorization` only on a virtual host with TLS. A route with `permitInsecure: true` serves plain HTTP without asking tessera: set `disablePermitInsecure: true` in the Contour configuration. Contour fixes the status of a request without a decision at 403. Contour cannot make Envoy reject encoded slashes or header names with underscores: the Contour guide gives tessera rules that deny them. Envoy offers TLS 1.2 at most to an `ExtensionService`: keep `server.tls.min_version` at `"1.2"`.

## 5. Set the client address

tessera reads the client address from the one source of `client_ip.from`, and never falls back on another. Choose it from how clients reach Envoy:

- **Directly, or through a load balancer that sends the PROXY protocol:** keep the default, `peer`. Behind the PROXY protocol, add Envoy's PROXY protocol listener filter.
- **Through proxies that append to `X-Forwarded-For`:** set `client_ip.from: x_forwarded_for` and `client_ip.trusted_hops` to the number of proxies in front of Envoy. In Envoy, set `use_remote_address: true` and `xff_num_trusted_hops` to the same number. A `trusted_hops` above that number lets a client choose its address. Clients must not reach Envoy without the proxies.
- **Through a proxy that writes the address in a header of its own:** set `client_ip.from: header` and `client_ip.header`, only when that proxy replaces the client's value on every request and clients cannot reach Envoy without it. Otherwise a client chooses its address.

When you cannot establish the number of proxies or how they handle the header, stop and ask. A wrong source allows the wrong clients.

## 6. Deploy

- **Name the release.** Use the image tag or the download URL of the current release, as the documentation pages write it: `ghcr.io/gtriggiano/tessera:<version>`. Never `latest`. Pin the full version or the digest. Track the `X.Y` tag of the minor version only when the user chooses to follow patch releases, and then restart the containers when it moves.
- **The configuration file.** The image reads `/etc/tessera/config.yaml`: mount the file there, read-only. Elsewhere, pass `--config` or set `TESSERA_CONFIG`. A relative path in the file is relative to the directory of the file. The user `65532` of the image must be able to read the file, the set files, the databases and the files of `server.tls`.
- **Both listeners default to every interface.** The gRPC listener is on `:9001` and the admin listener on `:9090`. Neither has authentication by default.
- **Only Envoy reaches the gRPC port.** Next to Envoy, listen on the loopback address or a Unix socket. On a network that other workloads share, set `server.tls`, with `server.tls.client_ca_file` naming an authority that signs only the client certificates of Envoy.
- **The admin port is never public.** `/livez`, `/readyz` and `/metrics` have no authentication. Let only the probes and Prometheus reach it: keep it out of an ingress or a load balancer. In Docker, publish it on a loopback or private address, and do not publish the gRPC port when Envoy reaches tessera on a container network.
- **NetworkPolicies on Kubernetes.** The manifests admit the pods labeled `app.kubernetes.io/name: envoy` in the namespace `envoy` to the gRPC port of the central service, and the namespace `monitoring` to the admin port. Change the selectors to match the cluster. Check that its network plugin enforces NetworkPolicy, as the Kubernetes guide shows.
- **Probes.** Liveness on `/livez`, readiness on `/readyz`, both HTTP on the admin port: the image has no shell. Never use `/readyz` for liveness.
- **Shutdown timings.** Give the supervisor a grace period longer than `server.drain_delay` plus `server.shutdown_timeout`: 25 seconds with the defaults. Docker waits 10 seconds by default: set `stop_grace_period` in Compose. On Kubernetes, set `terminationGracePeriodSeconds`, as the manifests do.
- **Memory.** tessera keeps its databases, sets, user-agent cache and custom metric series in memory, and holds two copies of a file while it reads a new version. Compute the memory limit and `GOMEMLIMIT` with the rule of "Size the memory" in the Kubernetes guide, and change them together. On Kubernetes, then check transparent huge pages on the nodes, as "Check transparent huge pages on the nodes" in the same guide shows.
- **Databases.** tessera does not start without its databases. Keep them up to date with `geoipupdate`, as the enrichments guide shows. tessera checks them every `enrichment.geo.refresh` and `enrichment.asn.refresh`, and uses a new release without a restart. On Kubernetes, the manifests read the MaxMind account from a Secret named `maxmind`, which the user creates as the Kubernetes guide shows. Never write the MaxMind account ID or license key in a file of the user's repository. When the policy reads neither `geo` nor `asn`, remove `enrichment.geo` and `enrichment.asn` from `config.yaml`, and the `geoipupdate` containers and their volumes from the manifests.
- **Set files.** Write a new set file next to the old one and rename it over the old one: a file written in place can be read half written. tessera keeps the copy in use when a new file is invalid. `sets.<name>.max_staleness` and `sets.<name>.on_unavailable` decide what a set answers when its file stops passing the checks.
- **Configuration is read once.** Restart the instances to apply a change, one at a time, after `tessera config validate` and `tessera eval` pass on the new file. On Kubernetes, `kustomization.yaml` gives the ConfigMap a new name, which rolls the pods out. Sets, databases and the certificate of `server.tls` change without a restart.

## 7. Verify, in this order

Do not report the deployment as done before each check that you can run has passed. Say which checks you could not run.

1. **The file is valid.** `tessera config validate --config config.yaml` prints `configuration valid` and exits 0. It reads the set files, the databases and the files of `server.tls`: run it where they are, with the same paths. With the image: `docker run --rm -v "$PWD/config.yaml:/etc/tessera/config.yaml:ro" ghcr.io/gtriggiano/tessera:<version> config validate`, with the same mounts as the deployment. An error prints one line, `tessera: <message>`, which names the key and its position in the file, and exits 2. Read every warning, `tessera: warning: ...`: a set or a database that nothing reads can mean a missing rule, or a rule that names another set. The JSON Schema at `https://gtriggiano.github.io/tessera/config.schema.json` gives an editor a partial check; `config validate` is the authority.
2. **The policy decides as intended.** Run `tessera eval` with requests that the policy must allow and requests that it must deny: at least one of each, and one for each rule to decide. For example, `tessera eval --config config.yaml --ip 192.0.2.10 --host www.example.com --path /admin/users` prints `decision: deny (rule admin, reason rule)`, which names the action, the rule and the reason. With `policy.mode: audit`, it prints `decision: deny (rule admin, reason rule), not enforced: policy.mode is audit`. `tessera eval` exits 0 whatever the decision. `--ip` sets `client.ip` directly: `client_ip` does not apply, so check the source of the address in step 5. `--header 'name: value'` adds a header, and `--set 'name=value,value'` replaces a set whose file is not at hand.
3. **The instance is ready.** `/readyz` on the admin port answers 200 with `ready`. The log has a `msg=ready` event after the `msg=listening` events. Exit status 2 at startup means an invalid configuration, or a set, a database or a certificate that tessera cannot load: `config validate` prints the same message. On Kubernetes, `kubectl rollout status` ends with `successfully rolled out`, and the pods are `Running` and ready.
4. **Envoy asks tessera.** Through Envoy, send a request that the policy allows and one that it denies. The first reaches the upstream, and the second gets the response of its rule. tessera writes a `decision` event for the denial: `msg=decision ... action=deny enforced=true rule=<rule> reason=rule`. `tessera_decisions_total` on `/metrics` counts both. While `policy.mode: audit`, the denied request reaches the upstream too, and its event has `action=deny enforced=false`. That is the expected result until step 7: do not switch to `enforce` to make this check pass. With the default `log.decisions: deny`, a denial without a `decision` event means that Envoy got no decision: see "Every request is denied" in the troubleshooting guide.
5. **The client address is right.** Set `log.decisions: all` for the check, which takes a restart, as every change of the file. Send a request as a client does, and read the `client_ip` field of its `decision` event. It holds the client's address: not a proxy's, and not `""`. Then restore `log.decisions`.
6. **Envoy fails closed.** In a test environment, stop tessera and send an allowed request through Envoy: Envoy denies it with the status of `status_on_error`, 403 by default.
7. **Audit, then enforce.** While `policy.mode: audit`, `tessera_policy_audit_mode` is `1`, and the denials that tessera would have applied show with `enforced=false` in the `decision` events and in `tessera_decisions_total`. Switch to `enforce` when the user agrees that they are the expected ones, then check that `tessera_policy_audit_mode` is `0`.
8. **The data is healthy.** `tessera_rule_evaluation_errors_total` stays at zero: its `cause` label names what is missing, such as `client_ip_missing`. `tessera_set_available` is `1` for every set. The log has no `msg=set_load_failed` or `msg=database_load_failed` event. Load the alerts of the monitoring guide.

Then list for the user what the checks cannot see, for review by hand: the number of trusted proxies, the exposure of both ports, `failure_mode_allow` and the path normalization in Envoy. The security checklist of the deployment guide lists them, and the security model page explains why each one matters. When a check fails, find the symptom in the troubleshooting guide before you change the configuration.
