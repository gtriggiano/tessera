---
name: change-metric
description: Add, change, rename or remove a tessera Prometheus metric, with bounded labels, tests and the entry in the metrics reference that a Go test keeps equal to the registry. Use when a task touches internal/metrics or a tessera_ metric name, type or label.
---

# Change a metric

Metric names, types and labels are a public interface: dashboards and alerts depend on them. `TestMetricsReference` compares `docs/reference/metrics.md` with the families that the registry exports, in both directions.

## Decide first

- **New metric, new label value:** a `feat(metrics)` change.
- **Renamed or removed metric, renamed or removed label, changed type or buckets:** a breaking change: `feat(metrics)!:` and a `BREAKING CHANGE: ` footer with the migration (see the `prepare-pr` skill).
- **Labels are bounded** (design rule 5 in `AGENTS.md`). A label value comes from a fixed set, from the configuration or from the build. Nothing a client writes becomes a label value: no host, path, header, address or request ID. The custom metrics of `metrics.custom` are the exception: their labels are the user's expressions, bounded by `max_series`, and their series appear as they are counted.
- **No built-in metric starts with `tessera_x_`**, the prefix of the custom metrics (`config.CustomMetricPrefix`): `tessera_x_<name>_total` is the user's. `TestCustomMetricPrefix` fails on a metric of tessera's own with that prefix.
- **A metric whose behavior does not exist yet:** do not add it. A metric arrives with the code that measures it.

## Steps

1. **Define the metric** in `New()` in `internal/metrics/metrics.go`, with the `tessera` namespace, base units (seconds, bytes), `_total` at the end of a counter name and `_seconds` at the end of a duration. Register it on the private registry, never on the default one. When a package outside `internal/metrics` records it, give `Metrics` a method for that, and pass it from `internal/app`, which builds every component. The support metrics of the custom metrics, `tessera_custom_metric_*`, are the exception: the collector of `internal/custommetrics/` exports them with the custom metrics, and `internal/app` registers it with `Register`.
2. **Decide when its series exist.** Every built-in metric has its series from startup: `New` creates every child that the policy can produce, and the collector of the custom metrics every series of the support metrics, so that the number of series depends on the configuration alone. A metric whose series appear on the first observation, such as a vector without a child yet, is missing from a scrape until then, and `TestMetricsReference` fails on a registered metric without series: make the same observation in `exportedFamilies` in `internal/metrics/docs_reference_test.go`. That test registers custom metrics too, and leaves out of the comparison the custom metrics themselves, whose series appear when they are counted.
3. **A histogram** has a third line, `**Buckets:**`, with its upper bounds in seconds in backticks, as `tessera_decision_duration_seconds` has: `TestMetricsReference` compares them with the exported buckets.
4. **Test** the values in `internal/metrics/metrics_test.go`, and through the public boundary when they come from tessera's behavior: a scrape of `/metrics` from a running `serve`, as `TestServe` in `internal/app/app_test.go` does.
5. **Document the metric** in `docs/reference/metrics.md`:
   - one row in the table at the top of the page, in the order of the sections: the name linked to its heading, the type, the labels (`none`, or the names in backticks);
   - one heading `` ### `tessera_<name>` `` under the section of its area, followed by the lines:

     ```markdown
     **Type:** gauge\
     **Labels:** `version`, `revision`, `go_version`
     ```

     then what it measures, when its series exist, and a table of the values of each label that takes fixed values.
6. **Link, do not repeat.** A page that mentions the metric links to its heading, such as `../reference/metrics.md#tessera-build-info`.
7. **Update the queries and alerts.** `docs/guide/monitoring.md` uses the built-in metrics in its queries and in its alerting rules, and `docs/guide/troubleshooting.md` in its checks; no test runs them. For a renamed or removed metric or label, or a changed type or buckets, find every use with `git grep -n '<name>' -- docs README.md` and update it. When a new metric reports a failure, add an alert for it to `docs/guide/monitoring.md`, as the other failures have.

## Check

```sh
go test -race -count=1 ./internal/metrics
make check
make docs-build
make docs-check
```

`TestMetricsReference` fails when an exported metric has no heading, when a documented metric is not exported, and when a type, the labels or a row of the table differ. Fix the page or the code; never loosen a check to make it pass. No test reads the queries and alerts of `docs/guide/monitoring.md`: search them as step 7 says.
