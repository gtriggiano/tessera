---
layout: home
hero:
  name: tessera
  text: External authorization for Envoy, rule by rule.
  tagline: >-
    A single Go binary, one YAML file.

    It allows or denies each request from who sends it and what it asks for.
  image:
    src: /logo.svg
    alt: tessera
  actions:
    - theme: brand
      text: Quickstart
      link: /guide/quickstart
    - theme: alt
      text: What is tessera?
      link: /guide/what-is-tessera
    - theme: alt
      text: How it works
      link: /guide/how-tessera-works
features:
  - icon: >-
      <svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="3" y="4" width="18" height="16" rx="2" stroke="var(--vp-c-text-1)"/><line x1="7" y1="9" x2="17" y2="9" stroke="var(--vp-c-text-1)"/><line x1="7" y1="12" x2="17" y2="12" stroke="var(--vp-c-brand-1)"/><line x1="7" y1="15" x2="13" y2="15" stroke="var(--vp-c-text-1)"/></svg>
    title: Rules in order
    details: >-
      Allow and deny rules in one YAML file, with conditions written in CEL.
      The first rule that matches decides.
    link: /guide/policy-rules
    linkText: Write policy rules
  - icon: >-
      <svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 21s-6-5.3-6-10a6 6 0 0 1 12 0c0 4.7-6 10-6 10z" stroke="var(--vp-c-text-1)"/><circle cx="12" cy="11" r="2" fill="var(--vp-c-brand-soft)" stroke="var(--vp-c-brand-1)"/></svg>
    title: Who sends the request
    details: >-
      Country, city and autonomous system of the client address from MaxMind
      DB files, and browser, device or bot from the user-agent header.
    link: /guide/enrichments
    linkText: Enrich requests
  - icon: >-
      <svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M4 7h9M4 12h6M4 17h5" stroke="var(--vp-c-text-1)"/><path d="M20 13a4 4 0 1 1-1.2-2.85" stroke="var(--vp-c-brand-1)"/><path d="M20 7.5v3h-3" stroke="var(--vp-c-brand-1)"/></svg>
    title: Lists that update on their own
    details: >-
      Sets of networks, AS numbers, strings or geographic areas, read from
      files and replaced when the files change, without a restart.
    link: /guide/sets
    linkText: Use sets
  - icon: >-
      <svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 3l7 3v5c0 4.5-3 8.5-7 10-4-1.5-7-5.5-7-10V6l7-3z" stroke="var(--vp-c-text-1)"/><path d="M9 12l2 2 4-4.5" stroke="var(--vp-c-brand-1)"/></svg>
    title: Fails closed
    details: >-
      A condition that cannot be evaluated never allows a request. Decisions
      read memory only, and every resource has a configured ceiling.
    link: /reference/failure-modes
    linkText: Failure modes
  - icon: >-
      <svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="3" y="4" width="18" height="16" rx="2" stroke="var(--vp-c-text-1)"/><path d="M7 10l3 2.5L7 15" stroke="var(--vp-c-brand-1)"/><line x1="12" y1="15" x2="16" y2="15" stroke="var(--vp-c-brand-1)"/></svg>
    title: Try before you enforce
    details: >-
      tessera eval shows, rule by rule, how a request is decided, without
      Envoy. Audit mode reports denials without applying them.
    link: /guide/policy-rules#audit-a-policy
    linkText: Audit a policy
  - icon: >-
      <svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="3" y="4" width="18" height="16" rx="2" stroke="var(--vp-c-text-1)"/><polyline points="6 13 9 13 11 8.5 13 15.5 15 11.5 18 11.5" stroke="var(--vp-c-brand-1)"/></svg>
    title: Logs, metrics and health checks
    details: >-
      A log event for each decision you select, Prometheus metrics with
      counters you define, liveness and readiness on a separate listener.
    link: /guide/monitoring
    linkText: Monitor with Prometheus
---

## How it works

**tessera** answers one question for Envoy, for each HTTP request: allow or deny. Envoy's `ext_authz` filter sends tessera the host, method, path and headers of the request, and the address it came from. tessera decides with the rules of one YAML file.

Envoy calls the gRPC listener of tessera. Orchestrators and Prometheus use a separate admin listener.

```mermaid
flowchart TB
  accTitle: tessera in a deployment
  accDescr: A client sends a request to Envoy. Envoy's ext_authz filter sends a Check to the tessera gRPC listener. The policy rules read the sets and databases in memory to make a decision. The listener sends a CheckResponse back to Envoy. Envoy forwards an allowed request to the upstream and sends the denial response to the client for a denied request. tessera checks the set and database files in the background. Orchestrators and Prometheus use the separate admin listener for liveness, readiness and metrics.
  C["Client"]
  E["Envoy<br/>(ext_authz filter)"]
  U["Upstream"]
  O["Orchestrator,<br/>Prometheus"]
  subgraph tessera
    G["gRPC listener"]
    R["Policy rules"]
    D["Sets and databases<br/>(in memory)"]
    A["Admin listener"]
  end
  F[("Set files,<br/>MaxMind DB files")]
  C --> E
  E -->|"allowed requests"| U
  E -->|"Check"| G
  G -->|"CheckResponse"| E
  O -->|"/livez, /readyz,<br/>/metrics"| A
  G --> R
  R -->|"decision"| G
  D --> R
  F -.->|"checked in the background"| D
```

- **A decision does no I/O.** tessera loads the configuration, the sets and the databases before it opens a socket. A decision reads memory only.
- **Failures close.** When a condition cannot be evaluated, for example because the client address is missing, a `deny` rule denies and an `allow` rule does not match.
- **The data updates, the configuration does not.** tessera replaces a set or a database when its file changes. A change to the configuration file takes effect at the next start.

[How tessera works](./guide/how-tessera-works.md) follows a request through each step.

## Quick start

Save the policy of three rules in [A first policy](#a-first-policy), below, as `config.yaml`. Then ask tessera how it decides a request. `tessera eval` needs no Envoy.

**Docker:**

```sh
docker run --rm -v "$PWD/config.yaml:/etc/tessera/config.yaml:ro" \
  ghcr.io/gtriggiano/tessera:{{VERSION}} \
  eval --ip 192.0.2.10 --host www.example.com --path /admin/users
```

**Binary:**

Download the build for your platform:

::: code-group

```sh [Linux amd64]
curl -fsSL https://github.com/gtriggiano/tessera/releases/download/v{{VERSION}}/tessera_{{VERSION}}_linux_amd64.tar.gz | tar -xz tessera
sudo install -m 0755 tessera /usr/local/bin/tessera
```

```sh [Linux arm64]
curl -fsSL https://github.com/gtriggiano/tessera/releases/download/v{{VERSION}}/tessera_{{VERSION}}_linux_arm64.tar.gz | tar -xz tessera
sudo install -m 0755 tessera /usr/local/bin/tessera
```

```sh [macOS amd64]
curl -fsSL https://github.com/gtriggiano/tessera/releases/download/v{{VERSION}}/tessera_{{VERSION}}_darwin_amd64.tar.gz | tar -xz tessera
sudo install -m 0755 tessera /usr/local/bin/tessera
```

```sh [macOS arm64]
curl -fsSL https://github.com/gtriggiano/tessera/releases/download/v{{VERSION}}/tessera_{{VERSION}}_darwin_arm64.tar.gz | tar -xz tessera
sudo install -m 0755 tessera /usr/local/bin/tessera
```

:::

```sh
tessera eval --config config.yaml --ip 192.0.2.10 --host www.example.com --path /admin/users
```

Either way, tessera shows the result of each rule, and the decision:

```text
client.ip     192.0.2.10
request.path  "/admin/users"
ua.bot.name   ""
ua.is_bot     false

ai-crawlers  false         AI crawlers stay out of the site.
admin        true -> deny  The admin pages, from the office only.

decision: deny (rule admin, reason rule)
response: status 404
```

Then start the server. It listens for Envoy on port `9001`, and serves health checks and metrics on port `9090`:

::: code-group

```sh [Docker]
docker run --rm --read-only \
  -p 127.0.0.1:9001:9001 -p 127.0.0.1:9090:9090 \
  -v "$PWD/config.yaml:/etc/tessera/config.yaml:ro" \
  ghcr.io/gtriggiano/tessera:{{VERSION}}
```

```sh [Binary]
tessera serve --config config.yaml
```

:::

tessera logs a `ready` event once both listeners are open. Check it from a second terminal:

```sh
curl http://127.0.0.1:9090/readyz
```

```text
ready
```

Neither listener has authentication. The Docker command publishes both ports on the loopback address only, while the binary listens on every interface of your machine: [Deploy and shut down](./guide/deployment.md#expose-each-port-to-its-clients-only) shows how to restrict them.

Where to go next:

- [Quickstart](./guide/quickstart.md): put Envoy in front of tessera with Docker Compose.
- [Installation](./guide/installation.md): verify a download, or build from source.
- [Connect Envoy](./guide/connect-envoy.md): configure the `ext_authz` filter.

## A first policy

Only `policy.default_action` is required:

<<< @/examples/minimal.yaml{yaml}

That configuration denies every request. Rules decide before the default action, in the order of the file:

<<< @/examples/quickstart.yaml{yaml}

[Write policy rules](./guide/policy-rules.md) explains how tessera applies them. [Configuration examples](./reference/examples.md) has complete configurations with sets, enrichments and custom metrics, and the [configuration reference](./reference/configuration.md) lists every key.
