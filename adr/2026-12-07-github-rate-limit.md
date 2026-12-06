# Report GitHub API throttling explicitly

Accepted (owner decision D4, 2026-12-07). Use public raw and codeload endpoints for source files. Use the unauthenticated GitHub API to verify commits. Report explicit throttling on 403 or 429 with the available reset time. Defer GitHub API credentials. Any future token must come from the credential-broker descriptor allowlist.
