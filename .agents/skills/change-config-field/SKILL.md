---
name: change-config-field
description: Add, change, rename or remove a key of the tessera YAML configuration, with its default, its validation, its tests, its entry in the configuration reference and its note in the JSON Schema, which Go tests keep in sync with the code. Use when a task adds an option to the configuration file or touches internal/config.
---

# Change a configuration key

The configuration file is a public interface. Every key has a default or is required, a validation rule, a heading in `docs/reference/configuration.md` that `TestDocsConfigReference` compares with the code, and a note in the JSON Schema that `TestJSONSchema` compares with the published file.

## Decide first

- **New key:** a `feat(config)` change.
- **Rename or removal:** a breaking change: `feat(config)!:` and a `BREAKING CHANGE: ` footer with the migration (see the `prepare-pr` skill).
- **New meaning for an existing key:** not allowed. Add a key with a new name and remove the old one, so that tessera rejects an old file instead of reading it differently.
- **A new resource that clients can consume:** it needs a configured ceiling (see the design rules in `AGENTS.md`).
- **A key whose behavior does not exist yet:** do not add it. A key arrives with the code that uses it.

## Steps

1. **Declare the key** in its struct in `internal/config/config.go`, with a `yaml:"snake_case"` tag. The order of the fields is the order of the keys in `config print`, in the JSON Schema and in the configuration reference. For a key of a rule, choose its place in the order of the keys of a rule (`name`, `description`, `action`, `mode`, `when`, `response`): the field order of `Rule` defines it, `TestRuleKeyOrder` holds every example of a rule to it, and the examples, the snippets and `internal/e2e/testdata/` then write the key in that place. Use `time.Duration` for a duration, and `int` or `string` otherwise. Name the allowed values of a string with constants next to the others.
   Parsing is generic: strict keys, `null` rejection, `${NAME}` substitution and the redaction of substituted values already apply. `decode` handles strings, integers, durations, `Expression`, structs, optional blocks (a pointer to a struct, absent unless the file writes it, with the defaults of `setDefaults` when it does, tagged `omitempty` so that `config print` leaves it out), lists of structs (with the defaults of `setDefaults` on each item), lists of strings (each item with its position, as `<key>[<index>]`), mappings of strings and mappings of expressions (`map[string]Expression`, whose keys are kept in the order of the file and whose values have their positions, so that an error in one names the mapping at its position in the expression). A Go type that it does not handle yet, such as a boolean, needs a case there, with tests: then extend `collectSchemaKeys`, `typeName` and `zeroLiteral` in `internal/config/docs_reference_test.go` and the schema builder in `internal/config/json_schema_test.go`. The keys of an optional block are checked with its minimal content, which `referenceBlocks` in `internal/config/docs_reference_test.go` gives.
2. **Set the default** in `defaults()` in `config.go`. A required key has none: check its presence with `c.present("<dotted.path>")` in `validate()`. A key that only some values of another key require or allow, such as `client_ip.header` with `client_ip.from: header`, has no default either; `tessera config print` must leave it out when it does not apply, so that the printed configuration reads back (see `MarshalYAML` of `ClientIP`).
3. **Validate** in `validate()` in `internal/config/validate.go`. Report a problem with `c.err("<dotted.path>", "<problem>")`. The message names the path and the rule and never repeats the configured value.
4. **Make relative paths relative** to the configuration file in `Load`, in `parse.go`, when the key is a path.
5. **Use the key** in the package that owns the behavior. The value never changes after startup.
6. **Test** parsing, the default and each validation error in `internal/config/config_test.go`, and the behavior in the owning package.
7. **Document the key** in `docs/reference/configuration.md`, under its block and at the heading level of its siblings:

   ```markdown
   ### `server.max_concurrent_streams`

   **Type:** integer\
   **Default:** `1024`\
   **Allowed:** `1` to `4294967295`

   The largest number of concurrent calls on one connection from Envoy.
   ```

   - The heading is exactly the full path in backticks.
   - The type is the one the test derives from the Go type: `string`, `integer`, `duration`, `expression`, `mapping` for a struct, `list` for a list of structs, `list of strings`, `mapping of strings`, or `mapping of expressions`.
   - The default is a YAML value in backticks, `{}` for a block whose keys all have defaults, `none` for an optional block, or for a key without a default that is absent unless the file writes it (with `absent: true` in its note in `jsonSchemaNotes`, so that the schema states no default), `required`, ``required when `<key>` is `<value>` `` for a key that a value of another key requires, or ``inherited from `<key>` `` for a key that takes the value of another when omitted (with `inherited` in its note in `jsonSchemaNotes`): the test then checks the key with the other key set.
   - The key of an item of a list is written with `[]`, as in `policy.rules[].name`. The test checks it in a list of one item, the smallest valid one, which `referenceItems` in `internal/config/docs_reference_test.go` gives for each list. If omitting the key behaves like `0`, `0s` or `""`, that value is its default: document it.
   - The `**Allowed:**` line states what validation accepts, when it is narrower than the type; every integer and duration has one. Start it, where it applies, with a form that the test checks: a list of values, as YAML literals (`` `allow`, `deny` ``, or `` `"1.2"`, `"1.3"` `` for strings that YAML would read as numbers), a range (`` `1` to `3` ``), `positive`, `zero or positive` or `nonempty`. Put any other constraint after `; `, and keep the line short: details go in the text below.
   - Put the heading in the order of the fields of the types: `TestDocsConfigReference` fails on a key out of that order.
   - Add the key's row to the table at the top of its section: the key linked to its heading, then its type, its default and its allowed line.
8. **Update the JSON Schema.** Add a note for the key to `jsonSchemaNotes` in `internal/config/json_schema_test.go`: a one-sentence description, `required: true` for a required key, `requiredWhen` for a key that a value of another key requires (the schema then states neither the rule nor a default), and the allowed values, bounds or form that hold whatever the other keys say, such as `names` and `maxProperties` for the names and the number of the entries of a mapping of expressions, or `pattern`, `maxItems` and `uniqueItems` for the items of a list of strings. Then regenerate `docs/public/config.schema.json`:

   ```sh
   go test ./internal/config -run TestJSONSchema -update
   ```

   Add a case to `TestJSONSchemaRejectsInvalidConfigurations` for a new kind of rule. Never add a rule that rejects a file `tessera config validate` accepts.
9. **Link, do not repeat.** A guide page that mentions the key links to its reference heading, such as `../reference/configuration.md#server-max-concurrent-streams`. Update a file in `docs/examples/` only when the example should show the key, and keep every `yaml [config.yaml]` snippet valid.
10. **Update the pages that quote the key.** Some guides state a default or a value in their steps, such as `server.drain_delay` and `server.shutdown_timeout` in `docs/guide/deployment.md` and `docs/guide/quickstart.md`, and `README.md` has a configuration of its own. Find them with `git grep -n '<key>' -- docs README.md`, and update them when the default, the allowed values or the name changes. For a renamed or removed key, update every page, snippet and example that uses the old key, `docs/guide/troubleshooting.md` included.

## Check

```sh
go test -race -count=1 ./internal/config -run 'TestDocsConfigReference|TestDocsConfigSnippets|TestRepositoryExamples|TestJSONSchema'
make check
make docs-build
make docs-check
```

`TestDocsConfigReference` fails on a missing or unknown key heading and on a type, default, allowed line or table row that differs from the code, and `TestJSONSchema` on a key without a note or a schema file that was not regenerated. Fix the page or the code; never loosen a check to make it pass.
