# agy-auth

[![license](https://img.shields.io/github/license/fikrilal/agy-auth)](LICENSE)

Multi-account manager and concurrent runner for [Google Antigravity CLI](https://antigravity.google/docs/cli/overview) (`agy`) and the Antigravity Desktop app. Keep multiple personal or GCP Pay As You Go accounts side by side, switch the active credential, inspect plan/quota limits, or run multiple accounts simultaneously via `agy-auth run`.

## Install

Build from source or install the prebuilt npm package:

```shell
# From source (Go 1.24+)
make install

# Or via npm (upstream release)
npm install -g @fikrilal/agy-auth
```

## Quick start

```shell
# Sign in or import existing credentials
agy-auth login --alias personal
agy-auth login --gcp --project my-gcp-project --region global --alias work
# Or save the account currently signed in to agy:
agy-auth add --alias personal

# Check accounts and quota
agy-auth list

# Switch the global active account (restart agy afterward)
agy-auth switch work
agy-auth switch -

# Or run multiple accounts at the same time without touching the active account
agy-auth run personal --dangerously-skip-permissions
agy-auth run work --dangerously-skip-permissions
```

## Running multiple accounts concurrently (`run`)

`agy-auth run` launches `agy` with a per-account `--gemini_dir` profile under `~/.config/agy-auth/profiles/<id>/`, allowing simultaneous sessions across accounts without overwriting the live credential or `registry.json`.

```shell
agy-auth run [--agy <path>] [--isolated-sessions] [<query>|-] [--] [<agy-args>...]
```

Flags before the account query configure `agy-auth`; everything after the account query is passed verbatim to `agy`:

```shell
# Run with passthrough flags
agy-auth run work --dangerously-skip-permissions
agy-auth run work -p "check git status"

# Resume a conversation created under another account
agy-auth run work conversations list
agy-auth run work -r <conversation-id>

# Continue this account's own latest conversation, or run the previous account
agy-auth run work -c
agy-auth run - --dangerously-skip-permissions

# Isolate conversation history too (writes under profiles/<id>-isolated/)
agy-auth run --isolated-sessions work
```

**What stays isolated vs. shared:**

- **Isolated per account**: `antigravity-oauth-token`, `installation_id`, `settings.json` (seeded from `~/.gemini/antigravity-cli/settings.json` on first run with `gcp` scoped per account), `mcp/`, `plugin_data/`, and `cache/` (so `-c` and project caches never collide). Refreshed profile tokens sync back to `accounts/<id>.json` automatically.
- **Shared from `~/.gemini`**: `AGENTS.md`, `GEMINI.md`, `hooks.json`, `hooks/`, `plugins/`, `config.json`, `skills.json`, `mcp_config.json`, `keybindings.json`, `skills/` entries, and (unless `--isolated-sessions` is passed) `conversations/`, `brain/`, `annotations/`, `presence/`, `implicit/`, `history.jsonl`, and `conversation_summaries.db`.

Tip: wrap common accounts as shell functions (for example in `~/.zshrc`):

```zsh
agy-work() { agy-auth run work --dangerously-skip-permissions "$@"; }
```

## Commands

| Command | Description |
|---------|-------------|
| `agy-auth list [--all] [--active] [--no-sync] [--no-usage] [--live]` | List accounts, plan, and quota (`ls`) |
| `agy-auth add [--alias <alias>] [--gcp --project <id> [--region <region>]] [--target all\|cli\|desktop]` | Save the currently active account |
| `agy-auth login [--alias <alias>] [--gcp --project <id> [--region <region>]] [--no-browser] [--via-agy] [--relaunch]` | Add an account via Google OAuth |
| `agy-auth switch [<query>\|-] [--live] [--target all\|cli\|desktop] [--relaunch]` | Switch the global active account (`use`) |
| `agy-auth rotate [--target all\|cli\|desktop] [--relaunch] [--force]` | Auto-switch to an account with remaining quota |
| `agy-auth run [--agy <path>] [--isolated-sessions] [<query>\|-] [<agy-args>...]` | Run `agy` concurrently in a per-account profile |
| `agy-auth remove [<query>...] [--all] [--logout] [--yes] [--live]` | Remove stored accounts (`rm`) |
| `agy-auth alias set\|clear\|list` | Manage account aliases |
| `agy-auth current` | Show the live `agy` account |
| `agy-auth status` | Show storage health and running processes |
| `agy-auth usage [<query>] [--all]` | Compare quota groups (`agy /usage`) |
| `agy-auth config live [--interval <seconds>]` | Show or set live refresh cadence |
| `agy-auth import <path> \| --purge` | Import credential JSON or rebuild registry |
| `agy-auth export [--dir <dir>] [<query>...]` | Export plaintext credentials |
| `agy-auth path` | Print registry, profile, and token paths (`paths`) |
| `agy-auth clean [--dry-run]` | Prune old backups and orphan snapshots/profiles |
| `agy-auth version [--check]` | Print version or check updates |

Queries match row number, account ID, alias, email, GCP project ID, or ID prefix. Pass `--json` or `--no-color` as global flags before subcommands (not combined with `run`).

## Storage & safety

- Account snapshots and active-credential backups are encrypted at rest with AES-256-GCM (`~/.config/agy-auth/encryption.key`, `0600`). Back up `encryption.key` separately; without it snapshots cannot be decrypted.
- `run` sets `AGY_ACP_FORCE_FILE_STORAGE=1` and an `SSH_CONNECTION` fallback when unset so `agy` reads/writes the profile's own token file rather than overwriting the shared OS keyring.
- See [User guide](docs/user-guide.md), [Internals](docs/internals.md), [Security](SECURITY.md), and [Documentation index](docs/README.md) for full details.

## Requirements

- Antigravity CLI (`agy`) supporting `--gemini_dir` for `run` and OAuth discovery.
- Antigravity Desktop (optional) for `--target=desktop` / `--relaunch`.
- Linux, macOS, or Windows; Go 1.24+ to build from source (Node 18+ for npm packaging).

## Disclaimer

This project is unofficial and not affiliated with Google. Review Google's terms and your account policies before using it with work or enterprise accounts.
