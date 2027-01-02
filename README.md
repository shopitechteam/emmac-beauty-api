# Emmac Beauty API

Go REST API for the Emmac beauty and cosmetics store in Kenya. It uses Gin, MongoDB, JWT, optional Redis, Cloudflare R2 for images, and Safaricom Daraja for M-Pesa Express. Routes are under `/api/v1` and return `{ "success": true, "data": ... }` on success.

## Layout

| Path | Purpose |
| --- | --- |
| `cmd/api` | HTTP server; finishes interrupted stock and payment steps every 30 seconds |
| `cmd/payments` | One M-Pesa payment reconciliation round, on demand |
| `cmd/seed` | Initial admin account |
| `cmd/migrate` | One-off data migrations (`variant-media`, `inventory-ledger`) |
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

Use Go 1.27.3 and MongoDB as a replica set or sharded cluster (Atlas always is one): stock changes are written in transactions, and the API refuses to start on a standalone server. Copy `.env.example` to `.env` and set `JWT_SECRET`, `MONGODB_URI`, and `DATABASE_NAME`. Redis is optional for local development; rate limiting across multiple API instances requires Redis. R2 credentials are needed only for image uploads.

```sh
go run github.com/air-verse/air@v1.68.0
```

Air rebuilds and restarts the API when you save Go source or change `.env`, `go.mod`, or `go.sum`. Press Ctrl+C to stop it. To run the API without a watcher, use:

```sh
go run ./cmd/api
```

The default address is `0.0.0.0:4000`. `GET /api/v1/health` checks liveness; `GET /api/v1/health/ready` reports MongoDB and Redis status.

## Request limits and API access

The API limits requests by client IP and applies tighter limits to sign-in, account changes, checkout, and Skin Guide requests. Password sign-in also limits attempts against the same normalized email across IPs. Redis shares counters between instances. During an outage each API instance enforces bounded local counters, so requests are still limited. A throttled response returns `429` with `Retry-After`.

Behind a reverse proxy, set `TRUSTED_PROXY_CIDRS` to the addresses of proxies you control that sanitize `X-Forwarded-For`. Leave it empty for a directly exposed service. A Next.js storefront can forward a single client IP by setting `TRUSTED_CLIENT_IP_HEADER` to a header that its own edge proxy always overwrites. Without verified forwarding the API groups proxy traffic by its immediate peer.

`API_KEYS` is an optional shared gate for server clients. An API key does not replace user authentication. The storefront and the admin both call the API through their own Next.js server, which adds the key. Set a matching `EMMAC_API_KEY` in both deployments, and never expose it through a `NEXT_PUBLIC_` variable. Generate a key with `openssl rand -hex 32`. To rotate it, list the old and new keys together in `API_KEYS`, update the clients, then remove the old one. Health checks and M-Pesa callbacks keep their dedicated access rules.

To create the first admin, set `ADMIN_EMAIL` and `ADMIN_PASSWORD`, then run:

```sh
go run ./cmd/seed admin
```

If MongoDB has old products whose media is stored on the product rather than its variants, run `go run ./cmd/migrate variant-media` once. The migration can be rerun safely.

## Inventory

Each variant has three counts. Shoppers see only the first:

| Count | Field | Meaning |
| --- | --- | --- |
| Available | `stock` | What can still be bought |
| Reserved | `reserved` | Units in orders placed but not yet shipped |
| On hand | `onHand` (computed) | Available + reserved: what is on the shelf |

A cart holds no stock. Adding to the cart, or raising a quantity, is refused with `409 INSUFFICIENT_STOCK` and a message such as "Only 3 left in stock." when it would exceed what is available. Placing an order reserves stock for every line or for none. Cancelling the order, or a failed M-Pesa payment, releases it. Shipping the order takes the units out of reserved and on hand.

Every change is written in one transaction with an entry in `inventory_movements`, with its type (`reserve`, `release`, `fulfil`, `adjust`, `opening`, `removed`), order or staff member, reason, and the balances after it. The entry's unique key (for example `release:<order line id>`) makes a retried step apply at most once. Saving a product never changes stock: kept variants keep their live counts, a new variant's stock is recorded as opening stock, and a variant with reserved units cannot be removed. Staff change stock with `POST /api/v1/admin/products/:id/stock` (`variantId`, `delta`, `reason`, optional `Idempotency-Key` header). `GET /api/v1/admin/products/:id/stock-movements` (`variantId`, `page`, `limit`) returns the history, newest first. Admin product responses add `reserved` and `onHand` to each variant.

Databases that had orders before the ledger need `go run ./cmd/migrate inventory-ledger` once, before the API restarts on this version. It counts the units of open orders as reserved, records lines already restocked so they are never restocked again, and marks shipped orders fulfilled. It can be rerun safely.

## First storefront API

| Route group | Operations |
| --- | --- |
| `/auth` | Register, login, refresh, logout, profile editing, password changes, saved addresses, account closure, admin login |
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

`GET /products?view=detail` lists products with everything the product page shows (description, options, stock), up to 100 at a time. The storefront builds its Google Merchant Center feed from it. An option's `gtin` is its barcode when that is a valid manufacturer code; codes the shop printed itself are never published as one. Product cards include `updatedAt`, which the storefront's sitemap uses.

Review lists accept `page`, `limit`, `sort` (`recent`, `oldest`, `helpful`, `rating_high`, `rating_low`), `rating` (1–5), `verifiedOnly`, and `withPhotos`. `GET /reviews/product/:productId/eligibility` reports whether the signed-in shopper can submit a review. Paid or fulfilled purchases publish immediately; other submissions enter the admin queue. Staff can list pending reviews with `GET /admin/reviews?status=pending` and approve or reject one with `PATCH /admin/reviews/:id/status` using `{"status":"published"}` or `{"status":"rejected"}`. Published reviews update the product's average rating and review count.

`GET /orders` lists the signed-in shopper's own orders. `status` takes one status or several separated by commas (`pending,processing`), and `paymentStatus` one payment status. Both also work on `GET /admin/orders`.

Authenticated buyers can update their name and Kenyan phone with `PATCH /auth/me`, change their password with `POST /auth/password` (`currentPassword`, `newPassword`), and manage up to 10 delivery addresses through `GET`/`POST /auth/addresses` and `PATCH`/`DELETE /auth/addresses/:id`. Adding an address that is already saved (same recipient, phone and place) updates it and returns `200` instead of adding a copy. Placing an order also saves its address, labelled with the town, unless it is already saved or the address book is full. It becomes the default only when the customer has no default. A password change revokes existing sessions. `DELETE /auth/me` requires the password and rejects closure while an order is active. Closure removes profile details, saved addresses, and Beauty Advisor chats with their photos, revokes sessions, and keeps past order records for fulfilment and accounting.

### Stock screens stay fast

`GET /admin/inventory` and `GET /admin/stock/reorder` need every product. The API keeps them in memory (`internal/api/catalog/snapshot.go`) and, on each request, compares a checksum computed by MongoDB. Only products that changed are downloaded, so the numbers are always current, even after a direct database edit. The copy loads in the background when the API starts.

### Beauty Advisor photos

`PUT /routine/chats/:id/turns/:turn` accepts an optional `photo`, a base64 JPEG up to 2000 pixels a side; the whole request must fit `BODY_LIMIT`. It is stored in the bucket named by `R2_PRIVATE_BUCKET`, which must have no public address. Leave the variable empty to switch photos off. Only the chat's owner can read or delete it, with `GET`/`DELETE /routine/chats/:id/turns/:turn/photo`. Chats show `photo: true` and never the storage key.

Each account (or address, for guests) can ask for 10 answers a minute and 100 a day, because every answer costs AI credit. After that, `GET /routine/chats/:id?context=latest` returns `429`.

The frontend must send `Authorization: Bearer <access token>` and a unique `Idempotency-Key` header on `POST /api/v1/orders`. Keep the same key when retrying the *same* checkout. The key must be 8–128 characters from letters, numbers, `.`, `_`, `:`, and `-`. A repeated key returns the original order without sending another STK prompt or reserving stock again. Generate a new key for a new checkout.

Checkout takes `deliveryOptionId`, `address`, `paymentMethod` (`cod` or `mpesa`), and `mpesaPhone` for M-Pesa. The API normalizes Kenyan phone numbers and stores amounts in whole KES. The response includes the order and a payment acknowledgement. An accepted STK prompt leaves payment `pending`; it does **not** mean the buyer has paid. Show the order status and use the payment verification endpoint to refresh it.

## Notifications

Customers hear about their orders and about sold-out items they asked for. Staff hear about new orders, cancellations, payments to check, and items that sell out. Every notification is kept in the app. Email and SMS are added when they are set up and the customer has not turned them off.

How it works:

1. Each API process watches MongoDB for changes to orders and stock (`internal/notify`). It therefore needs a replica set, which Atlas provides. A check every minute covers anything missed during a restart.
2. Each event is recorded once under a unique key, in one transaction with its email and SMS, however many API processes are running.
3. Browsers receive events over a server-sent event stream (`GET /notifications/stream`, and `/admin/notifications/stream` for staff), passed through each Next.js server so the API key and tokens stay there.
4. Emails that fail are tried again for several hours. An SMS that may already have been accepted is never sent again automatically, because a duplicate costs money. The owner can resend one from Notifications → Messages sent in the admin.

Nothing that happened before the first start, or more than 24 hours ago, is announced. Till sales are not announced.

To send email, set `SMTP_HOST`, `SMTP_PORT`, `SMTP_USER`, `SMTP_PASSWORD` and `EMAIL_FROM`. To send SMS, set `AFRICASTALKING_USERNAME` and `AFRICASTALKING_API_KEY`, and `AFRICASTALKING_SENDER_ID` if you have an approved sender name. Set `STOREFRONT_URL` to the public storefront origin so that links in messages work. Restart the API after changing them.

SMS is sent only when an item is back in stock, an order is sent or ready to collect, staff cancel an order, or a delivery attempt fails.

A reverse proxy in front of the API or either Next.js server must not buffer the stream. It must also allow a response to stay open for 10 minutes; a shorter limit only makes the browser reconnect more often.

## Receipts

`GET /orders/:reference/receipt` gives the signed-in customer a PDF of their own order. It is a receipt once the order is paid, and an order confirmation while a pickup order waits to be paid at the shop. An order that was never paid answers `409 NOT_PAID`. The order's `document` field tells a client which one is available. Till sales keep their receipt page at `/receipts/:token`. Neither is a KRA eTIMS tax invoice.

## M-Pesa setup

Set `MPESA_ENV`, `MPESA_CONSUMER_KEY`, `MPESA_CONSUMER_SECRET`, `MPESA_SHORTCODE`, `MPESA_PASSKEY`, `MPESA_TRANSACTION_TYPE`, `MPESA_PARTY_B`, and a random `MPESA_CALLBACK_TOKEN` of at least 32 characters. Set `MPESA_CALLBACK_BASE_URL` to the public HTTPS origin of this API, without a trailing slash. Until the callback URL is set, M-Pesa checkout answers `503`; cash on delivery still works.

For local callback testing, forward port 4000 with ngrok and set `MPESA_CALLBACK_BASE_URL` to the ngrok HTTPS origin. The API sends Daraja a callback URL of `MPESA_CALLBACK_BASE_URL/api/v1/payments/stk/<MPESA_CALLBACK_TOKEN>`. Air restarts the API when you save `.env`. If you started the API directly, restart it to load the change. The callback route does not require a buyer token or API key. Leave `MPESA_CALLBACK_IP_ALLOWLIST` empty with ngrok.

The current local `.env` uses the Emmac merchant credentials copied from the Shopi repository and `MPESA_ENV=production`. Once a callback URL is set, a real checkout can send a live prompt and collect money. Use a mock or separately issued sandbox credentials for tests that must not charge anyone. Credentials and the callback token stay in ignored `.env`, never in source control.

The API reconciles M-Pesa payments itself every 30 seconds while M-Pesa is configured. `go run ./cmd/payments` runs one reconciliation round on demand; it is safe beside the API, because each order is claimed before it is queried.

No M-Pesa payment stays pending:

- A prompt without a callback is queried 45 seconds after checkout, then every minute.
- A prompt M-Pesa has not settled after 10 minutes goes to `needs_review` (`reviewKind: unconfirmed`). M-Pesa is still asked every 10 minutes for 24 hours, and its answer settles the payment.
- An order whose push response was lost (no checkout ID after 5 minutes) goes to `needs_review` (`push_unknown`).
- A callback whose amount, phone or receipt does not match goes to `needs_review` (`mismatch`). A payment that arrives after the order was cancelled goes to `needs_review` (`late`). Only staff settle these, through `POST /api/v1/admin/orders/:id/payment/resolve`, after checking the merchant transaction record.

Every change to a payment is one conditional update, which also appends one entry to `payment.events`. Repeated callbacks, a query racing a callback, and a staff change racing either cannot settle a payment twice or record it twice. A failed payment cancels the order, restores stock once, and stores a reason written for the buyer (for example "You cancelled the M-Pesa prompt." for result code 1032), which also appears in `cancellationReason`. The raw M-Pesa text is kept in each event's `detail`, which only `GET /api/v1/admin/orders/:id` returns. `POST /api/v1/orders/:reference/payment/verify` lets the order owner query a pending payment, with rate limiting. Paid M-Pesa orders cannot be cancelled through the API until a refund workflow is added.

## Tests

```sh
go test ./...
go vet ./...
```

Integration tests use a disposable MongoDB database and a local Daraja mock. They need a replica set; a throwaway single-node one is enough:

```sh
mongod --replSet rs0 --port 27018 --dbpath /tmp/emmac-rs --fork --logpath /tmp/emmac-rs.log
mongosh --port 27018 --eval 'rs.initiate({_id: "rs0", members: [{_id: 0, host: "127.0.0.1:27018"}]})'
INTEGRATION_MONGO_URI="mongodb://127.0.0.1:27018/?replicaSet=rs0" go test ./... -count=1
```
