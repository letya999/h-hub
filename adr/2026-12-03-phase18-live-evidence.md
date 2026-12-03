# Keep live provider checks in release acceptance

Status: accepted (owner decision, 2026-12-03).

Use the [proof register](../docs/proof.md) to record what fixture-based acceptance verifies on the phase branch. Scripted model and local OAuth issuer results prove behavior under controlled inputs. The public intake test exercises the production Telegram and HTTPS handlers against a synthetic Bot API.

Defer live model recall evaluation, real-provider OAuth, and live elapsed-time evidence to the v0.1.0 acceptance run on an authorized installation. Run recall with and without the relevant saved fact for the same prompt. Check the provider login, refresh and repeated login with a scoped test account. Record the provider, reviewed revision, allowed and denied paths, and observed elapsed times.
