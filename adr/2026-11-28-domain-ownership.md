# Give every durable boundary one owner

One service owns each state, rule and storage boundary. Other services use authorized operations exposed by that owner.

Invariant `adr.domain-ownership.single-writer`.
