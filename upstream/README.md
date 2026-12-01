# Upstream files this fork does not use

Files from [Syncthing](https://github.com/syncthing/syncthing)'s repository root that only upstream's own
infrastructure needs. They are moved here, not deleted, to keep the fork's root short (GitHub lists every
root entry above the README) while merging a later Syncthing release stays easy: git follows the moves,
so upstream's edits to these files land here.

| File | Used by upstream for |
|---|---|
| `Dockerfile*`, `README-Docker.md` | Docker images of Syncthing and its servers (relay, discovery, crash reporting, usage reporting, upgrades). This fork makes no Docker images. |
| `.codecov.yml`, `.deepsource.toml`, `.policy.yml` | Code coverage, code analysis and pull-request policy services |
| `CONDUCT.md`, `CONTRIBUTING.md`, `GOALS.md` | The Syncthing project's community rules. Kept out of the root and `.github/` so GitHub does not show them as this fork's own. |
| `relnotes/` | Drafts of upstream release notes (`script/relnotes.go`). This fork's changes are in [CHANGELOG.md](../CHANGELOG.md). |
| `build.ps1`, `build.sh` | Wrappers around the build tool. The tool itself moved to `script/build.go`: run `go run script/build.go ...` from the repository root. |
| `.golangci.yml`, `.yamlfmt` | Upstream CI's linter and YAML formatter settings |

Upstream's CI workflows in `.github/` still name the Dockerfiles at the root; they do not run for this fork.
