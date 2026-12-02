---
description: "Give an AI coding agent what it needs to configure and deploy tessera: an installable skill, the documentation as Markdown, and the checks that verify its work."
---

# Configure tessera with an AI agent

Give an AI coding agent what it needs to write the configuration and the deployment of **tessera**, and check its work without trusting it. At the end, your agent has the skill `deploy-tessera`, and you know what to review by hand.

## Install the skill

The skill `deploy-tessera` is a procedure in the [Agent Skills](https://agentskills.io/) format. It lists the facts to gather, the complete examples to start from and the rules that prevent the usual mistakes. It ends with the checks to run before the agent reports the deployment as done. Install it with the [`skills`](https://github.com/vercel-labs/skills) tool:

```sh
npx skills add https://gtriggiano.github.io/tessera
```

The tool finds the skill on this site, then asks a few questions, among them which of your agents get it and whether to link or copy the file.

To install it by hand, save the file in the skills directory of your agent: `.claude/skills/` for Claude Code, or `.agents/skills/` for the tools that read that directory. For example:

```sh
mkdir -p .agents/skills/deploy-tessera
curl -fsSL -o .agents/skills/deploy-tessera/SKILL.md \
  https://gtriggiano.github.io/tessera/.well-known/agent-skills/deploy-tessera/SKILL.md
```

The commands print nothing when they succeed. The skill describes the latest release. The site lists it in `https://gtriggiano.github.io/tessera/.well-known/agent-skills/index.json`, with the digest of its file, for the tools that discover skills.

Then ask your agent for what you want, for example: "with tessera next to our Envoy on Kubernetes, hide `/admin` on `www.example.com` from outside `203.0.113.0/24`".

## Point an agent at the documentation

Without the skill, give the agent the index of the documentation, `https://gtriggiano.github.io/tessera/llms.txt`. It follows the [llms.txt](https://llmstxt.org/) format, and links every page as Markdown. Each page of this site has a Markdown version at the same address, with `.md` in place of `.html`. The Markdown version holds the files that the page includes, such as the [configuration examples](../reference/examples.md) and the Kubernetes manifests, and names the image of its release.

## Check what the agent wrote

These checks need no trust in the agent:

- [`tessera config validate`](../reference/cli.md#tessera-config-validate) rejects an unknown key, a wrong type, an invalid value and a condition that does not compile. It reads the set files and the databases too.
- The [JSON Schema](../reference/configuration.md#json-schema) of the configuration file gives your editor the keys, their types and their allowed values.
- [`tessera eval`](../reference/cli.md#tessera-eval) shows, rule by rule, how the policy decides a request that you describe, without Envoy. Describe your own requests to allow and to deny, rather than reuse those of the agent.
- [Audit mode](./policy-rules.md#audit-a-policy) puts the policy in front of real traffic without denying a request. The `decision` events then show each denial that tessera would apply.
- [`/readyz`](../reference/admin-endpoints.md#readyz) on the admin listener tells whether an instance is ready.

Review by hand what these checks cannot see. The [security checklist](./deployment.md#security-checklist) lists them, and the [security model](../architecture/security.md) explains why each matters:

- `failure_mode_allow: false` and the path normalization in Envoy ([Connect Envoy](./connect-envoy.md#deny-when-tessera-does-not-answer)).
- The source of the client address, and the number of proxies that tessera trusts ([Set the client address](./client-address.md)).
- Who reaches the gRPC listener and the admin listener ([Expose each port to its clients only](./deployment.md#expose-each-port-to-its-clients-only)).

## Verify it

Read the name in the skill file that you installed:

```sh
grep '^name:' .agents/skills/deploy-tessera/SKILL.md
```

```text
name: deploy-tessera
```

With Claude Code, the file is in `.claude/skills/deploy-tessera/` instead.

## Next steps

- [Configuration examples](../reference/examples.md): the complete files that the skill starts from.
- [Deploy and shut down](./deployment.md): what an instance needs, and the security checklist.
- [Troubleshooting](./troubleshooting.md): from a symptom to its cause.
