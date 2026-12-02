# Store one fact per Markdown line

Status: accepted. Target design.

The memory passport sets file, vault and pinned budgets and inbox TTL. Vault paths are normalized ASCII matching `[a-z0-9-]+(/[a-z0-9-]+)?\.md`. Use `os.Root`, refuse symlinks, invalid paths and normalization collisions. Each file has only a `summary` frontmatter field (120 characters) and declarative bullet lines (280 characters each). Reject budget violations explicitly.

`pinned/` is always recalled within its budget (initially about 2 KiB). `inbox/` is expiring and excluded from recall. Other paths are topics. Generate navigation from paths and summaries. Git and operation receipts provide the log. Invariant `adr.memory-vault.bounded-files`.
