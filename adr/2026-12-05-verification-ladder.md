# Grade credential verification instead of demanding one proof

Status: accepted (owner decision B2). Supersedes the single `confirmed` requirement in the [credential lifecycle](2026-12-03-credential-lifecycle.md). Evidence follows `adr.verification-ladder.graded-proof` in the [proof register](../docs/proof.md).

Requiring an account and a permission in one reviewed answer refused providers that publish neither, so a correct credential for GitHub or Notion could not be used at all. Verification now reports the highest rung it reached. `authenticated` means the reviewed operation was refused without the credential and succeeded with it. `account` adds an identifier the provider returned for the credential's own account, taken from the verification profile's account path or from a read-only identity tool marked at review. `confirmed` adds the permission the recipe requires. An anonymous success is still no proof and still refuses, and an uncertain outcome is still uncertain.

`authenticated` is the least rung that activates a connection. The rung is shown wherever the connection is shown, including the words saying a permission was not checked, and the audit records the rung with the outcome. A recipe states what its provider can prove; it cannot claim a rung the answer did not reach.

Invariant `adr.verification-ladder.graded-proof`. See the [proof register](../docs/proof.md).
