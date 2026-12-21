# AGENTS.md

Instructions for AI coding agents working on tessera. [CONTRIBUTING.md](CONTRIBUTING.md) is the authoritative guide for every contributor; this file condenses the parts an agent needs on every task and links to the rest. If the two disagree, CONTRIBUTING.md is right: fix this file in the same change.

tessera is an external authorization service for Envoy (`ext_authz`, gRPC v3). For each HTTP request it decides whether to allow it, from who sends it (address, network, location, client software) and what it asks for (host, method, path), with rules declared in one YAML file. It is a single Go binary. The name is always lowercase.

What the binary does:

- `tessera serve` answers Envoy's `Check` calls on the gRPC listener, and serves `/livez`, `/readyz` and `/metrics` on a separate admin listener.
- `policy.rules` are ordered rules whose conditions are CEL expressions on `request.*`, `client.ip`, `sets`, `geo.*`, `asn.*` and `ua.*`.
- `sets.<name>.contains` looks values up in networks, AS numbers, strings or geographic areas (the polygons of a GeoJSON file, which `geo.location` is looked up in), from `values` or a local file. A file is read at startup and checked again every `refresh`, with `max_staleness` and `on_unavailable`.
- `enrichment` gives `geo.*` and `asn.*` from local MMDB files, read at startup and checked again every `refresh`, and `ua.*` from the `user-agent` header, with a cache of at most `enrichment.user_agent.cache_entries` entries.
- `upstream.headers` sets headers on the requests that Envoy sends on.
- Every decision is counted in the built-in metrics. `log.decisions` selects the decisions written as `decision` log events, and `log.decision_fields` adds fields to them.
- `metrics.custom` counts decisions in counters `tessera_x_<name>_total`, whose `when` and labels are CEL expressions that also read `decision.*`, each with a ceiling of series. Workers evaluate them after the response, from a bounded queue.
- The other commands are `eval`, `config validate`, `config print`, `version` and `help`.

The user documentation is a VitePress site in `docs/`.

## Commands

Go is the version in `go.mod`; an installed Go 1.21 or later downloads it unless `GOTOOLCHAIN=local` is set. The race detector in `make check` needs cgo and a C compiler on Linux and Windows. Run every command from the repository root.

| Command | What it does |
| --- | --- |
| `make check` | gofmt check, `go mod tidy -diff`, `go vet`, tests with the race detector, build. The gate for every Go change. |
| `make fmt` | Formats the Go sources. |
| `go test -race -count=1 ./internal/cli -run TestVersionJSON` | One package or one test while iterating. Finish with `make check`. |
| `make test-e2e` | Builds an image of tessera from the working tree and runs it in Docker with Envoy and a test upstream. Needs Docker; not part of `make check` or `make ci`. |
| `make test-k8s` | Builds an image of tessera from the working tree, creates a kind cluster, applies the examples of `docs/examples/kubernetes/`, sends requests through Envoy, also during a rolling restart, checks the NetworkPolicies, that an update of the databases from a fake of the MaxMind update service reaches tessera and that a failed one keeps the pods ready, and deletes the cluster. kind is pinned in the Makefile and built into `.cache/tools/`, and kubectl runs in the node: no kubectl on the host. Needs Docker; not part of `make check` or `make ci`. |
| `make fuzz` | Bounded fuzzing of each fuzz target, 10 seconds each by default (`FUZZ_TIME`). A new fuzz target gets its line in the Makefile. |
| `make bench` | Benchmarks of one decision over ten typical rules, alone, after a rule on a set of 100,000 and of 1,000,000 networks, after two rules on `geo` and `asn` in databases as large as GeoLite2 City and ASN, after a rule on `ua` with the cache warm and cold, after a rule on an area of 10,000 geofences, and with upstream headers and decision fields (time, memory, allocations and latency percentiles, from one goroutine and from many), and on a long header, within and past the cost limit; of the sets: lookups, memory per entry, reading one million entries; of the areas: lookups in geofences and in large polygons, reading large GeoJSON documents, memory per vertex and peak during repeated reads; of the databases: lookups with decoding, reading, memory of one copy and peak during repeated reads; of the analysis of the user-agent header: cold and warm cache, from one goroutine and from many, the slowest headers, memory of the cache; and of the custom metrics: the hand-over of a decision to their queue, the work of a worker for a metric of 1, 5 and 10 labels, a scrape of 10,000 and 100,000 series whose values repeat or all differ, memory of a series and of a queued decision. Not part of `make check` or `make ci`. |
| `make bench-load` | Builds an image of tessera from the working tree and runs it in Docker with Envoy, a test upstream and a load generator, with the representative configuration of `internal/e2e/testdata/load.yaml`: the time of a decision, of the call to tessera as Envoy measures it and of a request, the CPU of tessera, and its memory after a startup, under load and during a refresh of a set and both databases, without and with `GOMEMLIMIT`, three runs of each; then a startup and a refresh under the memory limits of the rule of "Size the memory" in `docs/guide/kubernetes.md`, which fail when the kernel kills tessera. Run it before and after a change, on the same machine, to catch a regression: its absolute numbers depend on the machine. Takes about 25 minutes; `LOAD_REPEAT=0 make bench-load` runs only the runs under a memory limit, in about 5 minutes. Needs Docker; not part of `make check` or `make ci`. |
| `make docs-install` | Installs the locked documentation dependencies (`npm ci`), once. |
| `make docs-build` | Writes the bot names reference, `docs/reference/bot-names.md`, from the code with Go, then builds the site and fails on a dead link or anchor. |
| `make docs-check` | Renders every built page in headless Chrome and checks its diagrams. Needs Chrome or Chromium. |
| `make workflows-check` | Lints `.github/workflows/*.yml` with actionlint. |
| `make licenses` | Writes `THIRD_PARTY_LICENSES` with go-licenses: the license of the Go standard library and the license and NOTICE files of every module linked into the binary for Linux or macOS on amd64 or arm64, by module path, without versions. Fails when a module has no license file. Never edit the file by hand; `NOTICE` holds only tessera's own notice and points to it. |
| `make licenses-check` | Writes `THIRD_PARTY_LICENSES` again into a temporary directory and fails when the tracked file differs. |
| `make ci` | Most of what CI runs: `make check`, `make fuzz`, `make vuln`, `make workflows-check`, `make licenses-check`, then the documentation install, audit, build and check. |

`make fmt` and `make fmt-check` list files with `git ls-files`: they fail outside a Git work tree.

The tests of `make check` need no credentials, Docker or external service: they test the listeners with clients in the same process, on loopback. The first build downloads Go modules, and `make vuln`, `make workflows-check`, `make workflows-audit`, `make licenses`, `make licenses-check`, `make docs-install` and the first `make release-check` download tools, and `make test-e2e`, `make test-k8s` and `make bench-load` pull images: they need network access. In a sandbox that cannot write the default caches, keep them in the ignored `.cache/` directory:

```sh
export GOMODCACHE="$PWD/.cache/go-mod" GOCACHE="$PWD/.cache/go-build" npm_config_cache="$PWD/.cache/npm"
```

### Checks to run before you finish

A change also updates every documentation page that states its facts: the rows below name them, as [CONTRIBUTING.md § Pages to update with the code](CONTRIBUTING.md#pages-to-update-with-the-code) does. The guides quote names, outputs and log lines that no test checks: search them for the old text, such as `git grep -n 'tessera_set_available' -- docs README.md`.

| You changed | Run |
| --- | --- |
| Go code | `make check` |
| A configuration key, its default or its allowed values | The `change-config-field` skill: `go test ./internal/config -run TestJSONSchema -update` to regenerate `docs/public/config.schema.json`; update `docs/examples/`, `README.md` and the guides that name the key, such as `docs/guide/quickstart.md`, `docs/guide/deployment.md` and `docs/guide/troubleshooting.md`; then `make check`, `make docs-build` and `make docs-check` |
| A metric: its name, type or labels | The `change-metric` skill: update the queries and alerts of `docs/guide/monitoring.md` and `docs/guide/troubleshooting.md` that use it, then `make check`, `make docs-build` and `make docs-check` |
| A set type, the format of a set value or a ceiling of a set (`internal/sets/`) | `make check` and `make fuzz`, then update the `sets` section of `docs/reference/configuration.md`, `docs/guide/sets.md` and `docs/architecture/sets-and-refresh.md`, and run `make docs-build` and `make docs-check` |
| The reading of a GeoJSON document, its ceilings, the index or the lookup of a point (`internal/area/`), or `contains` on an area set | `make check` and `make fuzz`, then update `sets.<name>.type`, `sets.<name>.file` and `sets.<name>.max_entries` in `docs/reference/configuration.md`, `Sets` in `docs/reference/expressions.md`, `docs/reference/failure-modes.md` and the areas of `docs/guide/sets.md`, and run `make docs-build` and `make docs-check` |
| The check of the file of a set or the availability of a set (`internal/source/`) | `make check`, then update `sets.<name>.refresh`, `max_staleness` and `on_unavailable` in `docs/reference/configuration.md`, `docs/reference/failure-modes.md`, `docs/guide/sets.md`, the set alerts of `docs/guide/monitoring.md`, `docs/guide/troubleshooting.md` and `docs/architecture/sets-and-refresh.md`, and run `make docs-build` and `make docs-check` |
| The reading of a database, its ceiling, its records or their lookups (`internal/enrichment/`), or the check of its file | `make check` and `make fuzz`, then update the `enrichment` section of `docs/reference/configuration.md`, `geo` and `asn` in `docs/reference/expressions.md`, `docs/reference/failure-modes.md`, `docs/guide/enrichments.md`, the database alerts of `docs/guide/monitoring.md`, `docs/guide/troubleshooting.md` and `docs/architecture/sets-and-refresh.md`, and run `make docs-build` and `make docs-check` |
| The analysis of the user-agent header, its tables of names or its cache (`internal/useragent/`), or an update of `github.com/LumenResearch/uasurfer` or `github.com/monperrus/crawler-user-agents` | `make check` and `make fuzz`: the tests fail on a browser, operating system or device of uasurfer without a name, on a pattern of crawler-user-agents that is not a literal and has no name in `crawlerPatternNames`, on an entry of `crawlerPatternNames` or `crawlerAliases` that the list no longer has, on two bot names, of the list or of uasurfer, that differ only in case, spaces, `-` and `_` (one spelling in `crawlerAliases` or `crawlerPatternNames`), on a bot name that is not a valid value of a `string` set, such as one with a `#`, which starts a comment in the file of a set (a name in `crawlerPatternNames`), and on a JSON of crawler-user-agents that does not match its crawlers one to one: the descriptions of the bots come from the module's unexported variable `crawlersJson` through `//go:linkname`, which the build does not check, so a variable renamed, or retyped so that tessera cannot read its bytes as the JSON, does not fail the build but gives empty descriptions and fails the tests that read them, `TestCrawlerDescriptions` first of all (what to do: [CONTRIBUTING.md § Dependabot](CONTRIBUTING.md#dependabot)); a reworded description fails only an `eval` example of `docs/reference/cli.md` that shows it (`TestDocumentedEval`): update the example. Give every new pattern a name in `crawlerPatternNames`, plain text or not, unless its text is already the name of the product, such as `curl`, or it names a bot of uasurfer (`crawlerAliases`), by the naming rules of [CONTRIBUTING.md § Dependabot](CONTRIBUTING.md#dependabot). Then update `enrichment.user_agent` in `docs/reference/configuration.md`, `ua` in `docs/reference/expressions.md`, the cache metrics in `docs/reference/metrics.md`, `docs/guide/enrichments.md` and the user-agent cache in `docs/architecture/sets-and-refresh.md`, and run `make docs-build`, which writes the bot names reference again, and `make docs-check` |
| The bot names reference or the program that writes it (`internal/botnames/`) | `make check`, then `make docs-build` and `make docs-check` |
| The custom metrics: their evaluation (`internal/engine/`), their queue, workers, series, ceiling or support metrics (`internal/custommetrics/`), their events (`internal/telemetry/`) or their wiring in `serve` (`internal/app/`) | `make check`, `make bench` before and after, and `make test-e2e` when Docker is available; then update `metrics` in `docs/reference/configuration.md`, Custom metrics in `docs/reference/metrics.md` and in `docs/reference/expressions.md`, `docs/reference/logs.md`, `docs/reference/failure-modes.md`, `docs/guide/custom-metrics.md`, the custom metric alerts of `docs/guide/monitoring.md`, `docs/architecture/request-flow.md` and the reads and bounds of a custom metric in `docs/architecture/security.md`, and run `make docs-build` and `make docs-check` |
| How the upstream headers or the decision fields are computed or sent (`internal/engine/`, `internal/extauthz/`, `internal/telemetry/`) | `make check`, and `make test-e2e` when Docker is available, then update `upstream.headers` and `log.decision_fields` in `docs/reference/configuration.md`, `docs/reference/expressions.md`, `docs/reference/grpc-api.md`, `docs/reference/logs.md`, `docs/guide/responses-and-logs.md`, `docs/guide/troubleshooting.md`, `docs/architecture/request-flow.md` and the upstream headers and secrets in `docs/architecture/security.md`, and run `make docs-build` and `make docs-check` |
| The TLS of the gRPC listener: `server.tls`, the reading and the checks of its files (`internal/app/`), the TLS server and its failed handshakes (`internal/extauthz/`) | `make check`, and `make test-e2e` when Docker is available; then update `server.tls` in `docs/reference/configuration.md`, `docs/reference/grpc-api.md`, the TLS metrics in `docs/reference/metrics.md`, the certificate events in `docs/reference/logs.md`, `docs/reference/failure-modes.md`, `docs/guide/connect-envoy.md`, `docs/guide/deployment.md`, the TLS sections of `docs/guide/envoy-gateway.md` and `docs/guide/contour.md`, the TLS alerts of `docs/guide/monitoring.md`, `docs/guide/troubleshooting.md`, the certificate reload in `docs/architecture/lifecycle.md` and the listeners in `docs/architecture/security.md`, and run `make docs-build` and `make docs-check` |
| The example data of `internal/mmdbtest/` | `go test ./internal/config -run TestExampleDatabases -update` to regenerate the databases of `docs/examples/`, then `make check` |
| The expression language: an attribute, a function, a type or a limit in `internal/expr/` | `make check`, then update `docs/reference/expressions.md`, `docs/architecture/rule-evaluation.md` for a limit or a check of the compilation, and `docs/architecture/security.md` for a limit or a read that a decision field or a custom metric cannot make, and run `make docs-build` and `make docs-check` |
| The adapter, the normalization of the request or the client address (`internal/extauthz/`, `internal/request/`) | `make check`, and `make test-e2e` when Docker is available; then update `docs/architecture/request-flow.md`, Attributes in `docs/reference/expressions.md`, `client_ip` in `docs/reference/configuration.md`, `docs/guide/client-address.md`, the client address sections of `docs/guide/istio.md`, `docs/guide/envoy-gateway.md` and `docs/guide/contour.md` and what a client cannot change in `docs/architecture/security.md`, and run `make docs-build` and `make docs-check` |
| The order of the rules, indeterminate conditions or audit mode (`internal/engine/`) | `make check`, then update `docs/architecture/rule-evaluation.md`, Indeterminate conditions in `docs/reference/expressions.md` and `docs/guide/policy-rules.md`, and run `make docs-build` and `make docs-check` |
| An update of `cel.dev/cel-go`, or what an expression costs: the revision of the cost model of CEL, or the cost of a call that tessera evaluates in place of the interpreter of cel-go (`internal/expr/`) | `make check`: `TestCosts`, `TestCostLimitBoundary` and `TestCostModelRevision` fail when the cost of a condition or the pinned revision 1 changes, which tessera adopts only deliberately, as a change of the expression language (what to do: [CONTRIBUTING.md § Dependabot](CONTRIBUTING.md#dependabot)), with `docs/reference/expressions.md`, the cost limit in `docs/architecture/rule-evaluation.md`, `make docs-build` and `make docs-check`; then `make bench`, before and after |
| The Kubernetes examples (`docs/examples/kubernetes/`), their test (`internal/k8s/`), or the kind version or node image in the Makefile | `make check`, then `make test-k8s` when Docker is available; update the outputs of `docs/guide/kubernetes.md` from a run on kind, and `docs/reference/examples.md`. `docs/guide/istio.md`, `docs/guide/envoy-gateway.md` and `docs/guide/contour.md` deploy the central service from these examples: CI does not run them, so run their commands again by hand on kind, with the version of the product that each names, and copy the outputs. Then `make docs-build` and `make docs-check` |
| `serve`, the responses to Envoy, the `Dockerfile` or `internal/e2e/` | `make check`, then `make test-e2e` when Docker is available; update `docs/reference/cli.md` or `docs/reference/grpc-api.md`, the startup and the shutdown in `docs/architecture/lifecycle.md`, the responses in `docs/architecture/request-flow.md`, and the guides that run tessera: `docs/guide/quickstart.md`, `docs/guide/connect-envoy.md`, `docs/guide/deployment.md`, `docs/guide/istio.md`, `docs/guide/envoy-gateway.md` and `docs/guide/contour.md`; then `make docs-build` and `make docs-check` |
| The admin endpoints (`internal/admin/`) | `make check`, then update `docs/reference/admin-endpoints.md`, readiness in `docs/architecture/lifecycle.md`, the admin listener in `docs/architecture/security.md` and the guides that use them, such as `docs/guide/deployment.md` and `docs/guide/monitoring.md`, and run `make docs-build` and `make docs-check` |
| A log event or its fields (`internal/telemetry/`) | `make check`, then update `docs/reference/logs.md`, the queue of decision events in `docs/architecture/request-flow.md` and the lines that the guides quote (`git grep -n 'msg=<event>' -- docs/guide`), and run `make docs-build` and `make docs-check` |
| What tessera does when data is missing, an expression fails or it is overloaded | `make check`: `TestFailureModes` fails on a row of `docs/reference/failure-modes.md` that the map ties to no test, on a row whose "What tessera does" cell changed, and on a test that does not exist. Name the tests that prove a new or changed row in `internal/failuremodes/failuremodes_test.go`, or write them, with the hash that the failure gives. Then update `docs/reference/failure-modes.md`, `docs/architecture/failure-behavior.md` and `docs/guide/troubleshooting.md`, and run `make docs-build` and `make docs-check` |
| The engine, the expressions, the sets, the areas, the databases, the analysis of the user-agent header or the custom metrics, for speed or memory | `make bench`, before and after. For memory, update the memory of an entry in `sets.<name>.max_entries`, `enrichment.user_agent.cache_entries`, `metrics.custom.<name>.max_series` and "Database files" of `docs/reference/configuration.md`, run `make bench-load`, and update the figures of "Size the memory" in `docs/guide/kubernetes.md` |
| The load measurement: `internal/e2e/load_test.go`, `internal/e2e/loadreport_test.go`, `internal/e2e/loadgen/`, `internal/e2e/testdata/load.yaml` or `load-small.yaml` | `make check`, then `make bench-load`. The constants of the memory rule in `load_test.go` are those of "Size the memory" in `docs/guide/kubernetes.md`: change them together |
| The output of a command, or an error message | `make check`: `TestDocumentedEval` compares the output of `tessera eval` with `docs/reference/cli.md`. Update the copies that no test checks, in the guides, `docs/index.md` and `README.md`, then run `make docs-build` and `make docs-check` |
| A version reference (image tag, download URL, asset name) | `make check`, then `make docs-build` and `make docs-check` |
| The configuration reference, the metrics reference, a `yaml [config.yaml]` snippet or `docs/examples/` | `make check`, then `make docs-build` and `make docs-check` |
| Other documentation | `make docs-build`, then `make docs-check` |
| `AGENTS.md`, `CLAUDE.md`, `.agents/` or `.claude/` | `make check` |
| `skills/` (the skill for users) | `make check`, then `make docs-build`, which checks the addresses of the site that the skill names |
| A Go module: `go.mod` or `go.sum` | `make licenses`, then `make check` |
| `.github/workflows/` or `.github/dependabot.yml` | `make workflows-check`, and `make workflows-audit` when `uvx` is installed. For the checks, attestations and SBOMs of `release.yml`, update `RELEASING.md` and the release chain in `docs/architecture/security.md`, then run `make docs-build` and `make docs-check` |
| `.goreleaser.yaml` or `Dockerfile` | `make release-check`, and `make release-snapshot` when Docker is available; then update `docs/reference/container-image.md`, `docs/guide/installation.md` and the release chain in `docs/architecture/security.md`, and run `make docs-build` and `make docs-check` |

Report a check you could not run, and why, instead of skipping it silently.

## Repository map

```text
cmd/tessera/            Entry point
internal/cli/           Commands: serve, eval, help, version (text or --output json), config validate|print
internal/config/        The configuration file: types, defaults, strict reading, checks, printing, JSON Schema
internal/app/           serve: builds the components, opens the listeners, shuts down on a signal; the certificate of server.tls, checked at each new connection
internal/extauthz/      Adapter between Envoy and tessera: gRPC Check and health services, upstream headers, TLS and its failed handshakes; the only importer of Envoy types
internal/request/       The request that tessera decides, independent of Envoy, and its client address
internal/expr/          Expression environment: CEL types, request, client, sets, geo, asn, ua and decision attributes, address and set functions, limits, the reads of decision fields and custom metrics, the label heuristic
internal/engine/        Decides a request with the ordered rules of the policy, on one snapshot of the sets and one of the databases; upstream headers, decision fields, evaluation of the custom metrics
internal/sets/          Set types (cidr, asn, string, area), strict parsers of their values, immutable copies, the store of snapshots
internal/area/          The polygons of an area set: strict streaming GeoJSON reader with its ceilings, flat arrays, packed R-tree, bands, lookup of a point
internal/enrichment/    MMDB databases of geo and asn: strict reading from a buffer, typed records, lookups, the store of snapshots
internal/useragent/     The analysis of the user-agent header that ua reads: the names of browsers, operating systems and bots, the bounded cache
internal/botnames/      Documentation only: the program that writes the bot names reference at make docs-build and make docs-dev; not in the binary
internal/source/        Reads a set or a database from a file, with the identity of what it read, and the identity of a file; the refreshers that keep them up to date
internal/admin/         Admin listener: /livez, /readyz, /metrics
internal/metrics/       Prometheus metrics on a private registry; test against docs/reference/metrics.md
internal/custommetrics/ Custom metrics of metrics.custom: queue and workers, series with their ceiling, collector with the support metrics
internal/telemetry/     Log events, in logfmt or JSON; the decision event and its fields, its queue, and the rate-limited reports
internal/mmdbtest/      Tests only: a writer of MMDB databases, databases of example data, and databases as large as GeoLite2 for the benchmarks
internal/tlstest/       Tests only: certificate authorities, certificates and keys generated for the tests, never committed
internal/e2e/           Tests only, build tag e2e: Envoy, a tessera image and an upstream in Docker; with the tag load too, the load measurement; without a tag, the tests of its report
internal/e2e/loadgen/   Tests only: the load generator and the memory sampler of the load measurement, run in containers
internal/k8s/           Tests only: the Envoy image of the Kubernetes examples; behind the build tag k8s, the examples on a kind cluster
internal/failuremodes/  Tests only: each row of the failure table tied to the tests that prove it
internal/release/       Tests only: version references in README.md, the docs and the Kubernetes examples, and none in the skill for users
internal/agentdocs/     Tests only: consistency of this file, CLAUDE.md and the skills, the skill for users included
docs/                   Site: guide/ (what tessera is and how it works, quickstart, installation, how-to guides to connect Envoy, deploy, write the policy, monitor and configure tessera with an AI agent, troubleshooting), architecture/ (the mechanisms: request flow, rule evaluation, sets and refresh, failure behavior, startup and shutdown, security model), reference/ (configuration, configuration examples, expressions, bot names, CLI, gRPC API, admin endpoints, metrics, logs, failure modes, container image, versioning, changelog)
docs/examples/          Complete configurations and the Kubernetes manifests, loaded by tests and included in the pages
docs/public/            Static files of the site, such as config.schema.json (generated by a test)
docs/.vitepress/        Site configuration, navigation, theme, and the files for AI agents with the skill for users (llms.ts)
docs/scripts/           Link and diagram checks, and the assembly of the site with versions
skills/                 The skill for users who deploy tessera, published by the site; not instructions for you
```

Each package under `internal/` has one role. A new package gets a line here and in [CONTRIBUTING.md § Code map](CONTRIBUTING.md#code-map).

## Design rules

These hold across the code base, and are the same as in [CONTRIBUTING.md § Design rules](CONTRIBUTING.md#design-rules). Do not weaken one without the maintainer's agreement.

1. **A decision does no I/O**. The request path reads memory only. Networks, disks and databases are touched in the background.
2. **Fail closed**. A condition that cannot be evaluated counts against allowing: a `deny` rule denies, an `allow` rule does not match. Missing data never turns a denial into an allow, unless the configuration declares otherwise for that data.
3. **Configuration is immutable; data refreshes.** Everything in the file is built and validated before any socket opens. Sets, databases and certificates are replaced atomically.
4. **Every resource has a configured ceiling.** tessera refuses excess work instead of queueing it.
5. **Nothing a client writes becomes a label of a built-in metric**, or an unbounded cache key. A user-defined metric of `metrics.custom` has labels that the user's expressions compute, and a configured ceiling of series.
6. **No secrets or request data in errors.** Configuration errors never repeat configured values.
7. **`internal/` is not a public API.** The public interfaces are the configuration file, the expression language, the CLI, the responses to Envoy, the admin endpoints, metric names, types, labels and buckets, log events and fields, the container image and the release asset names. An incompatible change to one of them is a breaking change (see [Pull requests](#pull-requests)). [Versioning](docs/reference/versioning.md#public-interface) is the exact list: it names the compatible additions, such as a new key, flag, metric, label value, log field or log field value, and it leaves out what the commands print, except the log events of `tessera serve`. It also leaves out the names and the descriptions that `ua.bot.name` and `ua.bot.description` give.
8. **The engine does not know Envoy.** It takes a normalized request and returns a decision. The translation to and from `ext_authz` lives in one adapter package.

## Code and tests

- Write everything in English: code, comments, commit messages, pull requests, the documentation and this file.
- Format with `make fmt`. There is no linter beyond `go vet`.
- Tests use the standard `testing` package only, with no assertion library. Reuse the helpers in the tests of the package you change, such as `execute` in `internal/cli/cli_test.go`, before writing new ones.
- Test the observable contract (the decisions tessera returns, the CLI output and exit statuses, failure modes, resource limits) rather than internals. Every behavior change comes with a test, and the suite passes with the race detector.
- Use example data only: `example.com` hostnames, the documentation IP ranges `192.0.2.0/24`, `198.51.100.0/24`, `203.0.113.0/24` and `2001:db8::/32`, the RFC 1918 ranges for proxies, and the reserved AS numbers `64496` to `64511`; a benchmark that needs more IPv4 networks than the documentation ranges hold generates them in `240.0.0.0/4`, reserved for future use. Two exceptions: coordinates and polygons can be those of real places, and a `user-agent` header can be the real header of a browser or a program, URLs included. Never real credentials, and no other real hostnames or addresses.
- Ask before adding a Go module or an npm package. `docs/package.json` and `docs/package-lock.json` change together.

## Documentation

Every behavior change updates the documentation in the same pull request. The rules are in [CONTRIBUTING.md § Documentation](CONTRIBUTING.md#documentation) and the procedure in the `write-docs` skill; the ones agents break most often:

- Document what the code does today, never planned behavior, and mention only public interfaces: no Go package, type or test names.
- Write each paragraph and each list item on one line, in US English, second person and present tense. tessera is always lowercase, in bold at its first mention in the prose of each page. No "simply", "just" or "easy", no superlatives, no performance claims.
- Write short sentences, one idea each and 30 words at most, without chains of "of": "the set file", not "the file of a set". The older reference pages still have longer sentences: shorten the ones you touch, and leave the others alone. Use the [terms](docs/guide/how-tessera-works.md#terms) of "How tessera works", one word for one thing. Where a reader may not know a term, link its first use to the page that explains it, or define it in the same sentence.
- Open each page with at most 50 words on what the reader gets, without listing its sections, and give it a frontmatter `description` of one sentence, at most 160 characters.
- A how-to guide has a task as its title and ends with "Verify it", then two to four links. Quickstart, Installation and Troubleshooting are not how-to guides: each step or section carries its own check. Follow every command that the reader runs with its output, copied from a run. A reference page has no steps.
- Keep each fact in its home (values in `docs/reference/`, tasks in `docs/guide/`, mechanisms in `docs/architecture/`) and link to it. A code change updates every page that states its facts, the guides that quote it included (see [Checks to run before you finish](#checks-to-run-before-you-finish)).
- Every `.md` file under `docs/` becomes a published page: put nothing else there, agent instructions included.
- `make docs-build` and `make docs-dev` write `docs/reference/bot-names.md`, the bot names reference, from the code, and Git ignores it: never edit it. Its names come from `internal/useragent/`, its text from `internal/botnames/`.
- A page names the release it documents with the placeholder `{{VERSION}}`, never the version itself. A Go test in `make check` reads the version references in the pages and in `README.md`, and fails on a literal version where the placeholder belongs. A file that pages include with `<<<` is not replaced: the Kubernetes examples name the image of tessera with the version of `.release-please-manifest.json`, on a line that ends with `# x-release-please-version`, and `release-please-config.json` lists them in `extra-files`, so that the Release PR updates them; the build removes the marker from the pages.
- Go tests in `make check` also compare the configuration reference with the code and the metrics reference with the registry, and load every `yaml [config.yaml]` snippet and every file in `docs/examples/`: follow the formats in [CONTRIBUTING.md § Pages guarded by tests](CONTRIBUTING.md#pages-guarded-by-tests). Prose and free-text constraints are not checked: verify them against the code yourself.
- In every example of a rule, write its keys in the order `name`, `description`, `action`, `mode`, `when`, `response`, and those of `response` in the order `status`, `body`, `headers`: `TestRuleKeyOrder` checks the snippets, `docs/examples/` and `internal/e2e/testdata/`. tessera itself reads the keys in any order.

## Pull requests

Pull requests are squash-merged: the title becomes the commit on `main`, and release-please reads it to choose the next version and write the changelog. The full rules are in [CONTRIBUTING.md § Commit messages and pull request titles](CONTRIBUTING.md#commit-messages-and-pull-request-titles), and the procedure in the `prepare-pr` skill.

- Title: `<type>(<optional scope>)<optional !>: <description>`, with the description in the imperative, starting with a lowercase letter, without a final period.
- Types: `feat` (a capability users can see), `fix`, `perf`, `deps` (Go modules, Go version, base image), `revert`, `docs`, `refactor`, `test`, `build`, `ci`, `chore`. A check rejects any other.
- A behavior change comes with its tests and its user documentation in the same pull request.
- A breaking change takes `!` and ends the description with a paragraph that starts with `BREAKING CHANGE: ` and explains the migration. An addition that [Compatible additions](docs/reference/versioning.md#compatible-additions) lists is not breaking, nor is a change to what a command prints, such as the output of `tessera eval`: no `!`. A configuration change renames or removes a key; it never gives an existing key a new meaning.
- In the description, start no line with `BREAKING CHANGE:`, `Release-As:` or a type followed by a colon, and write `BREAKING-CHANGE:` nowhere, unless you mean it: release-please reads such lines anywhere.
- Never edit `CHANGELOG.md` or `.release-please-manifest.json`, and never create tags: release-please and the Release workflow own them.

## CI, workflows and release tooling

- Actions are pinned to full commit SHAs, workflows start with no permissions and each job requests only what it needs, and checkouts do not persist credentials. Keep it that way in any workflow you touch.
- The govulncheck, actionlint, go-licenses, zizmor, GoReleaser, syft and kind versions, and the kind node image, are Makefile variables. GoReleaser, syft and zizmor are repeated as inputs in `.github/workflows/ci.yml` and `release.yml`: change them together.

## Boundaries

- Never read, print or commit `.env` files, `.aws/`, `config.local.yaml` or any credential.
- Never commit build output: `bin/`, `dist/`, `.cache/`, `docs/node_modules/`, `docs/.vitepress/dist/`, `docs/reference/bot-names.md`.

## Code review

When you review a change, check that:

- a behavior change has its tests and its documentation in the same pull request;
- the design rules above still hold, and every new limit or resource is bounded and documented;
- a change to a public interface is marked as breaking, with a migration in the description;
- the documentation states each fact in its home, matches the code and describes no planned behavior;
- the pull request title has the type that matches what users get.

## Skills

Skills are step-by-step procedures for recurring tasks, in the [Agent Skills](https://agentskills.io/) format. Codex, Antigravity and other tools read them from `.agents/skills/`. Claude Code reads `.claude/skills/`, where each skill is a symbolic link to its directory in `.agents/skills/`. Use the skill that matches your task; if your tool does not load skills, read its `SKILL.md`.

| Skill | Use it to |
| --- | --- |
| `change-config-field` | Add, change, rename or remove a configuration key. |
| `change-metric` | Add, change, rename or remove a metric. |
| `write-docs` | Write or edit a documentation page. |
| `prepare-pr` | Verify a change and write its pull request title and description. |

To change or add a skill, follow [CONTRIBUTING.md § AI coding agents](CONTRIBUTING.md#ai-coding-agents).

The directory `skills/` is not for you: it holds `deploy-tessera`, the skill that the documentation site publishes for users who deploy tessera. Update it in the change that alters how tessera is configured, deployed or verified. It is read away from the repository: it links to the published documentation by URL, and names no file of the repository and no version. The dotted configuration keys that it writes in code spans, the keys of its `yaml [config.yaml]` blocks, the attributes, the `tessera` commands and flags, the built-in metrics and the log events written `msg=<event>` must exist in the reference pages, and a YAML block needs a title (`TestUserSkills`, `TestRepositoryVersionReferences`).
