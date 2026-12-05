# Ship reviewed recipes as a folder in the release

Status: accepted (owner decision B5). Extends [one review per recipe](2026-12-05-platform-recipe-lifecycle.md). Evidence follows `adr.shipped-recipe-folder.release-reviewed` in the [proof register](../docs/proof.md).

A release may carry a `recipes/` folder. Each file holds one recipe in the form `hubctl recipe export` writes and `hubctl recipe import` reads, so a recipe built from a catalog entry and a recipe shipped with the platform are the same artifact. Tool-hub reads the folder once at startup, verifies each file's digest against the recipe it holds, and records it under the `platform` registry as published. The folder is never written at runtime and holds no credential.

The release review is the human review these recipes get, and it is recorded with the release evidence. A shipped recipe is superseded like any other: a newer revision from the same source, or a later release, opens a draft naming what changed. An installation that trusts no shipped recipe removes the folder, and nothing else depends on its presence.

Invariant `adr.shipped-recipe-folder.release-reviewed`. See the [proof register](../docs/proof.md).
