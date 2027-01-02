## Agent skills

### Issue tracker

Issues live in kata (project `tern-kata`), driven through the `kata` CLI. See `docs/agents/issue-tracker.md`.

### Triage labels

Default five-role vocabulary, applied as kata labels. See `docs/agents/triage-labels.md`.

### Domain docs

Single-context: one `GLOSSARY.md` and `docs/adr/` at the repo root. See `docs/agents/domain.md`.

### Attachments

Files on Issues are kata's native Docbank attachments: reading them, reading the old `tern-kata.attachment.<name>` and `attachment.<name>` keys holding `{host, path}`, attaching evidence and Docbank setup are in `skills/kata/SKILL.md`. Migrating the old keys (`tern-kata migrate-attachments`) is in `skills/tern-kata/SKILL.md`.

## Checks

Commands, smoke options and the Windows dev install: `docs/guide/development.md`.

- Before each commit: `scripts/check.sh static` (about 40 s, ends with `CHECKS ok`).
- Go tests for the packages you changed (cached unless the code changed; full runs without `-count=1`, about 35 s uncached).
- After a change under `internal/worker`: `CGO_ENABLED=1 go test -race '-gcflags=modernc.org/...=-d=checkptr=0' ./internal/worker/` (about 1.5 min; CI builds without cgo, so only this and the push gate run the race detector). The flag turns the pointer check off in the modernc.org modules only (the translated SQLite and its C library), where it takes half the CPU; race detection stays on everywhere.
- After a UI change: the smoke steps that cover it, plus every step naming an id, class or text the diff renames or removes (`grep -rl <id> smoke/steps`), each as `./smoke/run.sh smoke/steps/NN-name.sh` (5-15 s).
- The full `./smoke/run.sh` once per branch (about 2 min; the push gate runs it).
- Stop only the smoke servers you started; other agents run theirs beside yours.
- After each merge or release the user can notice, before you report it: pull `main` in the primary checkout and run `scripts/dev-install.sh` there. You install it, not the user: it puts the build here and on the Windows window machine, which runs its own plugin copy.

## Branches

`main` is protected: work lands through a pull request whose head is `verified` (docs/guide/development.md) on a branch up to date with `main`; no approval is needed, and only an admin can merge past a red check. Branch from `main`, push the branch, open the PR with `gh pr create`, and merge it once it is `verified`.

## Changelog

Every user-visible change adds its line under `## [Unreleased]` in `CHANGELOG.md`, in the commit that closes its spec or ticket. Entry rules and release steps: `docs/agents/changelog.md`.
