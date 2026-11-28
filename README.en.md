# Gitbulk

<p align="center">
  <a href="README.en.md">English</a> |
  <a href="README.md">Русский</a>
</p>

Gitbulk is a command-line tool for two-way synchronization of multiple Git
repositories: new branches, commits, tags and deletions spread to every
remote, and independent changes to the same branch from different
repositories are merged automatically. It ships as a single binary. The
hosting platform does not matter: gitbulk sees an ordinary remote and uses
no platform APIs. History is never rewritten: no successfully fetched
commit is ever lost.

- **Nothing is lost.** Integration is merge and fast-forward only; force
  push is forbidden, history rewriting is an error.
- **Any platform, any number of remotes.** GitHub, GitLab, GitFlic,
  GitVerse, self-hosted — to gitbulk they are just git remotes; there is no
  platform-specific logic.
- **No database.** All synchronization state lives in an auxiliary git
  repository in `workdir`.
- **Static binary.** Pure Go without cgo, ~6 MB (linux/amd64); needs only
  git ≥ 2.38 and standard git authentication.

Example config:

```yaml
# gitbulk.yml — two-way sync of one repository across several hosting platforms
repositories:
  - git: https://br.rnds.pro/ruby/gitbulk.git
    mirrors:
      - git@github.com:RND-SOFT/gitbulk.git
      - git@gitflic.ru:rndsoft/gitbulk.git
      - git@gitverse.ru:rndsoft/gitbulk.git
```

```bash
gitbulk   # one pass: branches, tags and deletions have spread to every remote
```

## Requirements

- git ≥ 2.38 (`git merge-tree --write-tree` is used);
- authentication is plain git (ssh-agent, credentials from the user's
  environment); the utility stores no secrets and configures no access
  itself.

## Installation

Via `go install` (Go 1.27+ required):

```bash
go install github.com/RnD-Soft/gitbulk/cmd/gitbulk@latest
```

Or grab a prebuilt binary from the GitHub release
([RND-SOFT/gitbulk/releases](https://github.com/RND-SOFT/gitbulk/releases)):

```bash
curl -fsSL https://github.com/RND-SOFT/gitbulk/releases/latest/download/gitbulk-linux-amd64 -o gitbulk
chmod +x gitbulk
sudo mv gitbulk /usr/local/bin/
```

## Quick start

```bash
# 1. Describe the targets — what to sync with what
cat > gitbulk.yml <<'EOF'
workdir: repos
twoway: true
repositories:
  - git: git@github.com:RND-SOFT/gitbulk.git
    mirrors:
      - git@gitflic.ru:rndsoft/gitbulk.git
EOF

# 2. Trial run: fetch and local integration run,
#    nothing is sent to remotes
gitbulk --dryrun

# 3. Production run — one pass over all targets, then the tool exits
gitbulk
```

## Usage

```bash
gitbulk                                            # configuration ./gitbulk.yml
gitbulk --config /etc/gitbulk/gitbulk.yml
gitbulk --dryrun                                   # send nothing to remotes
GITBULK_CONFIG='{"repositories": [{"git": "git@github.com:RND-SOFT/gitbulk.git", "mirrors": ["git@gitflic.ru:rndsoft/gitbulk.git"]}]}' gitbulk
```

Configuration comes from a file (`--config`) or from JSON in the
`GITBULK_CONFIG` environment variable (the `--config` flag also accepts
JSON instead of a path).

| Flag       | ENV              | Meaning                                                                                   |
| ---------- | ---------------- | ----------------------------------------------------------------------------------------- |
| `--config` | `GITBULK_CONFIG` | path to gitbulk.yml (default `./gitbulk.yml`) or JSON                                     |
| `--dryrun` | `GITBULK_DRYRUN` | send nothing to remotes (ENV parses leniently: true/yes/y/1/on/t)                         |
| `--debug`  | `LOG_LEVEL`      | `--debug` — debug logging; `LOG_LEVEL` sets the level: debug, info, warn, error           |
| `--version`|                  | print the gitbulk version and exit (same output as the `version` command)                |
|            | `GITBULK_REPOS`  | set by the utility: absolute `workdir` path, for external scripts and hooks               |

Precedence: explicit flag > environment variable > configuration >
default value. Logging: `--debug`/`LOG_LEVEL` overrides the
configuration's `log_level`.

Logs are colored when the output goes to a terminal (TTY): target start —
brown, summaries (report) — bright green, errors — red, `[цель=…]`
attributes — dark gray. `NO_COLOR=1` disables color; output redirected
to a file or pipe stays monochrome.

Exit codes: 0 — all targets processed; 1 — some targets have errors
(including a cycle ending in `PARTIAL_SUCCESS`); 2 — usage error (unknown flag,
malformed ENV), or a configuration/environment error (config unreadable
or invalid, `workdir` cannot be created, git unusable). In the latter
case no targets are processed.

## Configuration (gitbulk.yml)

An annotated example — [gitbulk.yml.example](gitbulk.yml.example).

```yaml
workdir: repos       # directory for integration repositories; optional, default "repos"
twoway: true         # default mode for all targets; optional, default true
log_level: info      # debug, info (default), warn, error
timeout: 1m          # timeout for network git commands; default 15m
repositories:        # sync targets — always a list, even with a single element
  - git: https://br.rnds.pro/ruby/gitbulk.git # repository address
    twoway: false    # mode for this target; otherwise the top-level `twoway` applies
    mirrors:
      - git@github.com:RND-SOFT/gitbulk.git
      - git@gitflic.ru:rndsoft/gitbulk.git
      - git@gitverse.ru:rndsoft/gitbulk.git
  - git: git@br.rnds.pro:ruby/worker_killer.git
    mirrors:
      - git@gitflic.ru:rndsoft/worker-killer.git
```

## Targets

gitbulk always works with the `repositories` list of targets, even when
it holds a single element. Targets are processed one by one,
independently: an error in one target does not stop the others; a summary
of all targets is printed at the end.

## Two-way sync cycle

fetch from all remotes → classify changes against baseline refs
→ merge independent changes of the same branch (merge, fast-forward)
→ propagate agreed deletions → push branch by branch
→ sync and restore tags (tags are never deleted)
→ verify actual state → update baseline only after all N remotes confirm
→ report.

## Build

```bash
make build          # ./gitbulk — debug build (dlv-ready)
make release        # ./gitbulk — optimized build (-trimpath)
make test           # tests: go test ./cmd/... ./internal/...
# or
go build -o gitbulk ./cmd/gitbulk
```

## Mirrors

[![Github](https://lysander.rnds.pro/api/v1/badgen/github/@RND-SOFT/green?icon=git&label=Github)](https://github.com/RND-SOFT/gitbulk)
[![Gitflic](https://lysander.rnds.pro/api/v1/badgen/github/@RNDSOFT/blue?icon=git&label=Gitflic)](https://gitflic.ru/project/rndsoft/gitbulk)
[![Gitverse](https://lysander.rnds.pro/api/v1/badgen/github/@RNDSOFT/purple?icon=git&label=Gitverse)](https://gitverse.ru/rndsoft/gitbulk)

## Documentation

- [IDEA.md](IDEA.md) (Russian) — brief specification: principles,
  invariants, data model.
