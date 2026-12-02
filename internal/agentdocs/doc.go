// Package agentdocs has no code. Its tests keep the instructions for AI coding
// agents consistent: AGENTS.md, the CLAUDE.md that imports it, the skills in
// .agents/skills, and their links for Claude Code in .claude/skills. They also
// fail when these files name something that does not exist: a repository path,
// a Go file, a Make target, a test, or a relative link or its anchor. The
// instructions then follow the code they describe. They check the skills for
// users in skills/ too, which the documentation site publishes: their format,
// and the configuration keys, commands, flags, metrics and log events that
// they name.
package agentdocs
