# OAuth for connectors

## Context

OAuth login, tokens and client secrets belong to credential-broker. A remote
MCP request needs a current access token scoped to the reviewed recipient.

## Decision

Broker owns provider metadata validation, client registration, PKCE,
authorization return, token exchange and refresh. Use reviewed Dynamic Client
Registration when offered. Otherwise use the operator's client provisioned
through `hubctl secret set oauth/<issuer>`. This supports Slack and Google
Workspace providers that use operator clients. The inbound gateway relays
the callback to the broker and the paired browser resumes its form.

Bind state, redirect URI, PKCE verifier, resource and granted scopes to the
pending form revision. Accept a code once. Audit the token operation and
reconcile a refresh atomically. If a refresh is rejected or an exchange is
uncertain, ask the owner to sign in again. A successful exchange still
requires the reviewed verification read and recorded binding.

Each reviewed call obtains a current token from the broker. Egress applies
the auth header at the approved remote origin under the same call boundary
as other remotely applied credentials. Token material remains scoped to
that use and outside tool results.

## Owner decisions

On 2026-12-07 the owner included Slack and Google Workspace OAuth. Broker is
the sole owner of OAuth grant flows, client selection and token versions.
Remote MCP discovery can supply source facts for review.

## Invariants

Owns invariant `adr.remote-mcp-oauth.approved-peer`.

## Rejected

An egress-owned OAuth socket route, tokens retained by the agent, and
reuse of a code after an uncertain exchange.
