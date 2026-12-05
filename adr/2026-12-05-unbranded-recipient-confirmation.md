# Require recipient confirmation without provider evidence

Status: accepted (owner decision B6). Extends [exact recipient approval](2026-12-04-connector-recipient-approval.md). Evidence follows `adr.connector-recipient-approval.exact-address` in the [proof register](../docs/proof.md).

A recipe can lack provider facts when its source does not supply them. Absence of those facts is not evidence that the recipient is familiar. An unbranded recipient therefore requires the same explicit confirmation as a branded recipient outside the provider's reviewed hosts. The form presents the exact authority without inventing a provider label. Broker binds that confirmation requirement into the form context and refuses a submission that omits the decision.

A later catalog or publisher namespace may supply provider evidence. That evidence can relax confirmation only when it is part of the reviewed recipe and its reviewed hosts contain the exact recipient authority. It never relaxes confirmation for a recipient outside those hosts.
