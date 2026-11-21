# How `dokploy-mcp` saves memory

Build from the repository root with Node 22+, pnpm and Go 1.25+:

```sh
pnpm install --frozen-lockfile
pnpm build
```

Run `node /absolute/path/to/mcp/build/index.js` from a checkout, or install this fork's packaged
tarball and use `dokploy-mcp`. Both start the same entry. The registry package `@dokploy/mcp`
is upstream; building this fork doesn't change an existing global installation.

On Linux and macOS (x64/arm64) with Node's `process.execve` support (22.15+, 23.11+, or 24+),
the entry replaces itself with a small native stdio process. Discovery reads the catalog saved
by `pnpm build` without keeping Node resident. The first tool call starts a Node worker;
concurrent calls share it, and it exits five seconds after the last call finishes. Authentication,
input validation, API calls, error formatting and redaction use the upstream implementation.
HTTP/SSE and platforms without the native handoff use Node directly via the same command.
After updating source, rerun `pnpm build`. To package it, `pnpm pack` includes prebuilt binaries
for all four targets, so installing the tarball doesn't require Go.

## Sharing one stdio process across OpenCode worktrees

The native stdio path supports classic MCP initialization and `2026-07-28` discovery. A fixed `cwd`
lets worktrees with matching settings [share one connection](https://opencode.ai/docs/mcp-servers#shared-connections).
Example `~/.config/opencode/opencode.jsonc`:

```json
{
  "$schema": "https://opencode.ai/config.json",
  "mcp": {
    "servers": {
      "dokploy": {
        "type": "local",
        "command": ["dokploy-mcp"],
        "cwd": "~",
        "protocol": "2026-07-28",
        "pool": true,
        "environment": {
          "DOKPLOY_URL": "{env:DOKPLOY_URL}",
          "DOKPLOY_API_KEY": "{env:DOKPLOY_API_KEY}"
        }
      }
    }
  }
}
```

## Verification

On a supported platform, run `pnpm test:idle` to check catalog parity and worker behavior.
