---
description: "What the public interface of tessera covers, which changes are breaking or compatible, and how release candidates and supported versions work."
---

# Versioning

From version 1.0.0, **tessera** follows [Semantic Versioning 2.0.0](https://semver.org/), applied to the public interface below. Before you move to a new major version, read the **⚠ BREAKING CHANGES** section of the [changelog](./changelog.md): each breaking change there says how to migrate.

## Public interface

These make up the public interface. An incompatible change to any of them is a breaking change:

- **The [configuration file](./configuration.md)**: keys, types, defaults and allowed values. A stricter validation that rejects a file accepted before is a breaking change. A breaking change never gives an existing key a new meaning. It renames or removes the key, so that tessera rejects a file written for the old format instead of reading it differently.
- **The [expression language](./expressions.md)** of rule conditions, upstream headers, decision fields and custom metrics: attributes, types, functions and [limits](./expressions.md#limits). A stricter limit that rejects an expression accepted before is a breaking change. The cost limit counts in units of one revision of the CEL cost model. A change to that revision, or to the cost of a step, is a breaking change when it changes which conditions exceed the limit, in either direction. A condition beyond the limit is [indeterminate](./expressions.md#indeterminate-conditions) and counts against allowing. So a condition that fits the limit after such a change can make a `deny` rule stop denying, or an `allow` rule start allowing, and one that no longer fits can do the opposite.
- **The [CLI](./cli.md)**: commands, flags, the `TESSERA_CONFIG` environment variable and exit statuses. What the commands print is not part of it, except the log events of `tessera serve` (see below).
- **The [responses to Envoy](./grpc-api.md#authorization-service)**: the decision, the status and content of denials, and the headers added to or removed from the request.
- **The [admin endpoints](./admin-endpoints.md)** and their responses.
- **[Metrics](./metrics.md) and [log events](./logs.md)**: metric names, types, labels and buckets, and event names and fields, which alerts and dashboards depend on. Your configuration names a [custom metric](./metrics.md#custom-metrics) and its labels. How tessera exports and counts it is public: the name `tessera_x_<name>_total`, the value `-` of a label without a value, the `max_series` ceiling and its overflows, the queue that drops decisions, and the metrics that describe the custom metrics.
- **The [container image](./container-image.md)**: entrypoint, user, default configuration path, exposed ports and platforms.
- **The names of the [release assets](../guide/installation.md#release-archive)**, which installation scripts depend on.

These are not part of the public interface:

- the Go packages in the repository, which are internal;
- the wording of the documentation, and performance;
- the exact text of error messages on standard error, and of configuration warnings, in the `warning` field of [`config_warning`](./logs.md#config-warning) too;
- the output of [`tessera eval`](./cli.md#tessera-eval), [`tessera version`](./cli.md#tessera-version), [`tessera config validate`](./cli.md#tessera-config-validate), its warnings included, [`tessera config print`](./cli.md#tessera-config-print) and [`tessera help`](./cli.md#tessera-and-tessera-help), and of `tessera eval` and `tessera version` with `--output json` too. A new release can change their fields and their form. In a script, rely on the exit status of a command, such as that of `tessera config validate`. `tessera eval` exits with status 0 whatever the decision: use it to read and try a policy, not in automation.
- the names and the descriptions that `ua.bot.name` and `ua.bot.description` give, and which bot, browser, operating system and device tessera recognizes in a `user-agent` header. Any release can change them. Before you upgrade, compare the names in your sets with the [bot names reference](./bot-names.md) of the new version.

## Compatible additions

A minor release can add to the public interface. These additions are not breaking changes:

- a configuration key whose default keeps the current behavior;
- a command or a flag;
- a metric;
- a value of an existing label;
- a log event;
- a field in an existing log event;
- a value of an existing log field, such as a new `reason`, `cause` or `error`;
- an admin route, at a path that answered 404;
- a line of `/readyz`;
- an attribute, a function or a type of the expression language.

Write alerts, dashboards and log parsers that tolerate these additions: select the events, label values and field values that you need, and ignore the fields and values that you do not know.

A later release can add a field to the [`decision`](./logs.md#decision) event. A field that you declare in [`log.decision_fields`](./configuration.md#log-decision-fields) with the same name takes precedence over it: tessera does not reject your configuration, and the event carries your field under that name.

## Release candidates

Before some releases, a release candidate `X.Y.Z-rc.N` lets you try the next version. A release candidate is a GitHub pre-release with its own image tag, such as `1.0.0-rc.1`. It never becomes the latest release, never moves the [floating image tags](./container-image.md#tags), and is not for production. Its documentation is under `/tessera/next/` until the version is released.

## Supported versions

Only the latest release receives fixes, as a new patch release. Published releases never change: a defect found after a release is fixed in a new version, never by replacing the files or the image of a published one.
