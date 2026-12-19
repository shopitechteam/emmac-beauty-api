# Emmac Beauty API

Go REST API for the Emmac beauty and cosmetics store in Kenya. It uses Gin, MongoDB, JWT, optional Redis, Cloudflare R2 for images, and Safaricom Daraja for M-Pesa Express. Routes are under `/api/v1` and return `{ "success": true, "data": ... }` on success.

## Layout

| Path | Purpose |
| --- | --- |
| `cmd/api` | HTTP server and startup stock reconciliation |
| `cmd/payments` | Scheduled M-Pesa payment reconciliation |
| `cmd/seed` | Initial admin account |
| `cmd/migrate` | Legacy product media migration |
| `internal/api` | Router assembly, middleware, and cross-feature integration tests |
| `internal/api/auth` | Accounts, JWT middleware, and auth tests |
| `internal/api/catalog` | Products, categories, brands, and catalogue rules |
| `internal/api/cart` | Cart operations and delivery quotes |
| `internal/api/orders` | Checkout, order status, M-Pesa callbacks, and payment tests |
| `internal/api/uploads` | Admin image upload signing and its tests |
| `internal/api/httpx` | Shared HTTP response and pagination helpers |
| `internal/service` | Daraja client, inventory, authentication, delivery, and storage rules |
| `internal/repository` | MongoDB connection, indexes, and persistence helpers |
| `internal/config` | Environment configuration |

## Local setup

Use Go 1.27.3 and MongoDB. Copy `.env.example` to `.env` and set `JWT_SECRET`, `MONGODB_URI`, and `DATABASE_NAME`. Redis is optional for local development; rate limiting across multiple API instances requires Redis. R2 credentials are needed only for image uploads.

```sh
go run ./cmd/api
```

The default address is `0.0.0.0:4000`. `GET /api/v1/health` checks liveness; `GET /api/v1/health/ready` reports MongoDB and Redis status.

To create the first admin, set `ADMIN_EMAIL` and `ADMIN_PASSWORD`, then run:

```sh
go run ./cmd/seed admin
```

If MongoDB has old products whose media is stored on the product rather than its variants, run `go run ./cmd/migrate variant-media` once. The migration can be rerun safely.

## First storefront API

| Route group | Operations |
| --- | --- |
| `/auth` | Register, login, refresh, logout, account profile, admin login |
| `/products`, `/categories`, `/brands` | Public catalogue and basic image URLs |
| `/reviews/product/:productId`, `/reviews/product/:productId/stats` | Published reviews, filters, sorting, and rating summary |
| `/reviews`, `/reviews/:id/like`, `/reviews/:id/dislike` | Authenticated review submission and helpful votes |
| `/uploads/reviews/sign` | Authenticated presigned upload for up to four review photos |
| `/cart`, `/delivery-options` | Guest and account carts, delivery quotes |
| `/orders` | Checkout, order history, cancellation, payment verification |
| `/admin/products`, `/admin/categories`, `/admin/brands` | Catalogue management |
| `/admin/orders` | Order management and payment review |
| `/admin/reviews` | Review moderation queue and status changes |
| `/admin/uploads/sign` | Presigned R2 image uploads |

Review lists accept `page`, `limit`, `sort` (`recent`, `oldest`, `helpful`, `rating_high`, `rating_low`), `rating` (1–5), `verifiedOnly`, and `withPhotos`. `GET /reviews/product/:productId/eligibility` reports whether the signed-in shopper can submit a review. Paid or fulfilled purchases publish immediately; other submissions enter the admin queue. Staff can list pending reviews with `GET /admin/reviews?status=pending` and approve or reject one with `PATCH /admin/reviews/:id/status` using `{"status":"published"}` or `{"status":"rejected"}`. Published reviews update the product's average rating and review count.

The frontend must send `Authorization: Bearer <access token>` and a unique `Idempotency-Key` header on `POST /api/v1/orders`. Keep the same key when retrying the *same* checkout. The key must be 8–128 characters from letters, numbers, `.`, `_`, `:`, and `-`. A repeated key returns the original order without sending another STK prompt or reserving stock again. Generate a new key for a new checkout.

Checkout takes `deliveryOptionId`, `address`, `paymentMethod` (`cod` or `mpesa`), and `mpesaPhone` for M-Pesa. The API normalizes Kenyan phone numbers and stores amounts in whole KES. The response includes the order and a payment acknowledgement. An accepted STK prompt leaves payment `pending`; it does **not** mean the buyer has paid. Show the order status and use the payment verification endpoint to refresh it.

## M-Pesa setup

Set `MPESA_ENV`, `MPESA_CONSUMER_KEY`, `MPESA_CONSUMER_SECRET`, `MPESA_SHORTCODE`, `MPESA_PASSKEY`, `MPESA_TRANSACTION_TYPE`, `MPESA_PARTY_B`, and a random `MPESA_CALLBACK_TOKEN` of at least 32 characters. Set `MPESA_CALLBACK_BASE_URL` to the public HTTPS origin of this API, without a trailing slash. Until the callback URL is set, M-Pesa checkout answers `503`; cash on delivery still works.

For local callback testing, forward port 4000 with ngrok and set `MPESA_CALLBACK_BASE_URL` to the ngrok HTTPS origin. The API sends Daraja a callback URL of `MPESA_CALLBACK_BASE_URL/api/v1/payments/stk/<MPESA_CALLBACK_TOKEN>`. Restart the API after changing `.env`. The callback route does not require a buyer token or API key. Leave `MPESA_CALLBACK_IP_ALLOWLIST` empty with ngrok.

The current local `.env` uses the Emmac merchant credentials copied from the Shopi repository and `MPESA_ENV=production`. Once a callback URL is set, a real checkout can send a live prompt and collect money. Use a mock or separately issued sandbox credentials for tests that must not charge anyone. Credentials and the callback token stay in ignored `.env`, never in source control.

Run payment reconciliation every minute from a scheduler:

```sh
go run ./cmd/payments
```

This queries pending STK requests when a callback is delayed or missed. `POST /api/v1/orders/:reference/payment/verify` lets the order owner query one pending payment, with rate limiting. A successful callback checks the amount, phone, and receipt before confirming payment. A mismatch or an uncertain push goes to `needs_review`; staff can resolve it through `POST /api/v1/admin/orders/:id/payment/resolve` after checking the merchant transaction record. A failed payment cancels the order and restores stock. Paid M-Pesa orders cannot be cancelled through the API until a refund workflow is added.

## Tests

```sh
go test ./...
go vet ./...
```

Integration tests use a disposable MongoDB database and a local Daraja mock. Set `INTEGRATION_MONGO_URI` to a disposable MongoDB instance to run them:

```sh
INTEGRATION_MONGO_URI=mongodb://127.0.0.1:27017 go test ./... -count=1
```
