# vlreplay skills

Portable skill definitions that ship in this repository. They are plain
Markdown; the harness-specific parts are the MCP registration snippets inside
each `SKILL.md`.

## Layout

```
docs/skills/
  scouting-report/
    SKILL.md              # the skill: MCP config, tool sequence, rules
    references/
      parity-gaps.md      # what is not ported from the vlrr Python stack yet
      report-template.md  # report structure / writing rules
      playbook-example.json # valid playbook.json (schemaVersion 1)
```

The **runtime** copies of the playbook schema, example and report template are
served by the MCP server as resources (`vlreplay://schema/playbook`,
`vlreplay://examples/playbook`, `vlreplay://templates/scouting-report`); those
are canonical. The files here are convenience copies for offline installs.

## Install (copy or symlink)

There is no installer change in this change set. Install by copying or
symlinking the `scouting-report/` directory into the harness's skills directory.

### opencode v2

Project-local: `.opencode/skills/scouting-report/`
Global (Linux/macOS): `~/.config/opencode/skills/scouting-report`
Global (Windows): `%USERPROFILE%\.config\opencode\skills\scouting-report`

```sh
# Linux/macOS, from the repository root
mkdir -p ~/.config/opencode/skills
ln -s "$(pwd)/docs/skills/scouting-report" ~/.config/opencode/skills/scouting-report
```

```powershell
# Windows, from the repository root
New-Item -ItemType Directory -Force "$env:USERPROFILE\.config\opencode\skills" | Out-Null
New-Item -ItemType SymbolicLink `
  -Path "$env:USERPROFILE\.config\opencode\skills\scouting-report" `
  -Target "$(Get-Location)\docs\skills\scouting-report"
# or copy instead of symlink:
# Copy-Item -Recurse "docs\skills\scouting-report" "$env:USERPROFILE\.config\opencode\skills\"
```

Register the MCP server with opencode's `mcp` block — see `SKILL.md` §1. A
`mcpServers` key is silently ignored by opencode v2.

### DSH

DSH loads skills from its profile/agent preset. Copy or symlink
`scouting-report/` into the skills directory configured for your DSH version
(see your DSH profile/preset layout), then start a new session and confirm the
skill is listed. The MCP server itself is mounted with a configuration-only
bundle (`@deepseek-ai/dsh-mcp-client`, `transport: stdio`) as shown in
`SKILL.md` §1.

### Claude Code / Claude / Antigravity

- **Claude Code**: copy/symlink the directory under the skills directory
  (`~/.claude/skills/scouting-report`), or keep it project-local.
- **Claude Desktop / Antigravity**: these do not consume SKILL.md directories
  natively. Paste `SKILL.md` into project instructions/custom rules and
  register the MCP server with the `mcpServers` snippet from `SKILL.md` §1.
  The `mcpServers` shape is expected but Antigravity was not verified
  end-to-end in the review (its local config was empty).

### Manual / CI

The full workflow is documented in `SKILL.md`; no harness is required. Any
stdio MCP client can drive the server with line-delimited JSON-RPC.

## Packaging gap (shared file)

The release staging in `.github/workflows/release.yml` currently copies only
`README.md`; `docs/skills/**` is therefore not in the installer or portable
zip. That workflow and `README.md` are owned by other changes; this directory
is ready to be included as-is when they are updated (copy the
`docs/skills/scouting-report` tree into the stage).
