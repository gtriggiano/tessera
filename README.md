<p align="left">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/public/banner-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset="docs/public/banner-light.svg">
    <img alt="tessera — External authorization for Envoy, rule by rule" src="docs/public/banner-light.svg" width="680">
  </picture>
</p>

[![Latest release](https://img.shields.io/github/v/release/gtriggiano/tessera?sort=semver)](https://github.com/gtriggiano/tessera/releases/latest) [![CI](https://github.com/gtriggiano/tessera/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/gtriggiano/tessera/actions/workflows/ci.yml) [![OpenSSF Scorecard](https://api.scorecard.dev/projects/github.com/gtriggiano/tessera/badge)](https://scorecard.dev/viewer/?uri=github.com/gtriggiano/tessera)

**tessera** is an external authorization service for [Envoy](https://www.envoyproxy.io/).

Envoy asks it about each HTTP request through the `ext_authz` filter, and tessera allows or denies the request with ordered rules declared in one YAML file. A rule reads who sends the request (address, network, location, client software) and what it asks for (host, method, path, headers).

tessera is a single Go binary, with a gRPC listener for Envoy and a separate admin listener for health checks and Prometheus metrics. The gRPC listener can speak TLS, and require a client certificate.

## Features

- Ordered `allow` and `deny` rules whose conditions are [CEL](https://cel.dev/) expressions on the request and on the client address. The first rule that matches decides, and a required default action decides the rest.
- The country, city, location and autonomous system of the client address, from MaxMind DB files, and the browser, operating system, device or bot that the `user-agent` header names.
- Sets of networks, AS numbers, strings or geographic areas, written in the configuration or read from local files. tessera replaces a set or a database when its file changes, without a restart.
- Decisions that read memory only and fail closed: a condition that cannot be evaluated never allows a request, and every resource has a configured ceiling.
- Audit mode for a rule or for the whole policy, and `tessera eval`, which shows rule by rule how a request is decided, without Envoy.
- A status, body and headers of your choice for denied requests, and headers of your own on the requests that Envoy sends on, such as the client's country.
- logfmt or JSON log events for the decisions you select, Prometheus metrics with counters that you define, liveness and readiness endpoints, and a graceful shutdown on SIGINT or SIGTERM.

## Quickstart

Save this policy as `config.yaml`. It keeps AI crawlers out of a site, hides the admin pages outside the office network, and lets anyone read the public site. tessera tries the rules in order, and the first one that matches decides:

```yaml
enrichment:
  user_agent: {}

sets:
  office:
    type: cidr
    values:
      - 203.0.113.0/24
      - 2001:db8:cafe::/48

policy:
  default_action: deny
  rules:
    - name: ai-crawlers
      description: AI crawlers stay out of the site.
      action: deny
      when: ua.is_bot && ua.bot.name in ["OpenAI GPTBot", "Claude Bot", "Common Crawl Bot", "Perplexity Bot"]
      response:
        status: 403
        body: No AI crawlers, please.

    - name: admin
      description: The admin pages, from the office only.
      action: deny
      when: request.path.startsWith("/admin") && !sets.office.contains(client.ip)
      response:
        status: 404

    - name: public-site
      description: The public site, read only.
      action: allow
      when: request.host == "www.example.com" && request.method in ["GET", "HEAD"]
```

Run tessera from its container image, with `config.yaml` mounted where the image reads it:

<!-- x-release-please-start-version -->
```sh
alias tessera='docker run --rm -v "$PWD/config.yaml:/etc/tessera/config.yaml:ro" ghcr.io/gtriggiano/tessera:1.0.1'
```
<!-- x-release-please-end -->

Check the configuration:

```sh
tessera config validate
```

```text
configuration valid
```

Then ask tessera how it decides a request, without Envoy. A request from GPTBot, OpenAI's crawler, gets the 403 of the first rule:

```sh
tessera eval --host www.example.com --path /docs \
  --header 'user-agent: Mozilla/5.0 AppleWebKit/537.36 (KHTML, like Gecko; compatible; GPTBot/1.2; +https://openai.com/gptbot)'
```

```text
ua.bot.name  "OpenAI GPTBot"
ua.is_bot    true

ai-crawlers  true -> deny  AI crawlers stay out of the site.

decision: deny (rule ai-crawlers, reason rule)
response: status 403
```

A browser that asks for the admin pages from outside the office gets a 404:

```sh
tessera eval --ip 192.0.2.10 --host www.example.com --path /admin/users
```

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

From the office, with `--ip 203.0.113.7`, the same request reaches the last rule: `decision: allow (rule public-site, reason rule)`.

In production, `tessera serve` answers the `ext_authz` filter of Envoy. The [quickstart guide](https://gtriggiano.github.io/tessera/guide/quickstart.html) runs both with Docker Compose, the [installation guide](https://gtriggiano.github.io/tessera/guide/installation.html) covers the release binaries for Linux and macOS, and the [documentation](https://gtriggiano.github.io/tessera/) covers the rest.

An AI coding agent can configure and deploy tessera with the [`deploy-tessera`](skills/deploy-tessera/SKILL.md) skill: install it with `npx skills add https://gtriggiano.github.io/tessera`. The site also publishes [`llms.txt`](https://gtriggiano.github.io/tessera/llms.txt) and a Markdown version of every page ([Configure tessera with an AI agent](https://gtriggiano.github.io/tessera/guide/ai-agents.html)).

## Development

You need Go, at the version in [`go.mod`](go.mod), and on Linux and Windows a C compiler for the race detector. `make check` is the gate for every change: formatting, modules, `go vet`, the tests with the race detector, and the build. See [CONTRIBUTING.md](CONTRIBUTING.md) for the requirements, the checks, the documentation rules and the format of pull request titles, and [RELEASING.md](RELEASING.md) for the release process. Report a vulnerability as [SECURITY.md](SECURITY.md) describes.

## License

tessera is released under the [Apache License 2.0](LICENSE). The copyright notice is in [NOTICE](NOTICE). The licenses and notices of the third-party software built into the binary are in [THIRD_PARTY_LICENSES](THIRD_PARTY_LICENSES), which the release archives and the container image contain too.
