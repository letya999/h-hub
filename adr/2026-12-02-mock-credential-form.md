# Deliver connector forms through the private mock channel

Status: accepted. This is a development and test route.

Channel-hub resolves the private mock address to the approved owner and sends the link to its operator-only outbox. The broker issues an expiring approval-bound browser ticket without Telegram identifiers. Ingress accepts the ticket only from its configured loopback origin. Public forms require verified Telegram proof. Mock messages carry neither credentials nor OAuth proof. Invariant `adr.mock-credential-form.private-origin`.
