# agy-hud

Fast, zero-dependency Go binary providing a two-line Powerlevel10k Rainbow status line and dynamic terminal tab title for [Google Antigravity CLI (`agy`)](https://antigravity.google).

![agy-hud status line](assets/screenshot.png)

## Why a native binary

Antigravity CLI runs `statusLine` and `title` commands on state updates with a ~300 ms debounce and a 5-second hard kill timeout (printing an inline `Statusline Error` card on timeout and disabling after 30 consecutive failures). Shell scripts spawning `bash`, `jq`, `stat`, `tail`, `git`, and `awk` per refresh easily stall past 5 seconds on Windows or on large multi-subagent transcripts and can leak orphaned child processes.

`agy-hud` compiles to a single ~3 MB native executable with zero external Go dependencies, runs I/O-bound subsystems concurrently under strict per-child timeouts and OS process-tree containment (Windows Job Objects with `CREATE_NO_WINDOW` and `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`, Unix process groups on macOS/Linux), and enforces a 1.5 s global hard ceiling plus a 750 ms stdin guard so it cannot stall or trigger `agy` timeout errors.

## Features

### Status line (`agy-hud statusline`)

- **Line 1**: active model and thinking effort (handling `agy 1.6.4` raw model IDs, Orchestrator models, and fast mode), auto-shrinking workspace path, conversation title (with `annotations/*.pbtxt` fallback), Git branch/ahead/behind/dirty/untracked/linked-worktree status, Jujutsu (`🥋`) change/bookmark status (including dirty counts in colocated `.jj` + `.git` repos), confirmation/error alerts, cycle mode, sandbox badge, active subagent/task/artifact/queued counts, Vim mode, estimated cost, session duration, and last-response clock time.
- **Line 2**:
  - **Context window bar**: reconciles `agy 1.5.30+` compaction-ceiling `used_percentage` against raw `context_window_size` (e.g. `77% 393k/512k` instead of `77% 393k/1M`) and surfaces red `>100%` overflow values while clamping bar blocks.
  - **Cumulative session tokens (`Σ X · Y out`)**: incrementally scans main `transcript.jsonl` plus all descendant subagents at arbitrary depth via BFS over `.system_generated/subagents/*.json` (counting fresh input, cache creation, and output tokens while excluding cache reads). Cached per session under `${TMP}/agy-statusline/<sid>.tok3` keyed on `size:id` so mtime-only churn and 0-byte subagents never trigger rescans.
  - **Model-matched 5h and 7d quota meters**: reads `agy 1.6.5+` `model.quota_bucket` directly to pin the active governing quota bucket (falling back to model-family matching on older releases) and displays absolute local reset times (`14:17`, `Sun 03:23`) that stay accurate while a tab sits idle.
  - **Prompt cache readout**: shows `hit%` plus last cache-hit clock time (`99% hit @12:49`) for Gemini implicit caching, an exact 5-minute TTL countdown (`→HH:MM` / `cold`) for Claude models, instant `cold` on model switches, and automatic support for native `.prompt_cache` telemetry if exposed.
  - **Optional `deja` memory pill + CLI version**: per-session 15 s cache with 600 ms timeout and 30 s cross-tab backoff preserving the last good summary if `deja`'s index is busy. Line 2 shrinks wide meter bars before dropping `deja` or version pills on narrower terminals.

### Terminal title (`agy-hud title`)

- Plain-text single-line format: `<icon> <workspace> [(<branch>)] [· <subfolder>] [· <N sub[, M bg]>] [· <title>] [· confirm]`.
- Tracks unseen turn completion: active turns transitioning to `idle` flip to `🔔` until a user-driven refresh (e.g. `Shift+Tab`, resize, or model switch) clears it to `✅`.
- Zero-fork `.git/HEAD` branch lookup (including linked worktrees) and bounded `jj` branch detection (`🥋`).
- Depth-2+ `/boost` and `/swarm` subagent detection via a short-TTL cached (`<sid>.sub.json`) read-only `sqlite3` recursive CTE against `conversation_summaries.db` when the parent reports `idle` with 0 direct running subagents, refreshing immediately when new subagent manifests appear or on `active -> idle` transitions.

## Requirements

- [Go 1.26+](https://go.dev/dl/) to build from source (zero third-party Go modules).
- A [Nerd Font](https://www.nerdfonts.com/) in your terminal for the Powerline separators and icons.
- Optional tools on `PATH` (skipped gracefully when absent): `git`, `jj`, `sqlite3`, and `deja`.

## Build & Install

### Windows (PowerShell)

```powershell
go build -trimpath -ldflags '-s -w' -o "$env:USERPROFILE\.gemini\antigravity-cli\agy-hud.exe" .
```

### macOS / Linux

```bash
go build -trimpath -ldflags '-s -w' -o "$HOME/.gemini/antigravity-cli/agy-hud" .
```

## Configuration

Add `statusLine` and `title` entries to `~/.gemini/antigravity-cli/settings.json`:

### Windows

```json
{
  "statusLine": {
    "type": "command",
    "command": "C:/Users/<you>/.gemini/antigravity-cli/agy-hud.exe statusline"
  },
  "title": {
    "type": "command",
    "command": "C:/Users/<you>/.gemini/antigravity-cli/agy-hud.exe title"
  }
}
```

### macOS / Linux

```json
{
  "statusLine": {
    "type": "command",
    "command": "~/.gemini/antigravity-cli/agy-hud statusline"
  },
  "title": {
    "type": "command",
    "command": "~/.gemini/antigravity-cli/agy-hud title"
  }
}
```

## Environment Variables

| Variable | Default | Description |
| --- | --- | --- |
| `AGY_STATUSLINE_MARGIN` | `2` | Columns subtracted from `terminal_width` when framing lines. |
| `AGY_CACHE_TTL_CLAUDE` | `300` | Prompt cache TTL in seconds used for Claude models. |
| `DEJA_CONFIG_FILE` | `~/.gemini/config/deja/config.toml` (if present) | Optional `deja` config path passed to `deja statusline`. |

## Testing

```bash
go vet ./...
go test -v ./...
```

## License

[MIT](LICENSE)
