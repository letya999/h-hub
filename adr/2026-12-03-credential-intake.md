# Connector intake and sign-in

## Context

An owner needs to review the actual credential recipient and submit material
without exposing it to the agent. Credential-broker owns the form, paired
session, staged credential and expiry.

## Decision

Recipes select `secret_fields`, `oauth2`, `device_link` or `config_only`
per account variant. The form shows the reviewed recipient, exact setup
requirements and method. The owner confirms the recipient on the bound
chat before credential issuance. The browser pairing binds the owner, space,
recipe revision and browser. Only the paired browser may resume or submit.
A reissued form retires the old pairing and ticket atomically.

Seal browser submissions with HPKE to credential-broker. Ingress serves the
first-party UI and relays ciphertext. Tool-hub receives operation status and
the broker's `form-ready` and `form-closed` events. Credential material,
passwords and raw provider responses stay out of prompts, logs and chat.
An installation can enable the mock form on loopback for scripted tests.

Broker owns a 15-minute form lifetime. It displays either typed inputs,
an OAuth action or the reviewed device QR. For Telegram, broker records the
QR and an optional 2FA screen in the same form machine. An open form can
request a password and then proceed to pending verification. A restarted
device attempt can reissue a QR and retire the old ticket. Passwords are
sealed through the paired form and cleared when that attempt closes.

For `config_only`, validate the approved non-secret settings, bind their
network endpoints and send them to the reviewed launch. Anonymous
verification publishes no credential version. Model-visible state carries
the minimum needed for the next owner action.

## Owner decisions

On 2026-12-07 the owner assigned the 15-minute deadline exclusively to
credential-broker and included personal Telegram QR and 2FA. Browser
automation is deferred until its own credential and network boundaries
have acceptance evidence.

## Invariants

Owns invariant `adr.credential-intake.attempt-revision`.
Owns invariant `adr.credential-intake.first-account-rollback`.
Owns invariant `adr.credential-intake.paired-schema`.
Owns invariant `adr.credential-intake.registered-provider`.
Owns transferred invariant `adr.verified-secret-form.canary-isolation`.
Owns transferred invariant `adr.verified-secret-form.single-use-binding`.
Owns transferred invariant `adr.mock-credential-form.private-origin`.
Owns transferred invariant `adr.credential-form-text.reviewed-presentation`.
Owns transferred invariant `adr.connector-recipient-approval.exact-address`.

## Rejected

Secrets in chat, independent tool-hub expiry, reusable unpaired form links,
and a separate owner-facing protocol for Telegram prompts.
