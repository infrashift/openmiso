# OpenMiso

OpenMiso is a hard fork of Consul 1.16.3 (commit `1123b47`, MPL-2.0). The
command is `miso`. The fork never merges back. The OKF wiki in `.okfw/` holds
the decisions, the roadmap, the CVE register, the bug register and the
metrics. Read `.okfw/index.md` first. The sibling fork OpenRonin (`../openronin`)
uses the same gates and the same wiki layout.

## Rules

- Do not copy code from Consul 1.16.4 or later, from Consul 1.17 or later, or
  from Consul Enterprise. That code uses the BUSL license or is not public.
  Read only bulletins, changelog lines, issue text and public documents. Do
  not open an upstream fix diff (ADR-0001).
- Keep each HashiCorp copyright line and each SPDX line.
- Write documents and code comments in ASD-STE100.
- Follow the NASA Power of 10 rules. Use `lib/assert` for invariants
  (ADR-0006).
- Do not push to the `origin` remote. It is the HashiCorp repository.

## Build and gates

- Use `zmake <task>`. `make <task>` also works. `zmake help` lists the tasks.
- Run `zmake tools-install` once. It installs the pinned tools in `.tools/`.
- When you change the `Makefile`, make the same change in the `ZMakefile`.
  `zmake parity` checks this.
- Work in phases on the `openmiso` branch. Work in a loop: change, lint,
  verify. Repeat until `zmake verify` passes. Start the next phase only when
  the current phase passes.
- Update the OKF wiki in the same change: the roadmap, the registers, the
  decisions and the LOC and findings metrics (`zmake loc`).
- Add a line to `CHANGELOG.md` under `## [Unreleased]` for each change that a
  user can see (Keep a Changelog 1.1.0, ADR-0012). Do not change
  `CHANGELOG-HASHICORP-CONSUL-1.16.3.md`.

<!-- BEGIN okfw -->
## Project knowledge base (okfw)

consul keeps a local-first OKF wiki in `.okfw/`: markdown concepts with
YAML frontmatter, linked to each other. The files are the whole database —
search and the link graph are computed from them on demand, so there is no
index to build and nothing to sync. Each directory's `index.md` is generated
and gives a cheap overview before you open anything (OKF section 8).

- **Search before you derive.** `okfw search "<query>"` / `okfw_search`. The
  wiki holds what the code does not say — why things are built the way they
  are, what was considered and rejected, dependency and security findings,
  operational context, open work. Check it before explaining a design,
  assessing risk, or running an analysis someone may already have recorded and
  adjudicated.
- **Browse top-down.** Each directory's `index.md` lists its concepts with
  their descriptions (`okfw_read {"ref":"<dir>/"}` over MCP). Open only what fits.
- **Search before you write**, too, so a new concept links to what already
  exists instead of duplicating it.
- **Link actively** — `[Title](/dir/file.md)` from the wiki root; any other
  path is relative to the linking file. Links are what makes the wiki more
  than a folder.
- **One idea per concept**, with a one-sentence `description`.
- **Use `okfw move` / `okfw delete`, never `mv` / `rm`.** `move` repairs every
  link to the concept and its own relative links, and both keep the `index.md`
  listings current; the shell commands break the links and leave the listings
  stale.
- **`status` is the OKF lifecycle field** (`draft`/`stable`/`deprecated`), not
  task state. Mark superseded knowledge rather than deleting it, naming the
  replacement with `--superseded-by`; `okfw search --current` follows it.
- **Custom metadata goes in `x-<producer>-<name>` keys** — the schema is
  closed and rejects any other unrecognized key.
- Don't edit `index.md` or `log.md`; okfw generates them.

Results are capped and say so: `truncated`, or `… N more`, means you did not
see everything — raise the limit or page with `--offset`/`"offset"`.

`okfw mcp` serves all of this as MCP stdio tools named `okfw_*`.
<!-- END okfw -->
