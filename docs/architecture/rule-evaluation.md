---
description: "How tessera compiles the conditions once, evaluates the rules in order within a cost limit, counts failures against allowing, and audits rules."
---

# Rule evaluation

This page explains how **tessera** goes from the conditions of your policy to a decision. With it, you can predict what a rule does with any request, including one whose data is missing.

## From an expression to an outcome

The expressions of the configuration are CEL, the [Common Expression Language](https://cel.dev/). tessera compiles each one when it reads the configuration, and evaluates the compiled program for each request.

```mermaid
flowchart TD
  accTitle: From an expression to an outcome
  accDescr: When tessera reads the configuration, it parses each expression, checks its types and its literals, and compiles it once. An error stops tessera before it opens a socket. For each decision, tessera evaluates the compiled conditions with the activation of the decision. The activation holds the request, one snapshot of the sets and the databases, and the enrichments computed at their first read. An evaluation that exceeds the cost limit stops, and the condition is indeterminate. Otherwise the outcome is true, false, or indeterminate when the evaluation fails and the result depends on the failure.
  %% The order of the arrows keeps the diagram within the width of the page.
  source[Expression in the configuration] --> parse[Parse, check the types and the literals]
  parse --> compiled[Compiled once, shared by every decision]
  parse -->|error| stop[Configuration error, exit status 2]
  compiled --> eval[Evaluate with the activation of the decision]
  eval --> cost{Within the cost limit?}
  cost -->|no| indeterminate[Indeterminate]
  cost -->|yes| result{Result}
  result -->|a failure decides it| indeterminate
  result --> true[True]
  result --> false[False]
```

## Compiled once

tessera compiles every expression before it opens a socket: the conditions, the upstream headers, the decision fields, and the `when` and the labels of the custom metrics. [`tessera config validate`](../reference/cli.md#tessera-config-validate) runs the same compilation. A mistake that would fail every request stops tessera at startup, with its line and column ([Errors](../reference/expressions.md#errors)).

The compilation checks more than the syntax:

- the type of every attribute, function and operator, and the type of the result. A condition and the `when` of a custom metric give a bool, the other expressions a string;
- the sets and the enrichments that an expression reads, which the configuration must declare;
- the literals that tessera reads once, such as the networks of `inCidr`, the patterns of `matches` and the names of headers, which are in lowercase;
- the reads that a decision field or a custom metric cannot make, such as `request.query` or a secret header.

The compiled programs never change while tessera runs. tessera computes their constant parts, compiles each regular expression and parses each network literal once, at startup. An evaluation never compiles a pattern or parses a network literal, and every decision shares the same programs.

## Rules in order

tessera evaluates the rules in the order of [`policy.rules`](../reference/configuration.md#policy-rules), and the first rule whose condition is true decides with its action. The order is the only precedence: there are no priorities or weights. A request that no rule decides gets [`policy.default_action`](../reference/configuration.md#policy-default-action). [Write policy rules](../guide/policy-rules.md#how-tessera-decides) shows the path of one request through the rules.

All the rules of a decision read one activation: the values that its expressions read. It holds the request with its client address, one [snapshot](./sets-and-refresh.md#copies-in-use-and-snapshots) of the sets and the databases, and the enrichments. tessera builds an attribute when an expression first reads it, and keeps it for the rest of the decision ([When tessera computes an enrichment](../reference/expressions.md#when-tessera-computes-an-enrichment)).

The upstream headers, the decision fields and the custom metrics read the same activation after the rules. They see what the rules saw, and can never change the decision.

## The cost limit

A client controls the size of what an expression reads, such as a header or the path. Without a bound, the client would choose how long an evaluation takes. tessera bounds it: each evaluation counts its cost, and stops when the cost passes a fixed [limit](../reference/expressions.md#limits).

The cost follows revision 1 of the CEL cost model, which gives each step a cost that grows with the data it reads. `contains` on a set costs one unit, whatever the size of the set. tessera pins the revision. A new revision of the cost model could move a condition across the limit, and an indeterminate condition can change a decision. Adopting another revision is a change of the expression language, made on purpose.

An evaluation that exceeds the limit stops at once. `&&` and `||` do not absorb it, unlike other failures: the condition is indeterminate.

### The cost of `matches`

The CEL interpreter charges a call after the call returns. A regular expression over a long header would then run to its end before the limit stops the evaluation.

tessera checks the cost of `matches` before its regular expression runs. The pattern of `matches` is a string literal, so tessera knows its length at startup. Once it has the text, it computes the cost that the call will be charged, from the lengths of the text and the pattern. When that cost would pass the limit, the evaluation stops before the regular expression runs, as it would have stopped after it. The outcome is the same, without the work ([Limits](../reference/expressions.md#limits)).

## Fail closed

A condition is indeterminate when its evaluation fails and its result depends on the failure. [Indeterminate conditions](../reference/expressions.md#indeterminate-conditions) lists the causes, such as a missing client address or an unavailable set.

`&&` and `||` absorb a failure when their other operand decides. So a condition that tests its data first, such as `has(client.ip) && …`, is never indeterminate for want of that data.

An indeterminate condition counts against allowing:

| Rule | With an indeterminate condition | Why |
| --- | --- | --- |
| `action: deny` | Denies, with the reason `error`. | tessera cannot rule out that the rule would have denied. A rule that blocks keeps blocking when its data is missing. |
| `action: allow` | Does not match. tessera evaluates the next rule, and names the rule in `indeterminate_rules` of the decision. | tessera cannot claim that the rule would have allowed. A later rule that allows makes a certain allow. |
| `mode: audit` | Decides nothing. tessera evaluates the next rule. | A rule in audit mode never decides. |

Missing data can then add a denial, and never an allow: a request that tessera allows would have been allowed with the data too. [Failure behavior](./failure-behavior.md) shows how the rest of tessera keeps this, and the data for which the configuration can declare another answer, as [`sets.<name>.on_unavailable`](../reference/configuration.md#sets-name-on-unavailable) does.

Every indeterminate condition counts in [`tessera_rule_evaluation_errors_total`](../reference/metrics.md#tessera-rule-evaluation-errors-total), with its cause, and [`evaluation_error`](../reference/logs.md#evaluation-error) events report it, at a bounded rate for each rule and cause.

## Audit mode

Audit mode lets you see what a rule or a policy would do before it decides anything.

A rule with [`mode: audit`](../reference/configuration.md#policy-rules-mode) is evaluated like the others, with the same activation. When its condition is true, tessera records the match, in `audit_rules` of the [`decision`](../reference/logs.md#decision) event and in [`tessera_audit_matches_total`](../reference/metrics.md#tessera-audit-matches-total), and evaluates the next rule. Its result never reaches the decision, so it cannot make the rules after it unreachable.

With [`policy.mode: audit`](../reference/configuration.md#policy-mode), tessera decides every request with the rules, as in `enforce` mode. A denial is then not enforced: Envoy receives an allow, with the upstream headers. The decision event and [`tessera_decisions_total`](../reference/metrics.md#tessera-decisions-total) report the denial with `enforced=false`, and a custom metric reads it as `decision.enforced`. The rules decide as in `enforce` mode: only the response to Envoy changes. [Audit a policy](../guide/policy-rules.md#audit-a-policy) shows how to use it.

## Related pages

- [Expression language reference](../reference/expressions.md): attributes, functions, indeterminate conditions and limits.
- [Write policy rules](../guide/policy-rules.md): order the rules and handle missing data.
- [Request flow](./request-flow.md): where the engine sits in the path of a request.
