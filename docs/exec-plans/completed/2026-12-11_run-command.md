# Add `agy-auth run` concurrent execution command

| Field | Value |
|---|---|
| Status | completed |
| Owner | szxypi |
| Date | 2026-12-11 |
| Related | [`docs/adr/0006-concurrent-run-profiles.md`](../../adr/0006-concurrent-run-profiles.md), [`docs/internals.md`](../../internals.md), [`docs/user-guide.md`](../../user-guide.md) |

## Objective

Provide an `agy-auth run` subcommand that executes `agy` in a per-account `--gemini_dir` profile so multiple accounts can run concurrently without overwriting the active credential, while sharing user customizations and conversation history safely.

## Context

`agy-auth switch` replaces the single global credential in the OS keyring and `~/.gemini/antigravity-cli/antigravity-oauth-token`. Running two accounts simultaneously required manual profile setup and environment overrides (`AGY_ACP_FORCE_FILE_STORAGE=1`, `SSH_CONNECTION`), and `agy` ignores `GEMINI_HOME` in interactive CLI mode as well as top-level `skills` symlinks.

## Scope

### In scope

- Registry profile management in `internal/registry/registry.go`:
  - `ProfilesDir`, `ProfileDir`, `IsolatedProfileDir`, `HasProfileDir`
  - Cleanup in `DeleteToken` and orphan pruning in `Clean`
- Settings seeding in `internal/agy/settings.go` (`SeedSettingsIfMissing`) and exported `WriteFileAtomic` in `internal/agy/storage.go`
- Command implementation in `internal/cli/cmd_run.go`, `internal/cli/run_unix.go`, `internal/cli/run_windows.go`:
  - Flag parsing stopping at `<query>` (`--agy`, `--isolated-sessions`), plus stopping global `--json`/`--no-color` extraction on `run`
  - Bidirectional credential freshness sync and per-account `installation_id`
  - Shared customization linking (`hooks`, `plugins`, `config.json`, `mcp_config.json`, per-entry `skills/`)
  - Default shared conversation pool (`conversations/`, `brain/`, `annotations/`, `presence/`, `implicit/`, `history.jsonl`, non-empty `conversation_summaries.db`) with isolated `cache/` and local-data overwrite guard
  - Environment isolation (`GEMINI_HOME`, `AGY_ACP_FORCE_FILE_STORAGE=1`, `AGY_CLI_DISABLE_AUTO_UPDATE=true`, `SSH_CONNECTION` fallback)
- Help spec, `path` output, tests, ADR, and documentation updates

### Out of scope

- Concurrent Antigravity Desktop GUI instances
- Merging `cache/last_conversations.json` across concurrent `-c` invocations

## Expected paths

- `internal/agy/settings.go`
- `internal/agy/settings_test.go`
- `internal/agy/storage.go`
- `internal/registry/registry.go`
- `internal/registry/registry_test.go`
- `internal/cli/app.go`
- `internal/cli/cmd_path.go`
- `internal/cli/cmd_run.go`
- `internal/cli/run_unix.go`
- `internal/cli/run_windows.go`
- `internal/cli/run_test.go`
- `internal/cli/spec.go`
- `internal/cli/cli_test.go`
- `internal/cli/update_test.go`
- `README.md`
- `docs/user-guide.md`
- `docs/internals.md`
- `docs/adr/0006-concurrent-run-profiles.md`
- `docs/adr/README.md`

## Risks

- **Shared OS keyring collision:** `agy` 1.5 writes consumer OAuth logins to one shared keyring entry unless running over SSH.
  *Mitigation:* Set `AGY_ACP_FORCE_FILE_STORAGE=1` and inject an `SSH_CONNECTION` fallback when unset.
- **Data loss on pre-existing profile directories:** Linking shared session folders over non-empty local directories would destroy user history.
  *Mitigation:* Pre-check all session target paths before linking and skip session linking with a warning when non-empty local data exists.
- **SQLite WAL corruption on uninitialized DB:** Symlinking a missing or 0-byte `conversation_summaries.db` can fail or split WAL state.
  *Mitigation:* Require `conversation_summaries.db` to exist with `size > 0` before symlinking.

## Acceptance criteria

- [x] `agy-auth run <query> [agy-args...]` passes trailing flags verbatim to `agy`.
- [x] Multiple accounts run concurrently with isolated credentials, `installation_id`, `settings.json`, and `cache/`.
- [x] Skills, hooks, plugins, MCP config, and conversation history share cleanly by default; `--isolated-sessions` keeps sessions separate.
- [x] `make verify`, `make verify-full`, and cross-platform builds pass.

## Verification plan

```shell
make verify-full
GOOS=windows GOARCH=amd64 go build ./...
```

## Rollback

Revert changes to `internal/agy/`, `internal/registry/`, `internal/cli/`, and docs.

## Decision log

| Date | Decision | Rationale |
|---|---|---|
| 2026-12-11 | Use `--gemini_dir` + `SSH_CONNECTION` fallback | Interactive `agy` ignores `GEMINI_HOME` and falls back to shared keyring without SSH detection |
| 2026-12-11 | Share conversation pool by default; isolate `cache/` | Enables cross-account `/resume` and `-r <id>` while keeping `-c` and `default_project_id.txt` safe per account |
| 2026-12-11 | Real dir with child symlinks for `skills` | `agy` skips top-level symlinked `skills` folders |

## Completion

- Commit/tag: pending commit on `main`
- Verification result: `make verify-full` and live multi-account `agy 1.5.28` tests passed
- Residual risk: relies on `agy --gemini_dir` flag remaining supported in future CLI releases
