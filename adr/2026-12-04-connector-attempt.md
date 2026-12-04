# Resume connector onboarding from durable attempts

Status: accepted (owner decisions D1 and D6). Invariant `adr.connector-attempt.resumable` in the [proof register](../docs/proof.md).

Tool-hub binds an attempt revision to the owner, space, approval and recipe digest. The attempt moves from approved through slot reservation, build, form, verification and readiness. Anonymous recipes skip form intake. Failed, expired and cancelled revisions are final. Every waiting state has a deadline and next actor. Transitions record effects in the same transaction. Claimed effects reenter the recorded step with the same idempotency identity.

Retry binds the failed revision to a fresh revision within the original request window and checks current grants and recipe approval. A launch retry preserves a verified binding. Broker owns account verification and draft material. Tool-hub reports preparation and readiness separately, including while waiting for catalog projection. Recovery continues from stored progress or releases the expired slot.
