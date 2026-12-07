# Issue leases only to declared credential consumers

Credential-broker binds short-lived leases to a declared consumer and credential reference. Access to the acquire operation alone cannot authorize a different reference.

Invariant `adr.broker-leases.reference-scope`.
