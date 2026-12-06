# Bind a connector origin to the credential account

Accepted (owner decision D3, 2026-12-07). A recipe can declare a URL configuration field and a DNS suffix constraint. The protected form binds the selected HTTPS origin to the account. Tool-hub derives the account's effective launch and verification from the approved recipe and that origin. The broker pins that recipient for lease decisions. Egress resolves only public addresses and checks the pinned origin on every request.

| Secret visibility | Fixed recipient | Account-selected recipient |
|---|---|---|
| Credential plaintext | Broker, scoped egress, approved child | Broker, scoped egress, approved child |

| Network reachability | Fixed recipient | Account-selected recipient |
|---|---|---|
| Connector worker | Approved authorities | Approved origin for its account, within the recipe constraint |
