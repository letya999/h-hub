# Admit shipped recipe artifacts as reviewed data

Status: accepted (owner decision D2, 2026-12-05).

The `json-state` gate sees only an extension, so it cannot distinguish runtime state in JSON files from immutable release artifacts. A file under `recipes/` is a reviewed declaration in the same form `hubctl recipe export` writes and `hubctl recipe import` reads; it is read at startup, never written at runtime, and holds no credential or machine state.

The gate exempts exactly `recipes/*.json`. Every other JSON or JSONL file remains refused. The recipe digest, startup verification and release review remain the controls for these artifacts.
