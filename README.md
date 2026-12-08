# SFM — Synced File Manager

SFM captures selected files in a filesystem vault and installs every vault payload on another machine. It preserves permissions, symlinks, and empty directories, with ordered selection rules and direct source-to-destination comparisons. It supports macOS and Linux.

[Project history](HISTORY.md).

## Quick start

Install Go 1.27.1, then run `make build`. The executable is `bin/sfm`.

Create `~/.config/sfm/config.toml` using [the example](examples/config.toml). Use `sfm snapshot --dry --diff` to preview a capture with content differences, then `sfm snapshot` to apply it. On another machine, `sfm install --dry --diff` previews installation; `sfm install` creates missing files and asks before replacing existing differences. Use `sfm install --force` to apply without asking.

```toml
vault = "~/file-vault"

[targets]
patterns = [
  "~/.config/editor/",
  "!~/.config/editor/cache/",
  "~/.config/editor/cache/settings.json",
]
```

## Commands

| Command | Behavior |
| --- | --- |
| `snapshot [--dry] [--diff]` | Capture selected files automatically; remove captured children deliberately deleted under an existing source directory. Dry runs preview without writing; `--diff` adds content differences. |
| `install [--dry] [--diff] [--force]` | Install every vault payload regardless of capture rules. Create missing files and ask `y` or `n` for each existing differing path. `--force` skips questions. Dry runs show all changes without asking or writing. `--dry` and `--force` cannot be combined. Type conflicts fail. |
| `verify` | Check vault structure and supported filesystem types without inspecting installed files or capture selection. |
| `track PATH` | Add a literal selection and capture that subtree transactionally. Directory exclusions remain effective. |
| `forget PATH` | Remove scoped literal selections, add an exclusion when needed, and remove selected payloads in that subtree. Excluded payloads and their containing directories remain, as do installed files. |
| `where` | Print the absolute vault path backing the current folder, so it can be consumed as `cd "$(sfm where)"`. The folder must be selected by the rules; otherwise it errors. |
| `log [N]` | git plugin: list recent commits touching any file in the current folder; an optional `N` caps the count (default 20). |
| `diff [A] [B]` | git plugin: compare the current folder between refs (`0` working tree, `1` HEAD, `2` HEAD~1, `N` HEAD~(N-1), or a commit SHA); `B` defaults to `0`, so a bare `diff` compares HEAD to the working tree. |
| `show REF` | git plugin: show one commit narrowed to the current folder — its header plus the diff of files inside it, or a note when the commit does not change the folder. `REF` accepts a commit SHA, a ref name, or a token (`1` HEAD, `2` HEAD~1, `N` HEAD~(N-1)). |
| `full REF` | git plugin: show one commit in full, without narrowing to the current folder. Only the vault must be inside a git repository; the current folder need not be tracked. |

`--diff` shows changes from current destination content to desired content, with three context lines and binary summaries. New files show their entire text as added lines; deleted vault files show removed lines. Operations, permission changes, and link changes are printed without `--diff`. Colors are automatic on terminals and redirected output stays plain. Use `--color=always` (or `--color`) to force Git-style colors, `--color=never` to disable them, or `--color=auto` for the default. Color options require `--diff`.

Installation collects every answer before applying one transaction. Answers are case-insensitive; invalid input repeats the question, and EOF or input errors abort all planned writes. Declined replacements remain unchanged. SFM rechecks sources, destinations, configuration, and the vault inventory before applying, so edits made during questions abort the operation.

Use `--config FILE` anywhere to select configuration. `--help` and `--version` work without configuration. Exit codes are 0 for successful operations and previews, 1 for verification findings, and 2 for errors.

The standalone content-preview `diff` command and `--json` preview are removed; use `install --dry --diff` or `snapshot --dry --diff` for previews. The optional git plugin adds a separate folder-scoped `diff` for comparing git refs (see [Plugins](#plugins)). There are no `--ask`, `--review`, or `-v` modes; ordinary installation asks automatically.

## Plugins

Plugins add opt-in commands without changing core behavior. The bundled `git` plugin adds `log`, `diff`, `show`, and `full`. `log`, `diff`, and `show` scope git to the current folder inside the vault; `full` shows a whole commit. Enable it with `[plugins] git = true` in the configuration or `SFM_PLUGIN_GIT=1` in the environment. `log`, `diff`, and `show` require the vault to be inside a git repository and the current folder to be selected by the rules; `full` only requires the vault to be inside a git repository. Otherwise they report an error and exit 2. The core SFM package stays git-independent, and the plugin only reads git history without mutating the vault.

## Selection and safety

Patterns control capture, track, and forget; installation uses the complete vault independently of these rules. Patterns are ordered: a matching rule includes a path; `!` excludes it; a later match wins. `~/` identifies home paths and `/` identifies absolute paths. Bare paths also refer to home. Rules match from the namespace root. `*`, `?`, character classes, recursive `**` components, backslash escapes, and directory suffixes are supported. Selected directories include their descendants. Use `~/` for home paths rather than absolute aliases.

The vault is a payload-only directory tree: `vault/.config/app/file` installs to `~/.config/app/file`, and `vault/_/etc/app/file` installs to `/etc/app/file`. The real directory `_` is a structural container for absolute paths and is never itself installed. Home targets at `~/_` or below it are reserved; a wildcard that selects one fails. Root paths that alias home paths are rejected. Every other file or directory is a payload, including `.git/`, `.sfm.json`, and names such as `home/` and `root/`; keep administration files outside the vault.

Actual filesystem contents, permissions, and link targets are authoritative. There is no vault manifest or permission override. Preserve modes when transferring the vault; changing a payload's mode changes what installation applies. All payload directories, including absolute-path ancestors beneath `_`, are installed with their actual modes, so review directory permission changes as well as file changes.

Snapshot preserves unselected payloads, missing source roots, and directories containing retained children. Forget uses the selection rules in effect before its edit and preserves excluded descendants. Those retained payloads remain installable because installation ignores capture selection.

SFM rejects unsafe ancestors, traversal, vault self-selection, special file types, and file-type conflicts. It copies links without following them. Mutations prevalidate and freeze payloads, use atomic file replacement, and roll back filesystem changes on errors. Dry runs and verify write nothing. Selected content is shown only with explicit `--diff`, which adds output and does not prevent writes; combine it with `--dry` to preview.

Each operation compares the current source and destination directly. Snapshot and track treat selected local content as authoritative, including when vault payloads were changed externally. Installation considers only current vault payloads and leaves installed paths absent from the vault untouched.

## Configuration and locking

Configuration defaults to `$XDG_CONFIG_HOME/sfm/config.toml`, or `~/.config/sfm/config.toml`. `vault` is required; `[targets].patterns` is an array of strings; `[plugins]` optionally enables plugins such as `git`. Unknown configuration fields fail. Tracking edits preserve TOML comments and surrounding source formatting, and follow a configuration symlink to its real file.

The mutation lock is stored at `$XDG_STATE_HOME/sfm/<vault-id>/lock`, or `~/.local/state/sfm/<vault-id>/lock`. The vault ID is the full lowercase SHA-256 of its canonical absolute path, without a trailing separator. Keep the lock directory owner-private. Concurrent mutations for the same vault are rejected; dry runs and verify create no lock files.

## Migrating a version-2 vault

This layout is incompatible with the former `home/`, `root/`, and `.sfm.json` vault format. Back up the vault before migration. Move the former `home/` contents into the vault root and the former `root/` contents beneath `_`; preserve current filesystem modes, empty directories, and links, and resolve any name collisions before moving files. Move the manifest out of the vault. Administration files left inside the vault become ordinary installable payloads. Review `install --dry --diff` after migration before installing.

## Development

Run `make check` for check-only pre-commit lint hooks, module consistency, race tests, vulnerability scanning, and secret scanning. `make lint` runs manual fixers followed by checks; `make lint-chk` runs check hooks only. CI invokes the underlying Go tools directly. `make lint-fix` formats Go sources. `make build` produces a trimmed binary with version and revision metadata. Install local lint hooks with `pre-commit install`; see [CONTRIBUTING](CONTRIBUTING.md).

Use `make release:fix` to increment the highest version's PATCH, or `make release:feat` to increment MINOR and reset PATCH. Both commands fetch tags from `origin`, tag the current commit, and push the new tag. If the commit already has a tag matching `v*.*.*`, they succeed without creating or pushing a tag. See [release instructions](CONTRIBUTING.md#releases).

SFM is licensed under [MIT](LICENSE).
