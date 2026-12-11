# ADR-0006: Concurrent per-account profiles via `agy-auth run`

- **Status:** Accepted
- **Date:** 2026-12-11
- **Decision makers:** szxypi
- **Consulted:**
- **Related:** [`docs/exec-plans/completed/2026-12-11_run-command.md`](../exec-plans/completed/2026-12-11_run-command.md), [`docs/internals.md`](../internals.md)

## Context

`agy-auth switch` swaps the single global Antigravity CLI credential in the OS keyring (`gemini` / `antigravity`) and `~/.gemini/antigravity-cli/antigravity-oauth-token`, so only one account can run at a time and existing `agy` processes retain old credentials in memory.

Users with multiple accounts need to run concurrent `agy` sessions across different accounts without touching the global active credential, while still retaining shared skills, hooks, plugins, MCP configuration, and (by default) conversation history.

## Decision drivers

- Simultaneous execution of multiple accounts without mutating the live credential or `registry.json`.
- Preservation of user customizations (`settings.json`, hooks, plugins, skills, MCP servers).
- Safe cross-account conversation sharing without SQLite WAL corruption or concurrent `-c` collisions.
- Passthrough of arbitrary trailing `agy` arguments (such as `--dangerously-skip-permissions`, `--help`, or `--json`).

## Considered options

- **Option A: `HOME` override per account** — Isolate by setting `HOME=<profile>`. Rejected because child tools invoked by `agy` (`git`, `ssh`, `npm`, `mise`, `glab`) also read `HOME` and lose user state.
- **Option B: `--gemini_dir` + isolated `cache/` + shared customization and sessions (Chosen)** — Pass `--gemini_dir <profile>` and `GEMINI_HOME=<profile>`, keep credentials, `installation_id`, `settings.json`, `mcp/`, `plugin_data/`, and `cache/` private per account, and symlink shared customizations and conversation stores from `~/.gemini`.
- **Option C: Fully isolated profiles with no session sharing** — Keep `conversations/` and `conversation_summaries.db` separate by default. Available via `--isolated-sessions`, but too inconvenient as the default because cross-account `/resume` and `-r <id>` continuity are lost.

## Decision

Implement `agy-auth run [--agy <path>] [--isolated-sessions] [<query>|-] [--] [<agy-args>...]` using Option B:

1. Store per-account runtime directories at `~/.config/agy-auth/profiles/<id>/` (and `<id>-isolated/` for `--isolated-sessions`), synced with `Store.DeleteToken` and `Store.Clean`.
2. Stop flag parsing at the account query (and stop global `--json`/`--no-color` extraction on `run`) so all trailing arguments pass straight through to `agy`.
3. Force file-based token storage inside `agy` via `AGY_ACP_FORCE_FILE_STORAGE=1` and an `SSH_CONNECTION` fallback when unset, preventing `agy` from overwriting the shared OS keyring.
4. Seed `settings.json` from `~/.gemini/antigravity-cli/settings.json` on first creation with `"gcp"` stripped, then apply account-scoped `gcp` fields via `agy.SyncSettings`.
5. Populate `config/skills` and `antigravity-cli/skills` as real directories with per-entry symlinks, because `agy` ignores a top-level `skills` symlink.
6. Share conversation history (`conversations/`, `brain/`, `annotations/`, `presence/`, `implicit/`, `history.jsonl`, and non-empty `conversation_summaries.db`) by default while keeping `cache/` private (so `last_conversations.json`, `default_project_id.txt`, and `onboarding.json` do not collide across accounts). Skip sharing with a warning if the profile already contains non-empty local session files.
7. Sync newer refreshed profile tokens back to `accounts/<id>.json` without modifying `registry.json`.

## Consequences

- **Good:** Multiple accounts run concurrently with zero `registry.json` write contention, shared skills/hooks/MCP, and cross-account conversation continuity via `/resume` and `-r <id>`.
- **Neutral:** `--gemini_dir` is an undocumented top-level flag in `agy` 1.5.x (documented under `agy acp --help`) and could change in future CLI releases; `--agy` and `AGY_AUTH_AGY_PATH` allow explicit overrides.
- **Bad:** `agy -c` continues only the current account's own latest conversation unless a conversation ID is passed via `-r` / `--conversation`.

## Confirmation

- `internal/cli/run_test.go`, `internal/agy/settings_test.go`, and `internal/registry/registry_test.go` verify argument passthrough, credential sync, skill/config linking, shared session safety guards, `--isolated-sessions`, and `clean`/`remove` lifecycle.
- `make verify-full` and live concurrent multi-account verification against `agy 1.5.28` confirm concurrent execution, cross-account resume, and untouched global credentials.

## Links

- [Execution plan](../exec-plans/completed/2026-12-11_run-command.md)
- [Internals](../internals.md)
