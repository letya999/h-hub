# Confirm the exact credential recipient

Status: accepted (owner decision D3). Evidence follows `adr.connector-recipient-approval.exact-address` in the [proof register](../docs/proof.md).

For remote credentials, the private owner request presents the destination authority in canonical ASCII on its own line. The answer binds the approved recipe digest and recipient. A changed recipient requires a reviewed revision. Egress applies the same issued scope and approved operation.

The form names the approved recipient and the declared provider before asking for a credential. When the actual authority is outside the reviewed provider domains, the user must explicitly confirm the recipient. Broker checks the decision for the paired request and attempt. The form context binds the reviewed recipient and its confirmation requirement.
