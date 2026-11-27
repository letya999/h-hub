# Phase 13 follow-up · Agent Skills

A package follows the [Agent Skills specification](https://agentskills.io/specification).
Its published view is /workspace/skills/<name>/ and its entry point is
SKILL.md. A package can contain scripts, references, templates, binary
assets and other nested files. Only the workspace layout belongs to the
workspace passport. Source selection and package revisions belong to
spawn-controller. Tool selection and capabilities retain their existing
passport owners.

The default workspace receives hhub-platform. Already installed skills
are imported before switching the readers. Owners can install folders
and ZIP files, edit, review, publish, archive, export and restore complete
revisions. The adapter uses live package metadata, a budgeted catalog,
full-catalog search, and on-demand reads of pinned instructions and
resources. Changes take effect within an existing runtime and conversation.
All native harness discovery is disabled in managed mode. The package
registry controls explicit selection and can disable the entire harness
source.

Access requires the applicable grants for skills.read, skills.edit_own,
terminal.exec, and skills.use_credentials. Published script changes need
human approval. Scripts run in the worker against an immutable package
tree. The credential-broker resolves approved cred:// bindings, and
spawn-controller delivers a single-use lease out of band to the worker.

Readiness requires just check, real-container scripted model scenarios
for each callable tool and capability, a same-session update and source
disable scenario with the pinned Hermes image, and a worker canary for
credential isolation and cleanup. Interactive PTY, network package
fetching and new egress routes belong to separate work.

## Operator commands

The default workspace ships `hhub-platform`. Select the `skills`
toolset where the agent should have a catalog. Grant `skills.read` for
discovery and `skills.edit_own` for package changes. Existing spaces
retain their grants during migration.

Use `hubctl skills OWNER SPACE discover harness-bundled` to view the
bundled collection. Install an exact folder with
`hubctl skills OWNER SPACE install harness-bundled apple/imessage`.
The `harness-on` and `harness-off` actions control the whole source.
The `choose NAME SOURCE`, `hide NAME`, and `reset NAME` actions
control a collision or hide a single name.

The `workspace` action reads a JSON request with `edit` and `key` on
stdin. Set `edit.action` to `install` and point `edit.source` at a local
folder or ZIP under `files/` or `inbox/`. Review the candidate revision
before sending it back in `revision` for an executable package.

Use `hubctl secret set-skill OWNER SPACE CONNECTION` with the value on
stdin. Bind the resulting reference with
`hubctl secret bind-skill OWNER SPACE SKILL REVISION SCRIPT SLOT REF`.
Append `#VERSION` to pin a connection version or pass `-` to remove a
binding. A manifest with `scripts.<path>.credentials` declares the slot
names. The worker supplies each value as a temporary descriptor
accessible through its corresponding `SLOT_FILE` variable.
