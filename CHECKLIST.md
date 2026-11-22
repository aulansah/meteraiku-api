# Progress Checklist

Legend: [x] done and covered by tests · [~] partial · [ ] not started

## Foundation
- [x] Modular monolith layout (`cmd/`, `internal/modules/*`, `internal/providers`)
- [x] Environment config + validation outside `local`
- [x] PostgreSQL pool, Redis client
- [x] SQL migrations applied on start, idempotent, tracked in `schema_migrations`
- [x] Error envelope with stable codes + correlation ID
- [x] Health check, graceful shutdown, server timeouts
- [x] Docker Compose (Postgres :5433, Redis, MinIO) + API image (`--profile app`)
- [ ] CI pipeline (build, vet, unit + e2e tests)
- [ ] OpenAPI / Swagger spec

## Auth
- [x] Register (bcrypt), phone validation
- [x] OTP via Redis: TTL, single use, 3 attempts, 30 s resend cooldown, purpose-scoped
- [x] Login lockout (5 failures / 15 min)
- [x] JWT access token (15 min, `typ=access`, HS256 only)
- [x] Rotating single-use refresh tokens (SHA-256 at rest), logout, revoke-all on password reset
- [x] Password reset via OTP, no account enumeration
- [x] Transaction PIN with lockout (5 failures / 15 min)
- [ ] SMS gateway (OTP is returned in `local`, logged elsewhere)
- [ ] Biometric unlock on device

## Identity
- [x] KTP + selfie upload to private bucket
- [~] e-KYC provider (mock auto-approves)
- [ ] Manual review / rejection flow

## Wallet
- [x] Server-authoritative balance in stamp units
- [x] Reserve → finalize / release in the same transaction as the business change
- [x] History consistent with balance (verified by e2e)

## Payment
- [x] Idempotent order creation, server-side price
- [x] HMAC-SHA256 webhook verification
- [x] Duplicate webhook safe, no re-pay of a paid order
- [x] Lazy expiry (1 h)
- [x] Local-only payment simulation
- [ ] Real payment gateway
- [ ] Reconciliation job for orders stuck in `pending`

## Documents
- [x] PDF validation by content, page count, size/page limits
- [x] Owner-only access on every route (404 for others)
- [x] Stream download of original and stamped file
- [ ] Retention / deletion policy

## Stamping
- [x] Page + normalized position, signature-zone guard
- [x] Idempotency-Key, concurrency guard (one winner)
- [x] Validations before reservation; release on every failure path
- [x] Stamped PDF with QR mark + SHA-256 fingerprint
- [~] Asynchronous providers (handled up to `processing`; no result webhook yet)
- [ ] Real signature-area detection (fixed bottom-right zone today)
- [ ] Official e-Meterai via PERURI-licensed distributor

## Verification
- [x] Unguessable public code (60-bit), `/v/{code}` page + JSON API
- [x] Minimal public data, uniform 404, per-IP rate limit
- [ ] Rate limit in Redis (shared across instances)

## Notifications
- [x] Payment + stamping events, unread count, mark all read
- [ ] Push notifications

## Observability & audit
- [x] Request logging with correlation ID
- [ ] Write `audit_logs` for login, payment, stamping, download
- [ ] Metrics / tracing (OpenTelemetry, Prometheus)

## Mobile app
See [meteraiku-app CHECKLIST](https://github.com/aulansah/meteraiku-app#progress).
