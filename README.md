# Emmac API

Production-grade REST API for **Emmac**, a health & beauty e-commerce platform.

This repository is the backend only. It currently contains the foundation —
infrastructure, conventions and one health module — with no business domains
implemented yet.

---

## Stack

| Concern | Technology |
| --- | --- |
| Runtime | Node.js 20+, TypeScript (strict) |
| HTTP | Express, REST, versioned under `/api/v1` |
| Database | MongoDB via Mongoose |
| Cache / state | Redis via ioredis |
| Background jobs | BullMQ |
| Auth | Passport.js |
| Validation | Zod |
| Logging | Pino (`pino-http` for access logs) |
| Testing | Vitest + supertest |

This is a **modular monolith**: one API process, one worker process, one
codebase. No GraphQL, no microservices.

---

## Architecture

```
                        EMMAC API
                            │
                      REST /api/v1
                            │
                         Routes            ← HTTP surface, versioning
                            │
                       Controllers         ← request / response only
                            │
                        Services           ← business rules, orchestration
                            │
                      Repositories         ← queries, persistence
                            │
                         MongoDB
                            
                  ┌─────────┴─────────┐
                  │                   │
                Redis               BullMQ
                  │                   │
               Caching             Workers  ← separate process
             Rate limits

     Authentication → Passport      Validation → Zod      Logging → Pino
```

Requests flow in one direction only:

```
HTTP Request → Route → Controller → Service → Repository → MongoDB
```

Infrastructure (`config`, `database`, `services`, `queues`, `auth`, `utils`)
never depends on a business module. Modules depend on infrastructure.

---

## Project structure

```
src/
├── app.ts                  Express app factory — no listen(), importable by tests
├── index.ts                API process: bootstrap, listen, graceful shutdown
├── worker.ts               Worker process: bootstrap, run jobs, graceful shutdown
│
├── config/                 Zod-validated environment; the only reader of process.env
│   ├── env.config.ts
│   └── redis.config.ts     ioredis / BullMQ connection options
│
├── constants/              Shared constants (queue names, roles, …)
│
├── common/                 Cross-cutting building blocks
│   ├── errors/             AppError hierarchy and error codes
│   └── pagination/         Shared pagination query schema
│
├── database/               MongoDB infrastructure only — no business models
│   ├── connection.ts       connectDatabase / disconnectDatabase / getDatabase
│   └── base.model.ts       Shared schema options and document fields
│
├── auth/                   Passport bootstrap, guards, transport strategies
│
├── loaders/                Composition of the Express app
│   ├── express.loader.ts   Security, CORS, parsing, logging, rate limiting
│   └── routes.loader.ts    Mounts /api/v1, 404 and error middleware
│
├── middleware/             One responsibility per file
│   ├── request-id.middleware.ts
│   ├── request-logger.middleware.ts
│   ├── validate.middleware.ts
│   ├── rate-limit.middleware.ts
│   ├── not-found.middleware.ts
│   ├── error.middleware.ts
│   └── async-handler.ts
│
├── modules/                Business modules
│   └── health/             The only module so far
│
├── queues/                 BullMQ infrastructure
│   ├── queue.manager.ts    Queue + QueueEvents registry
│   ├── worker.manager.ts   Worker registry and lifecycle
│   ├── base.worker.ts      Base class for workers
│   ├── producers/          Job producers (per domain)
│   ├── workers/            Job processors (per domain)
│   └── cron/               Repeatable job schedules
│
├── repositories/           BaseRepository — generic Mongoose data access
├── routes/v1/              API version router
├── services/               Infrastructure services (Redis) + BaseService
├── types/                  Shared types, Express augmentation
├── utils/                  Logger, response helpers, pagination
└── __tests__/              unit / integration / api tests + helpers
```

Path aliases (`@config/*`, `@modules/*`, `@services/*`, …) are declared in
`tsconfig.json`, resolved at runtime by `tsconfig-paths` and rewritten at build
time by `tsc-alias`.

---

## Service / repository pattern

| Layer | Responsibility | Must not |
| --- | --- | --- |
| **Controller** | Read the request, call one service, choose a status code | Contain business logic, touch a repository or MongoDB |
| **Service** | Business rules, orchestration across repositories and services | Know about `req` / `res` |
| **Repository** | Queries, aggregations, writes | Contain business rules |

`BaseRepository` and `BaseService` provide the mechanical operations; modules
extend them only where they help.

---

## Future modules

Every business module follows the same shape:

```
src/modules/products/
├── product.controller.ts   HTTP layer
├── product.service.ts      business logic
├── product.repository.ts   data access
├── product.model.ts        Mongoose schema + model
├── product.routes.ts       Express router
├── product.schema.ts       Zod request schemas
├── product.types.ts        module types
└── index.ts                public surface of the module
```

Register it in `src/routes/v1/index.ts`:

```ts
router.use('/products', productRoutes);
```

Planned domains: `auth`, `users`, `categories`, `products`, `brands`, `cart`,
`wishlist`, `orders`, `checkout`, `payments`, `inventory`, `reviews`,
`shipping`.

---

## Installation

```bash
yarn install
cp .env.example .env      # then edit the values
```

Requires a running MongoDB and Redis:

```bash
docker run -d -p 27017:27017 --name emmac-mongo mongo:7
docker run -d -p 6379:6379   --name emmac-redis redis:7
```

---

## Environment variables

| Variable | Required | Default | Description |
| --- | --- | --- | --- |
| `NODE_ENV` | no | `development` | `development` \| `test` \| `production` |
| `PORT` | no | `4000` | HTTP port |
| `HOST` | no | `0.0.0.0` | Bind address |
| `API_VERSION` | no | `v1` | Drives the `/api/<version>` prefix |
| `MONGODB_URI` | **yes** | — | MongoDB connection string |
| `DATABASE_NAME` | no | `emmac` | Database name |
| `MONGODB_DEBUG` | no | `false` | Log every Mongoose query |
| `REDIS_URL` | **yes** | — | Redis connection string |
| `REDIS_TLS` | no | `false` | Force TLS on a `redis://` URL |
| `CORS_ORIGIN` | no | `http://localhost:3000` | Comma-separated allow-list |
| `BODY_LIMIT` | no | `1mb` | Max request body size |
| `RATE_LIMIT_WINDOW_SECONDS` | no | `60` | Rate-limit window |
| `RATE_LIMIT_MAX` | no | `600` | Requests per window per IP/user |
| `JWT_SECRET` | **yes** | — | Min. 16 characters |
| `JWT_ACCESS_EXPIRES_IN` | no | `15m` | Access token lifetime |
| `JWT_REFRESH_EXPIRES_IN` | no | `30d` | Refresh token lifetime |
| `LOG_LEVEL` | no | `info` | Pino level |
| `START_WORKERS` | no | `false` | Run workers inside the API process |

Validation runs at import time in `src/config/env.config.ts`. A missing or
malformed variable aborts startup with a list of the offending fields — the
process never boots half-configured. Secrets are never committed; `.env` is
git-ignored and `.env.example` holds placeholders only.

---

## Development

```bash
yarn dev              # API with reload  → http://localhost:4000/api/v1
yarn worker:dev       # worker process with reload
```

The two processes are independent — either can be restarted alone.

Health check:

```bash
curl http://localhost:4000/api/v1/health
# {"success":true,"data":{"status":"ok"}}

curl http://localhost:4000/api/v1/health/ready
# includes MongoDB and Redis status
```

---

## API conventions

Success:

```json
{ "success": true, "data": { "status": "ok" } }
```

Failure — produced only by the centralized error middleware:

```json
{
  "success": false,
  "error": { "code": "NOT_FOUND", "message": "Product not found" }
}
```

Stack traces, MongoDB errors and Redis errors are never sent to clients in
production; unexpected errors are logged in full and returned as a generic 500.
Every response carries an `x-request-id` header that matches the `reqId` in the
logs.

---

## Testing

Tests are the foundation the business modules will be built on, so the
structure is fixed now and every module follows it.

```
src/__tests__/
├── setup.ts            per-file bootstrap: test env vars, before any import
├── global-setup.ts     runs once: probes Redis, sets TEST_REDIS_AVAILABLE
│
├── helpers/            the only place test infrastructure is created
│   ├── app.helper.ts        createTestApp / createTestClient / API_PREFIX
│   ├── database.helper.ts   in-memory MongoDB: connect / clear / disconnect
│   ├── redis.helper.ts      real Redis on a per-suite logical database
│   └── index.ts
├── fixtures/           reusable sample data, one file per module
│
├── unit/               pure logic, no I/O — milliseconds
├── integration/        real MongoDB / Redis through our own abstractions
└── api/                full HTTP requests through the real Express app
```

### The three tiers

| Tier | What it proves | Dependencies |
| --- | --- | --- |
| **unit** | A function or class behaves — errors, pagination, validation, config parsing, a service with its repository stubbed | none |
| **integration** | Our infrastructure code works against the real thing — repository queries, connection lifecycle, cache, rate limiting | in-memory MongoDB, real Redis |
| **api** | The HTTP contract holds — status codes, envelopes, headers, error mapping | none (app only) |

```bash
yarn test               # everything
yarn test:unit          # fast feedback while writing logic
yarn test:integration   # data-access and infrastructure
yarn test:api           # HTTP contract
yarn test:watch
yarn test:coverage      # text + html + lcov in coverage/
```

### How each tier is isolated

- **MongoDB** — every integration suite starts its own `mongodb-memory-server`,
  so tests never touch a developer's database and suites can run in parallel.
  `clearTestDatabase()` empties collections between tests.
- **Redis** — suites use a *real* Redis, because SCAN semantics, `EXPIRE … NX`
  and MULTI ordering are exactly what an in-memory stand-in approximates rather
  than reproduces. Each suite claims its own logical database
  (`TEST_REDIS_DB`), since test files run in parallel and a shared `flushdb`
  would wipe another suite's keys mid-test. With no Redis running, those suites
  skip instead of failing.
- **Configuration** — `src/config/env.config.ts` validates and caches the
  environment at import time, so `setup.ts` sets the required variables before
  the first import, and config tests reload the module with `vi.resetModules()`.
- **Processes** — `isolate: true` gives each file its own worker, so modules
  holding connections never leak between suites.

### Writing tests for a new module

```
src/__tests__/
├── unit/product.service.test.ts        business rules, repository stubbed
├── integration/product.repository.test.ts   queries against real MongoDB
├── api/product.api.test.ts             requests through the real app
└── fixtures/product.fixture.ts         sample documents
```

API tests always go through `createTestClient()` — the full middleware stack —
rather than calling a controller directly:

```ts
import { API_PREFIX, createTestClient } from '../helpers';

const client = createTestClient();

it('rejects an invalid payload', async () => {
  const response = await client.post(`${API_PREFIX}/products`).send({ price: -1 });

  expect(response.status).toBe(422);
  expect(response.body.error.code).toBe('VALIDATION_ERROR');
});
```

`createApp()` returns the configured application without opening a socket,
which is why `app.ts` and `index.ts` are separate files.

## Building & running

```bash
yarn build            # tsc → dist/, then tsc-alias rewrites path aliases
yarn start            # node dist/index.js   (API)
yarn worker           # node dist/worker.js  (workers)
```

Other scripts: `yarn lint`, `yarn lint:fix`, `yarn format`, `yarn typecheck`.

---

## Graceful shutdown

Both processes handle `SIGTERM` and `SIGINT`:

1. **API** — stop accepting connections, drain in-flight requests, close
   workers, queues, Redis, MongoDB. Hard timeout: 15s.
2. **Workers** — stop taking new jobs, let running jobs finish, close queues,
   Redis, MongoDB. Hard timeout: 30s.

Nothing is terminated abruptly; the timeout exists only so a hung dependency
cannot block a deploy indefinitely.
