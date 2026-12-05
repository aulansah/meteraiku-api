# MeteraiKu API

Backend for **MeteraiKu**, a mobile app for stamping PDF documents with a verifiable proof-of-stamping mark.
Users register, verify their identity, buy stamp credits, upload a PDF, choose a page and position, confirm with a PIN,
and download the stamped PDF. Each stamped document carries a QR code that anyone can scan to verify the record.

> **Status:** MVP with mock providers. The stamp embedded today is a MeteraiKu proof-of-stamping mark with a QR code —
> **not** an official Indonesian e-Meterai. Issuing official e-Meterai requires a partnership with a PERURI-licensed
> distributor, which is not in place. See [Mock providers](#mock-providers-and-limitations).

Companion clients: [meteraiku-app](https://github.com/aulansah/meteraiku-app) (Flutter) and
[meteraiku-web](https://github.com/aulansah/meteraiku-web) (Vue 3 — user web app and admin panel).

**Interactive API docs:** run the server and open <http://localhost:8080/docs> (Swagger UI, served by the binary itself;
raw spec at `/openapi.yaml`).

## Contents

- [Features](#features)
- [Tech stack](#tech-stack)
- [Architecture](#architecture)
- [Project structure](#project-structure)
- [Database (ERD)](#database-erd)
- [API reference](#api-reference)
- [Key flows](#key-flows)
- [Configuration](#configuration)
- [Running locally](#running-locally)
- [Testing](#testing)
- [Mock providers and limitations](#mock-providers-and-limitations)
- [CI](#ci)
- [Git workflow](#git-workflow)

## Features

- **Auth:** phone + password registration, OTP verification (Redis, single-use, 3 attempts), JWT access tokens (15 min),
  rotating single-use refresh tokens stored as SHA-256 hashes, logout, password reset via OTP,
  login lockout after 5 failures.
- **Identity verification:** KTP + selfie upload (JPEG/PNG checked by content, 5 MB) to private object storage, pluggable e-KYC provider,
  or **manual review by an admin** (`IDENTITY_AUTO_APPROVE=false`) with a rejection reason shown to the user.
- **Wallet:** server-authoritative stamp credit balance with **reserve → finalize / release** so a failed stamping never loses credit.
- **Payments:** idempotent order creation, server-side pricing, HMAC-SHA256 signed webhooks, duplicate-webhook safe crediting, lazy order expiry.
- **Documents:** PDF upload validated by content (magic bytes + page count via pdfcpu), 10 MB / 200-page limits, owner-only access, streamed download.
- **Stamping:** page + normalized position, signature-zone guard, PIN with lockout, `Idempotency-Key` required,
  an atomic conditional update that lets only one concurrent request lock the document, stamped PDF stored with its SHA-256 fingerprint.
- **Public verification:** `GET /v/{code}` page and `GET /api/v1/verify/{code}` JSON — minimal data, rate limited, unguessable 60-bit codes.
- **Notifications:** payment, stamping and identity-review events, unread count, mark-all-read.
- **Admin:** role stored in the database and re-checked on every request; dashboard stats, identity review (photos streamed
  through the API, never public URLs), user search, **suspend / activate** (suspension revokes refresh tokens *and* any
  access token still in flight via a Redis revocation list), paginated orders and stamping history.
- **API docs:** OpenAPI 3.0.3 spec embedded with `go:embed`, Swagger UI bundled (no CDN), and a unit test that walks the chi
  router and fails if any route is missing from the spec.
- **Ops:** auto SQL migrations on start, correlation IDs, structured error envelope, `/healthz`, graceful shutdown, config validation outside `local`.

## Tech stack

| Concern | Choice |
|---|---|
| Language | Go 1.22+ |
| HTTP router | [chi v5](https://github.com/go-chi/chi) |
| Database | PostgreSQL 16 via [pgx v5](https://github.com/jackc/pgx) (raw SQL, no ORM) |
| Cache / short-lived state | Redis 7 via go-redis v9 (OTP, attempt limits) |
| Object storage | S3-compatible (MinIO locally) via minio-go v7 |
| Auth | golang-jwt v5 (HS256), bcrypt |
| PDF | [pdfcpu](https://github.com/pdfcpu/pdfcpu) (page count, image watermark) |
| QR | skip2/go-qrcode |
| Tests | Go `testing` + Python end-to-end suite (requests, PyMuPDF, OpenCV QR decoder) |
| Containers | Docker, Docker Compose |

## Architecture

A **modular monolith**: one deployable binary, with domain modules that own their tables and talk to each other
through Go interfaces and explicit function arguments — never through each other's tables.
Cross-module consistency (e.g. "reserve credit **and** create the stamping request") is done in a single
database transaction by passing a callback that runs inside the caller's `pgx.Tx`.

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

Each module has a `handler.go` (HTTP: decode, validate, map errors) and a `repository.go` (SQL and transactions).
External vendors sit behind interfaces in `internal/providers`, so a real vendor can replace a mock without touching business logic.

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
  webui/              embedded public verification page
migrations/           SQL migrations (applied automatically)
tests/                end-to-end suites (Python)
docs/interview/       interview preparation per module (Bahasa Indonesia)
```

## Database (ERD)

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

`audit_logs` exists in the schema but is not written yet (see [CHECKLIST.md](CHECKLIST.md)).

## API reference

Base path: `/api/v1`. Successful responses: `{"data": ...}`. Errors:

```json
{ "error": { "code": "INSUFFICIENT_BALANCE", "message": "Saldo e-Meterai Anda tidak cukup",
             "correlation_id": "…", "retryable": false } }
```

User-facing messages are in Bahasa Indonesia; codes are stable for clients.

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

## Key flows

### Registration and session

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

### Purchase and payment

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

### Stamping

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

### Public verification

Scanning the QR opens `{PUBLIC_BASE_URL}/v/{code}`. The page calls `GET /api/v1/verify/{code}` and shows the stamping
time, page, masked file name and SHA-256 of the stamped file. Anyone holding the PDF can hash it and compare.
Unknown, malformed and failed codes all return the same 404.

## Configuration

All settings come from environment variables; defaults match `docker-compose.yml`. See [.env.example](.env.example).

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

## Running locally

Requirements: Go 1.22+, Docker.

```bash
docker compose up -d        # Postgres (host :5433), Redis, MinIO
go mod tidy                 # first run only
go run ./cmd/api            # migrations run automatically
curl localhost:8080/healthz # → ok
```

Everything in containers:

```bash
docker compose --profile app up -d --build
```

Panduan langkah demi langkah dalam Bahasa Indonesia: [docs/panduan-menjalankan.md](docs/panduan-menjalankan.md).

## Testing

```bash
go test ./...                                   # unit tests (incl. route ↔ OpenAPI coverage, JWT + revocation)
STAMP_TEST_PDF=sample.pdf go test ./internal/providers/   # stamps a real PDF

make e2e-deps                                   # requests, pymupdf, opencv, openapi-spec-validator
python tests/e2e.py                             # against a running API in local mode
make e2e-all                                    # builds, then runs every suite against fresh API processes (same as CI)
```

`tests/e2e.py` runs 98 checks end to end: registration and OTP, sessions and refresh rotation, identity and PIN,
document validation, signature-zone guard, insufficient balance, idempotent orders, signed and duplicate webhooks,
stamping with idempotency, **decoding the QR from the rendered stamped PDF**, verification and SHA-256 match,
four concurrent stamping requests (exactly one wins), cross-user isolation on every route, notifications,
history consistency, PIN and login lockouts, logout and password reset.

`tests/e2e_admin.py` (45 checks, `IDENTITY_AUTO_APPROVE=false`) covers role checks, upload validation, the review queue,
reject → resubmit → approve, notifications, stats, pagination limits, and suspension: the user's existing access token is
rejected immediately, refresh fails, login returns `ACCOUNT_SUSPENDED`, and activation restores access.

`tests/e2e_failure.py` covers provider failure: credit is released, the document can be stamped again.

The browser flow (user + admin, Playwright) lives in `meteraiku-web/tests/e2e_web.py`.

## Mock providers and limitations

| Area | Now | Needed for production |
|---|---|---|
| Stamping | `MockStampingProvider` embeds a MeteraiKu QR mark. **Not an official e-Meterai** | PERURI-licensed distributor integration |
| Payment | Fake instructions; real HMAC webhook verification | Payment gateway |
| Identity | Auto-approve, or manual admin review | e-KYC provider (Dukcapil-backed) |
| OTP delivery | Returned in response (`local`) or logged | SMS gateway |

Other known gaps: asynchronous stamping providers are handled only up to `processing` (no result webhook yet);
the signature zone is a fixed bottom-right area; the public verification rate limit is in memory per process;
`audit_logs` is not written yet. Full list in [CHECKLIST.md](CHECKLIST.md).

## CI

GitHub Actions (`.github/workflows/ci.yml`) on every push and PR to `master`, `qa` and `dev`:

1. **build** — `gofmt` check, `go vet`, `go test -race`, `go build`
2. **openapi** — `openapi-spec-validator internal/webui/openapi.yaml`
3. **e2e** — Postgres 16 and Redis 7 service containers plus an S3-compatible server (moto), then
   `scripts/run-e2e.sh` runs the happy-path, admin and failure suites against freshly started API processes

## Git workflow

- `master` — releases, tagged (`v0.1.0` core API, `v0.2.0` admin + Swagger + CI); `qa` — testing; `dev` — integration.
- One feature per `feature/<name>` branch from `dev`, merged back with `--no-ff`.
- Promotion: `dev` → `qa` → `master`, then an annotated tag `vX.Y.Z`.
- Commits follow [Conventional Commits](https://www.conventionalcommits.org/) (`feat(stamping): …`, `fix(payment): …`, `docs: …`).

Interview notes per module (Bahasa Indonesia): [docs/interview](docs/interview).
