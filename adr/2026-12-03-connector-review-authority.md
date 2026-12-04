# Reserve new connector review for operators

Status: accepted (owner decision, 2026-12-03).

An operator provisions `connectors.review` in the effective passport. Only its holder can initiate review of new executable content, which still requires an explicit human answer. `connectors.manage` lets a user bind or remove a compatible reviewed recipe. For a direct remote connector using bearer or Basic authentication, the owner enters or confirms the exact destination and the operator approves it for the reviewed revision. The model can suggest a candidate. Show the canonical host to the owner and bind Egress to the approved endpoint. A destination change requires new review. Granting review through onboarding would let a user admit runnable content beyond their self-service authority. Product scope follows [connector catalog](2026-11-30-connector-catalog.md). Evidence for `cap.connectors.review` is in the [proof register](../docs/proof.md).
