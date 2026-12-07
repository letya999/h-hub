# Reconcile only installation-owned resources

The janitor reconciles only resources owned by the installation and respects a creation grace period.

Invariant `adr.orphan-janitor.installation-scope`.
