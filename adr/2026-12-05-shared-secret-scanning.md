# Scan user text with one secret detector

Status: accepted (owner decision D9, 2026-12-05).

Chat ingestion and memory admission previously needed the same judgment, but separate rule sets could
drift and admit in one path what the other refused. `shared/secretscan` owns the single detector. Its
rules cover credential-shaped text, dotenv files and forwarded messages; callers decide only how refusal
is presented in their own domain.

The detector is a boundary control, not a storage format. Detected material is not written to Hermes history, chat, logs, memory or a database.
