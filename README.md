# MeteraiKu API

MeteraiKu is a document stamping service written in Go with **chi, pgx and PostgreSQL**. A user buys stamp credits,
uploads a PDF, places the stamp on a page, confirms with a PIN and downloads the stamped file. Every stamped PDF carries
a QR code that anyone can scan to check the stamping record. The backend handles the parts that break in real systems:
a credit is never lost or charged twice, only one of many concurrent stamping requests wins, refresh tokens rotate,
suspended accounts lose access immediately, and every error has one consistent shape.

<p align="center"><img src="docs/screenshots/qr-ke-verifikasi.jpg" width="760" alt="QR pada PDF bermeterai membuka halaman verifikasi"></p>

> The mark is an original MeteraiKu proof-of-stamping QR, **not** an official Indonesian e-Meterai. Issuing official
> e-Meterai requires a PERURI-licensed distributor; the code keeps that behind a `StampingProvider` interface.

Visual docs: [`docs/tutorial.html`](docs/tutorial.html) walks through the whole build from opening VS Code to green CI.
Interactive API docs are served by the binary at <http://localhost:8080/docs> (Swagger UI). Clients:
[meteraiku-web](https://github.com/aulansah/meteraiku-web) (Vue 3, user app and admin panel) and
[meteraiku-app](https://github.com/aulansah/meteraiku-app) (Flutter).

![CI](https://github.com/aulansah/meteraiku-api/actions/workflows/ci.yml/badge.svg)

## Table of contents

- [Business requirements](#business-requirements)
- [Technology stack](#technology-stack)
- [Architecture](#architecture)
- [Project structure](#project-structure)
- [Database design](#database-design)
- [Getting started](#getting-started)
- [Environment variables](#environment-variables)
- [API documentation](#api-documentation)
- [Authentication flow](#authentication-flow)
- [Purchase and payment flow](#purchase-and-payment-flow)
- [Stamping flow](#stamping-flow)
- [Public verification](#public-verification)
- [Admin](#admin)
- [Testing](#testing)
- [CI](#ci)
- [Git workflow](#git-workflow)
- [Known limitations](#known-limitations)

## Business requirements

| Module | What it does |
|---|---|
| Auth | Register with phone + password, OTP verification, login with lockout, rotating refresh tokens, logout, password reset, transaction PIN |
| Identity | KTP + selfie upload, automatic approval (mock e-KYC) or manual review by an admin with a rejection reason |
| Wallet | Stamp credit balance, history; credits are reserved during stamping and either finalized or released |
| Payment | Orders with server-side pricing, payment instructions, signed webhooks, lazy expiry, local payment simulator |
| Documents | PDF upload with content validation, list, detail, download of the original or stamped file |
| Stamping | Page + position, signature-zone guard, PIN, idempotent stamping, QR mark, SHA-256 fingerprint of the result |
| Verification | Public page and JSON endpoint for a stamp code |
| Notifications | Payment, stamping and identity-review events, unread count |
| Admin | Dashboard, identity review, user search, suspend / activate, all orders and stampings |

Rules the code guarantees (each one has an end-to-end check):

- A failed stamping never consumes a credit, and a retried request never consumes two.
- When several requests stamp the same document at once, exactly one succeeds.
- Prices and amounts are never taken from the client.
- A duplicate payment webhook credits the wallet once.
- A user can only see their own documents, orders and stamps; other users' IDs return 404.
- A stamp cannot cover the signature area of the page.
- The QR in the downloaded PDF decodes to a verification page whose SHA-256 matches that file.
- Suspending an account ends its access at once, including access tokens already issued.

## Technology stack

| Concern | Choice | Version |
|---|---|---|
| Language | Go | 1.22 |
| HTTP router | chi | v5.0 |
| Database | PostgreSQL, raw SQL through pgx (no ORM) | 16 / pgx v5.5 |
| Cache, OTP, rate limits, token revocation | Redis via go-redis | 7 / v9.5 |
| Object storage | S3-compatible (MinIO locally) via minio-go | v7.0 |
| Auth | golang-jwt (HS256), bcrypt | v5.2 |
| PDF | pdfcpu (page count, image overlay) | v0.8.0 |
| QR | skip2/go-qrcode | — |
| Migrations | Plain SQL files applied on startup | — |
| API docs | Hand-written OpenAPI 3.0.3 + bundled Swagger UI at `/docs` | — |
| Testing | Go `testing`; Python end-to-end suites (requests, PyMuPDF, OpenCV QR decoder) | — |
| CI | GitHub Actions with Postgres and Redis service containers | — |
| Containers | Docker multi-stage build, Docker Compose | — |

Exact versions are pinned in `go.mod`.

## Architecture

A modular monolith: one binary, with modules that own their tables and call each other through Go interfaces and
explicit arguments, never through each other's tables.

```mermaid
flowchart LR
    app[Flutter app] -->|REST /api/v1| api
    scanner[Phone camera] -->|GET /v/code| api
    psp[Payment provider] -->|signed webhook| api

    subgraph api[meteraiku-api]
        auth --> notification
        identity
        wallet
        payment --> wallet
        payment --> notification
        document
        stamping --> auth
        stamping --> wallet
        stamping --> document
        stamping --> notification
    end

    api --> pg[(PostgreSQL)]
    api --> redis[(Redis)]
    api --> s3[(S3 / MinIO)]
    stamping -.->|StampingProvider| prov[Stamping provider]
    identity -.->|IdentityVerifier| kyc[e-KYC provider]
    payment -.->|PaymentProcessor| psp
```

Key decisions:

- **Two files per module.** `handler.go` decodes and validates input and maps errors; `repository.go` holds the SQL and
  transaction boundaries. Small modules do not need a separate service layer.
- **Cross-module work in one transaction.** "Lock the document, reserve one credit and insert the stamping request"
  runs in a single `pgx.Tx`; the wallet module exposes functions that take the caller's transaction.
- **Vendors behind interfaces.** Storage, payment, identity and stamping live in `internal/providers` with mock
  implementations, so a real vendor replaces a mock without touching business rules.
- **Routes in one place.** `cmd/api/router.go` builds the whole router, so a unit test can walk it and compare every
  route with the OpenAPI spec.
- **One error shape.** Every failure is written by `apierror.Write` with a stable code, an Indonesian message for
  users and the request's correlation ID. Unknown errors are logged and returned as a generic 500.

## Project structure

```
cmd/api/              entrypoint: config, wiring, routes, graceful shutdown
internal/
  apierror/           error envelope + error codes
  config/             env config + safety validation
  db/                 Postgres pool, Redis client, SQL migrator
  middleware/         correlation ID, JWT auth, local CORS
  modules/
    auth/             register, login, OTP, sessions, PIN, attempt limiter
    identity/         KTP + selfie verification
    wallet/           balance, reserve/finalize/release, history
    payment/          orders, pay, webhook, dev simulation
    document/         upload, list, detail, download
    stamping/         position, stamp, status, public code, public verify
    notification/     list, mark-all-read
  providers/          storage, PDF, stamping, payment, identity (interfaces + mocks)
  revocation/         access-token revocation list (Redis)
  webui/              OpenAPI spec, Swagger UI, public verification page (embedded)
migrations/           SQL migrations (applied automatically)
scripts/              run-e2e.sh (all suites, same as CI)
tests/                end-to-end suites (Python)
docs/                 tutorial.html, screenshots, interview notes (Bahasa Indonesia)
```

## Database design

```mermaid
erDiagram
    users ||--o| wallets : has
    users ||--o{ identity_verifications : submits
    users ||--o{ sessions : has
    users ||--o{ orders : places
    users ||--o{ documents : owns
    users ||--o{ notifications : receives
    wallets ||--o{ wallet_transactions : records
    documents ||--o{ stamp_positions : has
    documents ||--o{ stamping_requests : has
    stamp_positions ||--o{ stamping_requests : used_by

    users {
        uuid id PK
        varchar phone_number UK
        text password_hash
        text pin_hash
        user_status status
    }
    wallets {
        uuid id PK
        uuid user_id FK,UK
        int balance "CHECK >= 0"
        int reserved_balance "CHECK >= 0"
    }
    wallet_transactions {
        uuid id PK
        uuid wallet_id FK
        wallet_tx_type type "purchase|reserve|finalize|release"
        int amount
        uuid reference_id
    }
    orders {
        uuid id PK
        uuid user_id FK
        int quantity
        int total_amount
        order_status status "created|pending|success|failed|expired"
        text provider_reference_id UK
        text idempotency_key UK
        timestamptz expires_at
    }
    documents {
        uuid id PK
        uuid user_id FK
        varchar file_name
        text file_url
        int page_count
        document_status status
        text stamped_file_url
        text stamped_sha256
    }
    stamp_positions {
        uuid id PK
        uuid document_id FK
        int page_number
        numeric x
        numeric y
        numeric width
        numeric height
        bool is_valid
    }
    stamping_requests {
        uuid id PK
        uuid document_id FK
        uuid stamp_position_id FK
        text idempotency_key UK
        stamping_status status
        text public_code UK
        text failure_reason
    }
    sessions {
        uuid id PK
        uuid user_id FK
        text refresh_token_hash UK
        timestamptz expires_at
        timestamptz revoked_at
    }
    identity_verifications {
        uuid id PK
        uuid user_id FK
        verification_status status
    }
    notifications {
        uuid id PK
        uuid user_id FK
        varchar type
        timestamptz read_at
    }
```

Design notes:

- **UUID primary keys** (`gen_random_uuid()`): IDs are not guessable and do not reveal volume.
- **Credits are integers with `CHECK (balance >= 0)` and `CHECK (reserved_balance >= 0)`.** Even a bug in application
  code cannot make a balance negative.
- **Every balance change is a row in `wallet_transactions`** (`purchase`, `reserve`, `finalize`, `release`), so the
  history explains the balance.
- **Unique keys carry business rules:** `orders.idempotency_key`, `stamping_requests.idempotency_key`,
  `stamping_requests.public_code`, `sessions.refresh_token_hash`.
- **Enums for statuses** (`user_status`, `order_status`, `document_status`, `stamping_status`, `verification_status`),
  so an invalid status cannot be stored.
- **Files live in object storage**; the database keeps the key and the SHA-256 of the stamped file.
- `audit_logs` exists in the schema but is not written yet.

## Getting started

### With Docker Compose (recommended)

```bash
docker compose up -d         # Postgres (host port 5433), Redis, MinIO
go mod tidy                  # first time only: downloads modules, fills go.sum
go run ./cmd/api             # applies migrations, creates the local admin, listens on :8080
curl http://localhost:8080/healthz
```

- API: <http://localhost:8080/api/v1>
- Swagger UI: <http://localhost:8080/docs>
- Local admin: `080000000000` / `admin12345` (override with `ADMIN_PHONE` / `ADMIN_PASSWORD`)

Everything in containers, API included:

```bash
docker compose --profile app up -d --build
```

Manual identity review instead of automatic approval:

```bash
IDENTITY_AUTO_APPROVE=false go run ./cmd/api
```

To scan the QR from a phone, start the API with your laptop's LAN address:
`PUBLIC_BASE_URL=http://192.168.x.x:8080`.

Step-by-step guide in Bahasa Indonesia: [docs/panduan-menjalankan.md](docs/panduan-menjalankan.md).

### Production build

```bash
make build                         # static binary in bin/api
docker build -t meteraiku-api .    # minimal image, non-root user
```

Outside `ENVIRONMENT=local` the API refuses to start with development secrets, never returns OTP codes, disables the
payment simulator and CORS, and requires an admin password of at least 12 characters.

## Environment variables

| Variable | Default | Notes |
|---|---|---|
| `ENVIRONMENT` | `local` | Outside `local`: OTP never returned to clients, dev payment simulation disabled, CORS off, strong `JWT_SECRET` and `PAYMENT_WEBHOOK_SECRET` required |
| `PORT` | `8080` | |
| `DATABASE_URL` | `postgres://postgres:postgres@localhost:5433/meteraiku?sslmode=disable` | Compose maps Postgres to host port 5433 |
| `REDIS_URL` | `localhost:6379` | |
| `JWT_SECRET` | dev value | ≥ 32 chars outside `local` |
| `STORAGE_ENDPOINT` / `STORAGE_ACCESS_KEY` / `STORAGE_SECRET_KEY` / `STORAGE_USE_SSL` | MinIO defaults | |
| `PUBLIC_BASE_URL` | `http://localhost:8080` | Embedded in QR codes; use your LAN IP to scan from a phone |
| `PAYMENT_WEBHOOK_SECRET` | dev value | HMAC key for webhooks |
| `MIGRATIONS_DIR` | `migrations` | Empty disables auto-migration |
| `STAMPING_PROVIDER` | `mock` | `mock-fail` makes every stamping fail (local only) |
| `IDENTITY_AUTO_APPROVE` | `true` | `false` sends every identity submission to the admin review queue |
| `ADMIN_PHONE` / `ADMIN_PASSWORD` | `080000000000` / `admin12345` in `local` | Seeded admin account; password ≥ 12 chars required outside `local` |

## API documentation

The full contract is [`internal/webui/openapi.yaml`](internal/webui/openapi.yaml), served with Swagger UI at `/docs`.
A unit test fails if a route is missing from it.

<p align="center"><img src="docs/screenshots/swagger.jpg" width="760" alt="Swagger UI"></p>

Base path `/api/v1`.

### Public

| Method | Path | Description |
|---|---|---|
| GET | `/healthz` | Liveness + database ping |
| GET | `/v/{code}` | Verification web page opened by the QR code |
| POST | `/auth/register` | `{phone_number, password}` → sends OTP |
| POST | `/auth/otp/send` | Resend OTP (30 s cooldown) |
| POST | `/auth/otp/verify` | `{phone_number, otp_code}` → status `pending_verification` |
| POST | `/auth/login` | → `{access_token, refresh_token, expires_in}`; 423 after 5 failures |
| POST | `/auth/refresh` | `{refresh_token}` → new pair (old one revoked) |
| POST | `/auth/password/forgot` | Always 200 (no account enumeration) |
| POST | `/auth/password/reset` | `{phone_number, otp_code, new_password}`; revokes all sessions |
| GET | `/verify/{code}` | Public stamp record: time, page, masked file name, SHA-256. Rate limited |
| POST | `/webhooks/payment-callback` | Payment provider callback, `X-Signature: hex(HMAC-SHA256(body))` |

### Authenticated (`Authorization: Bearer <access_token>`)

| Method | Path | Description |
|---|---|---|
| GET | `/me` | Profile: status, `pin_set` |
| POST | `/auth/pin/setup` | 6-digit PIN; identity must be verified |
| POST | `/auth/logout` | `{refresh_token}` revokes that session (empty body: all sessions) |
| POST | `/identity/verify` | multipart `ktp_image`, `selfie_image` |
| GET | `/identity/status` | Current account status |
| GET | `/wallet/balance` | `{balance, reserved_balance, unit: "e-meterai"}` |
| GET | `/wallet/history` | Purchases, uses, refunds |
| POST | `/orders` | `{quantity}` + `Idempotency-Key` header |
| POST | `/orders/{id}/pay` | `{payment_method: virtual_account\|qris\|ewallet}` |
| GET | `/orders/{id}/status` | Polling; expires lazily after 1 h |
| POST | `/orders/{id}/dev-simulate-payment` | **`ENVIRONMENT=local` only** — stands in for the provider |
| POST | `/documents` | multipart `file` (PDF ≤ 10 MB, ≤ 200 pages) |
| GET | `/documents?status=` | List own documents |
| GET | `/documents/{id}` | Detail, incl. `public_code` once stamped |
| GET | `/documents/{id}/file?variant=stamped\|original` | Stream PDF |
| GET | `/documents/{id}/preview` | Short-lived signed URL (10 min) |
| POST | `/documents/{id}/stamp-position` | `{page_number, x, y, width, height}` normalized 0..1, top-left origin |
| POST | `/documents/{id}/stamp` | `{stamp_position_id, pin}` + `Idempotency-Key` header |
| GET | `/documents/{id}/stamp-status` | Latest stamping result incl. `verify_url` |
| GET | `/notifications` | List + `meta.unread_count` |
| PATCH | `/notifications/read-all` | Mark all read |

### Admin (`role = admin`, otherwise 403)

List endpoints return `{"data": [...], "meta": {"total", "limit", "offset"}}` (`limit` ≤ 100, default 20).

| Method | Path | Description |
|---|---|---|
| GET | `/admin/stats` | Users, pending reviews, revenue, credits sold/outstanding, stamping success/failure |
| GET | `/admin/users?q=&status=` | Search by phone, filter by status; includes balance and document count |
| POST | `/admin/users/{id}/suspend` | Suspend, revoke all sessions and outstanding access tokens (admins cannot be suspended) |
| POST | `/admin/users/{id}/activate` | Restore to `verified` / `pending_verification` |
| GET | `/admin/identity-verifications?status=pending` | Review queue (`pending` = submitted + in_review) |
| GET | `/admin/identity-verifications/{id}/ktp\|selfie` | Stream the uploaded photo |
| POST | `/admin/identity-verifications/{id}/approve` | Approve; user can set a PIN |
| POST | `/admin/identity-verifications/{id}/reject` | `{reason}` 5–300 chars; user may resubmit |
| GET | `/admin/orders?status=` | All orders |
| GET | `/admin/stamps?status=` | All stamping requests with public codes |

The local admin account is created on start from `ADMIN_PHONE` / `ADMIN_PASSWORD` (defaults in `local`: `080000000000` / `admin12345`).

Every `/documents/{id}/…` and `/orders/{id}/…` route returns **404** for resources owned by another user, so their existence is not leaked.

Every `/documents/{id}/…` and `/orders/{id}/…` route returns **404** for resources owned by another user, so their
existence is not leaked.

### Response format

```json
{ "data": { "id": "…", "status": "completed" } }
```

```json
{ "data": [], "meta": { "total": 42, "limit": 20, "offset": 0 } }
```

```json
{
  "error": {
    "code": "INSUFFICIENT_BALANCE",
    "message": "Saldo e-Meterai Anda tidak cukup",
    "correlation_id": "0de601fc-611f-4e0c-8b18-a65325c3465b",
    "retryable": false
  }
}
```

| Status | Code | When |
|---|---|---|
| 400 | `VALIDATION_ERROR`, `IDEMPOTENCY_KEY_REQUIRED`, `OTP_INVALID`, `OTP_EXPIRED`, `PIN_INCORRECT` | Bad input, missing header, wrong OTP or PIN |
| 401 | `UNAUTHORIZED`, `SESSION_EXPIRED`, `INVALID_CREDENTIALS` | Missing, invalid, expired or revoked token; wrong login |
| 402 | `INSUFFICIENT_BALANCE` | Not enough stamp credits |
| 403 | `FORBIDDEN`, `IDENTITY_NOT_VERIFIED`, `PIN_NOT_SET`, `ACCOUNT_SUSPENDED` | Role or account state does not allow the action |
| 404 | `NOT_FOUND` | Missing resource, or one owned by someone else |
| 409 | `DOCUMENT_ALREADY_STAMPED`, `IDEMPOTENCY_KEY_REUSED`, `ORDER_NOT_PAYABLE`, `PHONE_ALREADY_REGISTERED`, `REVIEW_PENDING`, `ALREADY_VERIFIED`, `INVALID_STATE`, `CANNOT_SUSPEND_ADMIN` | Conflicts with the current state |
| 413 / 415 / 422 | `FILE_TOO_LARGE`, `UNSUPPORTED_FORMAT`, `CORRUPT_PDF`, `TOO_MANY_PAGES`, `POSITION_OVERLAPS_SIGNATURE` | Upload or position rejected |
| 423 | `ACCOUNT_LOCKED`, `PIN_LOCKED` | Too many failed attempts (15 minutes) |
| 429 | `OTP_RATE_LIMITED`, `OTP_MAX_ATTEMPTS`, `RATE_LIMITED` | Rate limit exceeded |
| 503 | `PROVIDER_UNAVAILABLE` | Stamping provider down; the credit is released |
| 500 | `INTERNAL_ERROR` | Unexpected error (details only in logs) |

### Example requests

```bash
BASE=http://localhost:8080/api/v1

# Register, verify OTP (returned as dev_otp_code in local mode), log in
OTP=$(curl -s -X POST $BASE/auth/register -H 'Content-Type: application/json' \
  -d '{"phone_number":"081234567890","password":"Rahasia123!"}' | jq -r .data.dev_otp_code)
curl -s -X POST $BASE/auth/otp/verify -H 'Content-Type: application/json' \
  -d "{\"phone_number\":\"081234567890\",\"otp_code\":\"$OTP\"}"
TOKEN=$(curl -s -X POST $BASE/auth/login -H 'Content-Type: application/json' \
  -d '{"phone_number":"081234567890","password":"Rahasia123!"}' | jq -r .data.access_token)
AUTH="Authorization: Bearer $TOKEN"

# Identity (auto-approved in local mode) and PIN
curl -s -X POST $BASE/identity/verify -H "$AUTH" -F ktp_image=@ktp.jpg -F selfie_image=@selfie.jpg
curl -s -X POST $BASE/auth/pin/setup -H "$AUTH" -H 'Content-Type: application/json' -d '{"pin":"482916"}'

# Buy 5 credits and simulate the payment
ORDER=$(curl -s -X POST $BASE/orders -H "$AUTH" -H "Idempotency-Key: $(uuidgen)" \
  -H 'Content-Type: application/json' -d '{"quantity":5}' | jq -r .data.id)
curl -s -X POST $BASE/orders/$ORDER/pay -H "$AUTH" -H 'Content-Type: application/json' -d '{"payment_method":"qris"}'
curl -s -X POST $BASE/orders/$ORDER/dev-simulate-payment -H "$AUTH" -H 'Content-Type: application/json' -d '{"result":"success"}'

# Upload, position, stamp, download
DOC=$(curl -s -X POST $BASE/documents -H "$AUTH" -F file=@kontrak.pdf | jq -r .data.id)
POS=$(curl -s -X POST $BASE/documents/$DOC/stamp-position -H "$AUTH" -H 'Content-Type: application/json' \
  -d '{"page_number":1,"x":0.08,"y":0.55,"width":0.22,"height":0.19}' | jq -r .data.stamp_position_id)
curl -s -X POST $BASE/documents/$DOC/stamp -H "$AUTH" -H "Idempotency-Key: $(uuidgen)" \
  -H 'Content-Type: application/json' -d "{\"stamp_position_id\":\"$POS\",\"pin\":\"482916\"}" | jq .data
curl -s "$BASE/documents/$DOC/file?variant=stamped" -H "$AUTH" -o kontrak-bermeterai.pdf
```

## Authentication flow

```mermaid
sequenceDiagram
    participant A as App
    participant API
    participant R as Redis
    participant DB as Postgres
    A->>API: POST /auth/register
    API->>DB: insert user + wallet (1 tx)
    API->>R: OTP (TTL 5 min)
    A->>API: POST /auth/otp/verify
    API->>R: check + delete (single use)
    A->>API: POST /auth/login
    API->>DB: insert session(sha256(refresh))
    API-->>A: access (15 min) + refresh (30 d)
    Note over A,API: on 401 the app calls /auth/refresh once;<br/>the old refresh token is revoked in the same tx
```

- The **access token** is a JWT (HS256, `typ=access`, 15 minutes). The algorithm is pinned; `alg: none` and refresh
  tokens are rejected.
- The **refresh token** is random and opaque. Only its SHA-256 is stored, and every refresh rotates it in the same
  transaction that revokes the old one.
- Login and PIN lock for 15 minutes after 5 failures; the error for an unknown phone and a wrong password is the same.
- **Suspension** deletes the user's sessions and writes `revoked:user:{id}` to Redis with a TTL longer than the access
  token's lifetime. The auth middleware rejects tokens issued before that moment. Activation removes the key.
- Password reset revokes every session.

## Purchase and payment flow

```mermaid
stateDiagram-v2
  [*] --> created: POST /orders
  created --> pending: POST /orders/{id}/pay
  pending --> success: signed webhook (credits added)
  pending --> failed: webhook
  created --> expired: 1 hour, checked on access
  pending --> expired: 1 hour, checked on access
  success --> [*]
```

```mermaid
sequenceDiagram
    participant A as App
    participant API
    participant P as Payment provider
    A->>API: POST /orders (Idempotency-Key)
    API-->>A: order (price computed server-side)
    A->>API: POST /orders/{id}/pay
    API->>P: create payment
    API-->>A: instruction, status pending
    P->>API: webhook (HMAC signed)
    API->>API: lock order FOR UPDATE; if not yet success → success + credit wallet (1 tx)
    A->>API: GET /orders/{id}/status (polling)
```

A second success webhook for the same order is a no-op; an already-paid order cannot be paid again.
A late success webhook after a `failed`/`expired` status is still honoured — the money did arrive.

- `POST /orders` requires `Idempotency-Key`; repeating it returns the same order. The price is computed by the server.
- The webhook is verified with `X-Signature = hex(HMAC-SHA256(body))`. The order row is locked `FOR UPDATE`; a second
  success webhook is a no-op, so credits are added exactly once.
- A late success after `failed` or `expired` is still honoured: the money did arrive.
- `POST /orders/{id}/dev-simulate-payment` exists only when `ENVIRONMENT=local`.

## Stamping flow

```mermaid
stateDiagram-v2
  [*] --> uploaded
  uploaded --> stamping_in_progress: lock + reserve 1 credit
  stamping_in_progress --> completed: provider ok → finalize credit
  stamping_in_progress --> failed: provider error → release credit
  failed --> stamping_in_progress: retry
  completed --> [*]
```

```mermaid
sequenceDiagram
    participant A as App
    participant API
    participant DB as Postgres
    participant S as Storage
    participant SP as Stamping provider
    A->>API: POST /documents/{id}/stamp (Idempotency-Key, PIN)
    API->>API: owner? key seen? identity verified? PIN ok? position valid?
    API->>S: download original
    API->>DB: lock document + reserve 1 credit + insert request (1 tx)
    API->>SP: stamp(page, position, public_code, verify_url)
    alt success
        API->>S: upload stamped PDF
        API->>DB: finalize credit + document completed + sha256 (1 tx)
    else failure
        API->>DB: release credit + mark failed (1 tx)
    end
    API-->>A: status, public_code, verify_url
```

Everything that can fail cheaply happens **before** the reservation, so a rejected request never touches the balance.
After the reservation, every failure path releases the credit, using a context detached from the client connection.

- Everything that can fail cheaply (ownership, idempotency key, identity, PIN, position) is checked **before** the
  reservation, so a rejected request never touches the balance.
- The document is locked with a conditional `UPDATE … WHERE status NOT IN ('stamping_in_progress','completed')`;
  concurrent requests that lose get `409 DOCUMENT_ALREADY_STAMPED`.
- After the reservation, every failure path releases the credit using a context detached from the client connection,
  so a closed browser tab cannot leave a credit stuck in `reserved`.
- Repeating an `Idempotency-Key` returns the stored result; reusing it for another document is `409 IDEMPOTENCY_KEY_REUSED`.

## Public verification

Scanning the QR opens `{PUBLIC_BASE_URL}/v/{code}`. The page calls `GET /api/v1/verify/{code}` and shows the stamping
time, page, masked file name and the SHA-256 of the stamped file. Anyone holding the PDF can hash it and compare.

- Codes are `MKU-XXXX-XXXX-XXXX`: random characters from an alphabet without look-alikes (no 0/O, 1/I/L).
- Unknown, malformed and failed codes all return the same 404, and the endpoint is rate limited.

## Admin

<p align="center"><img src="docs/screenshots/admin-dasbor.jpg" width="760" alt="Dasbor admin"></p>

- The role is stored in `users.role` and checked on **every** admin request (`RequireAdmin` → 403), so revoking it takes
  effect immediately.
- Identity photos are streamed through the API with the admin's token, never exposed as public URLs.
- List endpoints cap `limit` at 100 and reject unknown status filters with 400.
- Admins cannot be suspended, so the system cannot lose its last admin by accident.

The admin UI is in [meteraiku-web](https://github.com/aulansah/meteraiku-web).

## Testing

```bash
go test ./...          # unit tests, no external services
make e2e-deps          # requests, pymupdf, opencv, openapi-spec-validator
make e2e-all           # builds, then runs every end-to-end suite against fresh API processes (same as CI)
```

| Layer | Location | What is covered |
|---|---|---|
| Unit | `cmd/api` | Every chi route appears in `openapi.yaml` |
| Unit | `internal/middleware` | JWT: expiry, wrong type, `alg: none`, revoked tokens, tokens issued after revocation |
| Unit | `internal/modules/stamping` | Public code format, masked file names |
| Unit | `internal/providers` | Stamping a real PDF, page validation, payment webhook signature |
| End-to-end | `tests/e2e.py` (98 checks) | Full user journey against the real API, Postgres, Redis and S3 |
| End-to-end | `tests/e2e_admin.py` (45 checks) | Roles, review queue, reject → resubmit → approve, stats, suspension |
| End-to-end | `tests/e2e_failure.py` (11 checks) | Provider failure releases the credit; the document can be stamped again |
| Browser | `meteraiku-web/tests/e2e_web.py` | User and admin journeys in Chromium (Playwright) |

Checks worth reading first:

- **Four concurrent stamping requests** on one document: exactly one succeeds, one credit is used.
- **QR decoded from the rendered PDF** (OpenCV) and its SHA-256 compared with the verification record.
- **Duplicate and forged webhooks**: credits added once; a bad signature is rejected.
- **Cross-user isolation** on every document and order route.
- **Suspension**: an access token issued before suspension is rejected on the very next request.

## CI

GitHub Actions (`.github/workflows/ci.yml`) on every push and pull request to `master`, `qa` and `dev`:

1. **build** — `gofmt`, `go vet`, `go test -race`, `go build`
2. **openapi** — `openapi-spec-validator internal/webui/openapi.yaml`
3. **e2e** — Postgres 16 and Redis 7 service containers plus an S3-compatible server, then `scripts/run-e2e.sh` runs the
   happy-path, admin and failure suites

## Git workflow

- `master` — releases, tagged (`v0.1.0` core API, `v0.2.0` admin, Swagger and CI). `qa` — testing. `dev` — integration.
- One `feature/<name>` branch per feature, created from `dev` and merged back with `--no-ff`:
  `feature/authentication`, `feature/identity-verification`, `feature/wallet`, `feature/payment`,
  `feature/document-management`, `feature/stamping`, `feature/qr-verification`, `feature/admin`,
  `feature/swagger-docs`, `feature/session-revocation`, `feature/ci`, …
- Promotion `dev → qa → master`, then an annotated tag `vX.Y.Z`.
- Commits follow [Conventional Commits](https://www.conventionalcommits.org):

```
feat(stamping): reserve credit and lock document in one transaction
feat(auth): revoke outstanding access tokens when an account is suspended
fix(payment): credit the wallet once for duplicate webhooks
test(e2e): assert suspended user's access token is rejected immediately
docs: document master, qa and dev branch flow
```

Interview notes per module (Bahasa Indonesia): [docs/interview](docs/interview).

## Known limitations

Deliberate scope cuts, and what a next iteration would add:

- **Mock providers.** Stamping embeds a MeteraiKu QR mark (not an official e-Meterai); payment instructions are fake
  (webhook verification is real); identity is auto-approved or reviewed by an admin; OTP is returned in `local` instead
  of being sent by SMS.
- **Asynchronous stamping providers** are handled only up to `processing`; there is no result webhook yet.
- **Expired orders are detected lazily** when accessed. A background worker would expire them on time.
- **The signature zone is a fixed bottom-right area.** Detecting real signature fields would be more precise.
- **The public verification rate limit is in memory** per process; behind several instances it should move to Redis.
- **`audit_logs` is not written yet**, and admin actions have no audit trail.
- **One admin role.** Separate reviewer and super-admin roles, plus 2FA for admins, would be next.
