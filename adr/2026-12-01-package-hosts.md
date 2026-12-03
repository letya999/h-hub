# Build tools only from reviewed package locks

Status: accepted. [Extended packaging target](2026-12-03-connector-recipe-contract.md).

Spawn-controller fetches locked packages through egress, verifies the lock and builds offline with a platform template and pinned base. Record one image per build key and reuse its pin at runtime. A changed lock or base requires review. Invariant `adr.package-hosts.reviewed-build`.

A Git source build pins the commit, archive digest and base image. Normalize regular archive members under the source directory and use the platform Dockerfile. The reviewed build command runs offline as an unprivileged user. Runtime launch arguments are separate from the build command. Runtime credentials have no role in the build.

A GitHub repository or commit link may select an imported Git recipe with an unambiguous revision or the exact commit pin. MCPB v0.3 and v0.4 use digest-pinned HTTPS bundles and the same offline worker build for Linux binary, Node.js and Python with bundled dependencies. Check the archive, manifest and reviewed launch before building. A mapped manifest secret field permits a bridge placeholder only. Host substitutions, unreviewed environment values and online dependency installation fail admission.
