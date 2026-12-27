---
type: Guide
title: Domain Docs
description: Use the glossary and architecture decisions when exploring and changing the codebase.
generated: { by: omp/claude-opus-5-6, at: 2026-12-27T01:31:44Z }
---

# Domain Docs

How the engineering skills should consume this repo's domain documentation when exploring the codebase.

## Before exploring, read these

- **`GLOSSARY.md`** at the repo root, or
- **`GLOSSARY-MAP.md`** at the repo root if it exists: it points at one `GLOSSARY.md` per context. Read each one relevant to the topic.
- **`docs/adr/`**: start at `docs/adr/index.md`, which lists every ADR with a one-line description, and read the ADRs that touch the area you're about to work in. In multi-context repos, also check `src/<context>/docs/adr/` for context-scoped decisions.

If any of these files don't exist, **proceed silently**. Don't flag their absence; don't suggest creating them upfront. The `/domain-modeling` skill (reached via `/grill-with-docs` and `/improve-codebase-architecture`) creates them lazily when terms or decisions actually get resolved.

## ADR frontmatter

`docs/adr/` is an [Open Knowledge Format](https://okf.md/spec/) v0.3 bundle. Every ADR starts with this frontmatter, then `# <title>`:

```yaml
---
type: Architecture Decision Record
title: The worker reads its configuration at startup
description: The worker reads one configuration file when it starts.
status: stable
generated: { by: <producer>/<model>, at: 2026-12-06T10:16:21Z }
---
```

- `description` is one sentence that says what was decided.
- Write `title` and `description` as plain YAML values on one line each: no `"`, no colon at the end or followed by a space, no ` #`, no space at the end, and no quote or YAML indicator such as a backtick, `[` or `*` in front.
- An ADR that a later one replaces gets `status: deprecated` and `superseded_by: <file name of the replacing ADR>`. An ADR that only amends another stays `stable` and says so in its text.
- A key of your own starts with `x-tern-kata-`; any other unknown key fails the check.
- After adding or changing an ADR, run `scripts/adr-index.sh` to rewrite `docs/adr/index.md`. `scripts/check.sh static` runs it with `--check`.

## Who wrote a page

The glossary, the ADRs, the guides in `docs/guide/` and the pages here (not `README.md`, `changelog.md` or the ADR index) name in `generated` who made the last content edit and when, in UTC:

- `by` is `omp/<model>` (or another tool's `<producer>/<model>`), or `human:<GitHub login>` for a person. Write `omp/unknown` when the model is not known; never guess it.
- Update the line in every edit that changes what the page says. A reworded title or description or a fixed typo does not count.
- `scripts/check.sh static` checks the line's form in the ADRs only.

## File structure

Single-context repo (most repos):

```
/
├── GLOSSARY.md
├── docs/adr/
│   ├── 0001-event-sourced-orders.md
│   └── 0002-postgres-for-write-model.md
└── src/
```

Multi-context repo (presence of `GLOSSARY-MAP.md` at the root):

```
/
├── GLOSSARY-MAP.md
├── docs/adr/                          ← system-wide decisions
└── src/
    ├── ordering/
    │   ├── GLOSSARY.md
    │   └── docs/adr/                  ← context-specific decisions
    └── billing/
        ├── GLOSSARY.md
        └── docs/adr/
```

## Use the glossary's vocabulary

When your output names a domain concept (in an issue title, a refactor proposal, a hypothesis, a test name), use the term as defined in `GLOSSARY.md`. Don't drift to synonyms the glossary explicitly avoids.

If the concept you need isn't in the glossary yet, that's a signal: either you're inventing language the project doesn't use (reconsider) or there's a real gap (note it for `/domain-modeling`).

## Flag ADR conflicts

If your output contradicts an existing ADR, surface it explicitly rather than silently overriding:

> _Contradicts ADR-0007 (event-sourced orders), but worth reopening because…_
