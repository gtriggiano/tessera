---
description: "Order the rules of a tessera policy, write conditions on the client, sets and enrichments, handle missing data, and audit and try the rules."
---

# Write policy rules

Write the rules that **tessera** applies to each request, in [`policy.rules`](../reference/configuration.md#policy-rules), with conditions in the [expression language](../reference/expressions.md). At the end, your rules are in order and handle missing data, and `tessera eval` has shown you how they decide.

The rules are the step of the [path of a request](./how-tessera-works.md#policy-rules) that decides.

## How tessera decides

tessera evaluates the rules in the order in which the file lists them. The first rule whose condition is true decides, with its action, and tessera evaluates no further rule. A request that no rule decides gets [`policy.default_action`](../reference/configuration.md#policy-default-action).

The flowchart shows what tessera does with each rule.

```mermaid
---
config:
  flowchart:
    nodeSpacing: 15
---
flowchart TD
    accTitle: How tessera decides a request
    accDescr: tessera takes the next rule. When no rule is left, the default action decides. When the condition is false, tessera takes the next rule. When it is true, a rule in enforce mode decides with its action, and a rule in audit mode lets tessera take the next rule. When the condition cannot be evaluated, tessera counts the evaluation error in the metrics and reports it in the log. Then a deny rule in enforce mode denies, and any other rule lets tessera take the next rule.
    %% The order of the arrows keeps the diagram within the width of the page.
    request([Request]) --> next{Another rule?}
    next -- no --> default[The default action decides]
    mode{enforce or audit?} -- audit --> next
    next -- yes --> condition{Its condition}
    condition -- false --> next
    condition -- true --> mode
    mode -- enforce --> action[The rule's action decides]
    condition -- cannot be evaluated --> observed[Evaluation error: counted and logged]
    observed --> deny{A deny rule in enforce mode?}
    deny -- yes --> denied[Deny]
    deny -- no --> next
```

## Order the rules

Write the rules from the most specific to the most general, and let the default action describe what is left. A common order:

1. The denials that nothing may override, such as networks blocked during an incident.
2. The exceptions that allow, such as the office network on the admin pages.
3. The denials of whole areas, such as the admin pages for everyone else.
4. The allows of the public parts.
5. `policy.default_action: deny` for everything else.

```yaml [config.yaml]
client_ip:
  from: x_forwarded_for
  trusted_hops: 1

policy:
  default_action: deny
  rules:
    - name: blocked-networks
      description: Networks blocked during an incident.
      action: deny
      when: client.ip.inCidr("198.51.100.0/24") || client.ip.inCidr("2001:db8:bad::/48")
    - name: admin-from-office
      action: allow
      when: request.path.startsWith("/admin") && client.ip.inCidr("203.0.113.0/24")
    - name: admin
      action: deny
      when: request.path.startsWith("/admin")
    - name: public-site
      action: allow
      when: request.host == "www.example.com" && request.method in ["GET", "HEAD"]
```

A rule without `when` matches every request. In enforce mode, it can only be the last rule: tessera rejects a configuration with rules after it, which would never be evaluated. [`docs/examples/rules.yaml`](#a-complete-example) is a complete configuration with more rules.

## Read the client, its enrichments and the sets

A condition can read more than the request:

- the client address, `client.ip`, with the [functions on addresses](../reference/expressions.md#functions), such as `client.ip.inCidr("203.0.113.0/24")`;
- [`geo`](../reference/expressions.md#geo), the country, region, city and location of the client address, such as `geo.country.code in ["IT", "FR"]`;
- [`asn`](../reference/expressions.md#asn), the autonomous system of the client address, such as `asn.number in [64500, 64501]`;
- [`ua`](../reference/expressions.md#ua), the client's browser, operating system and kind of device, and whether it is a bot, such as `ua.is_bot`;
- the sets, lists kept apart from the rules, with [`sets.<name>.contains(value)`](../reference/expressions.md#sets).

[Set the client address](./client-address.md) shows where tessera reads the address. `geo`, `asn` and `ua` are enrichments, which [Enrich requests](./enrichments.md) sets up. [Use sets](./sets.md) shows how to declare and update the sets.

```yaml [config.yaml]
enrichment:
  asn:
    database: /var/lib/geoip/GeoLite2-ASN.mmdb
sets:
  blocked:
    type: cidr
    file: blocked.txt
policy:
  default_action: deny
  rules:
    - name: blocked-networks
      action: deny
      when: sets.blocked.contains(client.ip)
    - name: hosting-networks
      action: deny
      when: asn.number in [64500, 64501]
    - name: office
      action: allow
      when: client.ip.inCidr("203.0.113.0/24")
```

## Conditions that cannot be evaluated

A condition is indeterminate when its evaluation fails and its result depends on the failure. For example, it reads `client.ip` and the request has no client address, or it reads `request.headers["x-api-key"]` and the request has no such header. [Indeterminate conditions](../reference/expressions.md#indeterminate-conditions) lists the causes.

tessera counts an indeterminate condition against allowing:

- A `deny` rule denies, because tessera cannot rule out that it would have denied. A rule that denies keeps denying when its data is missing.
- An `allow` rule does not match, and tessera evaluates the next rule, because it cannot claim that the rule would have allowed. If a later rule allows anyway, the allow is certain. If it denies, the denial is the cautious choice.

Missing data can then make tessera deny a request that it would have allowed with the data, and never allow a request that it would have denied. In `blocked-networks` above, a request without a client address is denied.

Each indeterminate condition counts in [`tessera_rule_evaluation_errors_total`](../reference/metrics.md#tessera-rule-evaluation-errors-total) and shows in [`evaluation_error`](../reference/logs.md#evaluation-error) events. A decision that it changed has `reason=error`, or names the rule in `indeterminate_rules`, in its [`decision`](../reference/logs.md#decision) event.

Test data that can be missing before you read it: `"x-api-key" in request.headers && request.headers["x-api-key"].startsWith("k-")` is `false` without the header, not indeterminate.

## Handle a missing client address

A request has no client address when the source that [`client_ip`](../reference/configuration.md#client-ip) declares gives none. Every rule that reads `client.ip`, `geo` or `asn` then counts against allowing. To decide such requests yourself, put a rule that tests `has(client.ip)` before the rules that read the address.

To answer them with a response of their own:

```yaml [config.yaml]
policy:
  default_action: deny
  rules:
    - name: no-client-address
      action: deny
      when: "!has(client.ip)"
      response:
        status: 400
        body: No client address.
    - name: office
      action: allow
      when: client.ip.inCidr("203.0.113.0/24")
```

To allow some of them, such as the health checks of a load balancer that connects without `X-Forwarded-For`:

```yaml [config.yaml]
policy:
  default_action: deny
  rules:
    - name: health-checks
      action: allow
      when: '!has(client.ip) && request.path == "/healthz"'
    - name: office
      action: allow
      when: client.ip.inCidr("203.0.113.0/24")
```

A rule like `health-checks` allows requests because data is missing. Write it only for requests that you would allow from any client.

::: tip Quote a condition that starts with `!`
YAML reads a value that starts with `!` as a tag. Quote such a condition, as above, or write it in a literal block (`|`).
:::

## Audit a rule

A rule with `mode: audit` is evaluated like the others, but never decides. When its condition is true, tessera reports the match and evaluates the next rule. A rule in audit mode that matches every request does not make the rules after it unreachable.

```yaml [config.yaml]
policy:
  default_action: allow
  rules:
    - name: scanners
      action: deny
      mode: audit
      when: '"user-agent" in request.headers && request.headers["user-agent"].matches("(?i)(sqlmap|nikto)")'
```

Each match is counted in [`tessera_audit_matches_total`](../reference/metrics.md#tessera-audit-matches-total) and listed in the `audit_rules` field of the [`decision`](../reference/logs.md#decision) event. With the default [`log.decisions: deny`](../reference/configuration.md#log-decisions), tessera also writes that event for an allowed request that a `deny` rule in audit mode matched, so you see the matches without logging every decision.

When the rule does what you expect, remove `mode: audit`.

## Audit a policy

With [`policy.mode: audit`](../reference/configuration.md#policy-mode), tessera allows every request, while it decides each one with the rules as it would in `enforce` mode. Use it to put tessera in front of a service, or to change a whole policy, without denying a request. The denials that it would have applied show with `enforced=false` in the [`decision`](../reference/logs.md#decision) events and in [`tessera_decisions_total`](../reference/metrics.md#tessera-decisions-total).

```yaml [config.yaml]
policy:
  mode: audit
  default_action: deny
  rules:
    - name: office
      action: allow
      when: client.ip.inCidr("203.0.113.0/24")
```

## A complete example

`docs/examples/rules.yaml` combines the rules of this page:

<<< @/examples/rules.yaml{yaml}

## Verify it

### Check the configuration

`tessera config validate` compiles every condition, without starting anything. With the configuration of [Order the rules](#order-the-rules):

```sh
tessera config validate --config config.yaml
```

```text
configuration valid
```

An unknown attribute, a wrong type, or a rule that hides the rules after it stops the command with status 2, at its position in the file. With `request.hots` in place of `request.host` in `public-site`:

```text
tessera: policy.rules[3].when (line 20, column 20): undefined field 'hots'
```

### Try a request

[`tessera eval`](../reference/cli.md#tessera-eval) shows how the policy decides a request that you describe, rule by rule, without Envoy. A request to the admin pages from the office network is allowed by `admin-from-office`:

```sh
tessera eval --config config.yaml --ip 203.0.113.7 --host www.example.com --path /admin/users
```

```text
client.ip     203.0.113.7
request.path  "/admin/users"

blocked-networks   false          Networks blocked during an incident.
admin-from-office  true -> allow

decision: allow (rule admin-from-office, reason rule)
```

The same request from another network goes on to `admin`, which denies it:

```sh
tessera eval --config config.yaml --ip 192.0.2.10 --host www.example.com --path /admin/users
```

```text
client.ip     192.0.2.10
request.path  "/admin/users"

blocked-networks   false         Networks blocked during an incident.
admin-from-office  false
admin              true -> deny

decision: deny (rule admin, reason rule)
response: status 403
```

`--ip` sets `client.ip` directly, so `client_ip` does not apply. The output lists the attributes that the conditions read, then each rule up to the one that decides ([The output](../reference/cli.md#the-output)).

## Next steps

- [Set the client address](./client-address.md): make `client.ip` the address of the client, behind load balancers and proxies.
- [Use sets](./sets.md): keep lists of networks, AS numbers or hosts apart from the rules.
- [Enrich requests](./enrichments.md): write rules on the country, the autonomous system and the client software.
- [Shape responses and logs](./responses-and-logs.md): what a denied client gets, and what tessera logs once the rules decide.
