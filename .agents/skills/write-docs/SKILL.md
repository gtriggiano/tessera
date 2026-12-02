---
name: write-docs
description: Write or edit a page of the tessera documentation site in docs/, following its Diátaxis layout, its style rules, and the Go test and build checks that read the pages. Use for any change under docs/, including the documentation that accompanies a code change.
---

# Write documentation

The rules are in `CONTRIBUTING.md` § Documentation. Read it before writing a new page; this skill is the procedure and the checklist.

## Steps

1. **Find the home of each fact.** The site follows Diátaxis:
   - `docs/reference/`: every configuration field, CLI command, response to Envoy, log event, metric and admin endpoint, with defaults and allowed values, and the container image;
   - `docs/guide/`: Quickstart, Installation, the task-oriented how-to guides, Troubleshooting, and the two pages that explain tessera, "What is tessera?" and "How tessera works";
   - `docs/architecture/`: the mechanisms of tessera, explained, such as the request flow, the failure behavior and the security model, without steps and without values, which it links in the guides and the reference.

   Search for the fact before writing it, for example `git grep -n 'TESSERA_CONFIG' -- docs README.md`. Update its home and link to it; never state it a second time. The guides quote names, defaults, outputs and log lines that no test checks: when the code changes one, update every page that quotes it, as the table of `CONTRIBUTING.md` § Pages to update with the code lists.
2. **Check the behavior in the code.** The code is the source of truth: document what it does today, never planned behavior.
3. **Write in the house style:**
   - one line per paragraph and per list item, never broken mid-sentence;
   - US English, second person, present tense, imperative steps, sentence-case headings, tessera always lowercase and in bold at its first mention in the prose of each page;
   - short sentences, one idea each and 30 words at most: split a sentence with two colons or semicolons, or more than three commas outside a list, and make a list of more than three items a bulleted list; the older reference pages still have longer sentences: shorten the ones you touch, and leave the others to a pull request of their own;
   - no chains of "of": "the set file", "the enrichment databases", "the built-in metrics", not "the file of a set";
   - the [terms](../../../docs/guide/how-tessera-works.md#terms) of "How tessera works", one word for one thing, each used as the glossary defines it; where a reader may not know a term, link its first use to the page that explains it, or define it in the same sentence;
   - a page opens with one or two sentences, 50 words at most, on what the reader gets, without listing its sections, and has a frontmatter `description` of one sentence, at most 160 characters;
   - a how-to guide has a task as its title, the same text as its sidebar entry, and ends with a "Verify it" section, then two to four links in "Next steps" or "Related pages" (Quickstart, Installation and Troubleshooting are not how-to guides: each step or section carries its own check); a reference page states values and contracts, with no steps, and Envoy configuration belongs to a guide;
   - no superlatives, no "simply", "just" or "easy", no performance claims;
   - public interfaces only: configuration keys, expression language attributes and functions, CLI commands and flags, responses to Envoy, log events and fields, metric names and labels, admin endpoints. No Go package, type or test names;
   - a configuration key with its full dotted path in code at its first mention on a page, and values in code (`30s`, `128MiB`, `true`);
   - relative links to `.md` files, with a heading anchor when one exists: `[public interface](../reference/versioning.md#public-interface)`;
   - commands in `sh` blocks without a prompt, each command that the reader runs followed by its output, in a `text` block copied from a run, or by a sentence that says what to look for;
   - `::: tip` for advice, `::: warning` for surprising behavior, `::: danger` for a security impact;
   - example data only: `example.com`, the documentation IP ranges, RFC 1918 ranges for proxies, the reserved AS numbers 64496 to 64511; coordinates and polygons can be those of real places, and a `user-agent` header can be the real header of a browser or a program, URLs included.
4. **Handle the blocks that tests read:**
   - **Version reference** (image tag, download URL, asset name): write the placeholder `{{VERSION}}`, as in `ghcr.io/gtriggiano/tessera:{{VERSION}}`; the build replaces it with the release that the site documents. Never the version itself, a `VERSION` shell variable, or an image tag that is `latest` or a minor version. Keep version references out of files included with `<<<`, which are not replaced; the Kubernetes examples are the exception, with the image of tessera on a line that ends with `# x-release-please-version`, which the build removes from the pages, as `CONTRIBUTING.md` § Content describes.
   - **Configuration reference:** a key's entry follows the format in `CONTRIBUTING.md` § Pages guarded by tests, which `TestDocsConfigReference` checks against the code; to add or change a key, use the `change-config-field` skill.
   - **Metrics reference:** a metric's entry in `docs/reference/metrics.md` follows the format that `TestMetricsReference` checks against the registry; to add or change a metric, use the `change-metric` skill.
   - **Configuration snippet:** a tessera configuration is a fence with exactly the info string `yaml [config.yaml]`, and a Go test loads it, completed with a `policy.default_action` and with every environment variable unset. Write `[config.yaml]` nowhere else, and give other YAML another title, such as `yaml [envoy.yaml]`. A complete example lives in `docs/examples/`, starts with `# yaml-language-server: $schema=../public/config.schema.json`, and is included with `<<< @/examples/<name>.yaml{yaml}`: the build replaces the relative path with the address of the published schema.
   - **Files of the examples:** an example reads its sets from `.txt` files, or `.geojson` files for an area set, and its databases from `.mmdb` files next to it in `docs/examples/`, and `TestRepositoryExamples` reads them as `tessera serve` does and fails on such a file that no example reads. The `.mmdb` files are written from the example data of the tests, never by hand: `TestExampleDatabases` fails when one differs, and `go test ./internal/config -run TestExampleDatabases -update` writes them again.
   - **Rules in a snippet or an example:** write the keys of each rule in the order `name`, `description`, `action`, `mode`, `when`, `response`, and those of `response` in the order `status`, `body`, `headers`; `TestRuleKeyOrder` fails otherwise.
   - **Failure table:** each row of `docs/reference/failure-modes.md` is tied, by the text of its Situation cell, to the tests that prove it, in `internal/failuremodes/failuremodes_test.go`, with a short hash of its "What tessera does" cell. `TestFailureModes` fails on a row without a test, on a row whose "What tessera does" cell changed, and on a tied situation that the page no longer has. When you add or reword a row, check that its tests prove the new text, or write a test in the package that owns the behavior, then update the map with the hash that the failure gives. Keep the header of each table: `| Situation | What tessera does | How to change it |`.
   - **Mermaid diagram:** introduced by a sentence, with `accTitle` and an `accDescr` that summarizes the diagram on its own, and no `style`, `classDef` or colors. Aim for top-down flowcharts of about 10 nodes and sequence diagrams of at most 4 participants.
5. **New page:** add it to the sidebar in `docs/.vitepress/navigation.ts`. Every `.md` file under `docs/` is published, so put nothing else there. `docs/reference/bot-names.md`, the bot names reference, is the exception that Git ignores: `make docs-build` and `make docs-dev` write it from the code, so change its text in `internal/botnames/` and never the file. Give it a `description` in its frontmatter: it is the search snippet of the page and its line in `llms.txt`, the index that AI agents read.

## Check

```sh
make docs-install   # once per clone, and after a change to docs/package-lock.json
make docs-build     # fails on a dead link or anchor
make docs-check     # renders every page and diagram in headless Chrome
```

Read the page once as a reader who arrives from a search engine: can you tell from the first two sentences whether the page is for you?

Run `make check` as well when you touched a version reference, the configuration reference, the metrics reference, a `yaml [config.yaml]` snippet or `docs/examples/`: Go tests read them. `make docs-check` needs Google Chrome or Chromium, found in the standard install locations or through `CHROME_PATH` or `CHROME_BIN`; if none is available, say that the check did not run.
