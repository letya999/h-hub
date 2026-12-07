# Verify signed requests at the owning domain

Stateless ingress routes authenticated service calls carrying signed public forms and webhooks to their
owners. The receiving domain verifies signing, scope and replay. Credential-broker owns form pairing and
authorization for secret writes.

Invariant `adr.ingress-ownership.paired-form`.
