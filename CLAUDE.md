# offer-availability

harness-template: v4

Retail network, bounded context Offer & Availability (Supporting, commerce tier). Owns CatalogItem, Listing and InventoryFeed and publishes them; consumes the four node-topology lifecycle events and seller-inbound's SellerSuspended/SellerReinstated into local node and seller status views (ADR 0013), creates sellers' listings from InboundShipmentReceived (ADR 0014) and calls no sibling.
Design source of truth: IQVO/warehouse-docs `network/model/model.yaml` (context offer-availability). This service belongs to the retail network, not the warehouse-systems fleet.
This project is a domain-driven design study, not associated with any company: never name a real company, brand or product in code, comments, ADRs, specs, tests or fixtures (README `## Disclaimer`).

## Commands
`make check` (fmt, vet, build, lint, unit + handler + BDD; the pre-push gate), `make coverage` (>= 90% over internal/domain + internal/application), `make mutation` (gremlins per internal/domain/<pkg>, thresholds below measurement),
`make arch-test`, `make integration` (testcontainers Postgres + Kafka, needs Docker; build tag `integration`), `make vuln`. Lint: `golangci-lint run --allow-parallel-runners ./...`.
Guides: `python3 scripts/harness/repo_lint.py`, `python3 scripts/harness/guide_lint.py` must stay clean. Never gate a commit on a piped command.

## Layout (hexagonal)
`internal/domain/{shared,catalog,listing,feed,nodestatus,sellerstatus}` pure Go; `internal/application/{ports (interfaces only),repository (filters),views,usecases,outbox}`;
`internal/adapters/inbound/{http (chi),kafka (node-topology + seller-inbound consumers + DLQ)}`; `internal/adapters/outbound/{postgres,kafka,outbox,clock,ids,memory,repocontract}`; `internal/adapters/kafka/cloudevents` (the ONLY envelope builder/decoder);
`internal/testing/{pgtest,kafkatest}` (testcontainers helpers); `cmd/api` (composition root, `run(ctx)`); `features/` (godog, never a .go file at the repo root). Migrations are embedded in `internal/adapters/outbound/postgres/migrations`.

## Runtime rule
Real PostgreSQL and Kafka only. `DATABASE_URL`, `KAFKA_BROKERS`, `NODE_TOPOLOGY_CONSUMER_GROUP` and `SELLER_INBOUND_CONSUMER_GROUP` are mandatory (boot error naming the variable, raised before the listener binds; `MIGRATIONS_DATABASE_URL` is an optional direct DSN, falls back to `DATABASE_URL`).
Four loops are always on: the outbox relay (`OUTBOX_MAX_ATTEMPTS` default 20, 0 = unlimited; `OUTBOX_RELAY_INTERVAL` 1s), the node-topology and seller-inbound consumers, the retention janitor (`RETENTION_INTERVAL` 1h); the process exits non-zero when one ends on its own.
`/healthz` = liveness; `/readyz` = drain gate + Postgres ping + Kafka metadata request with an EMPTY non-nil topic list (fresh connection per check; it never needs the topic to exist).
Shutdown: /readyz 503, `SHUTDOWN_DRAIN_DELAY` (5s), drain HTTP, stop the loops, close pool. cmd/** never imports internal/adapters/outbound/memory or repocontract. No authentication on REST. See docs/docs/overview/runtime.md.

## REST
chi router implementing every operation of apis/openapi.yaml (8 routes) plus /healthz, /readyz. Every state-changing route takes `Idempotency-Key` (table `idempotency_keys`, key is global (looked up by key alone), 24h, replays the first response, same key + other request = 409 `idempotency-key-reused`).
NUL: 404 in the path, 400 `malformed-request-query|body` elsewhere. Errors are RFC 9457 problem+json, `type` = slug: not-found, illegal-transition, concurrent-update, validation-failed + one kebab-case slug per model Err (ADR 0002 A18).
A FAILED inventory feed answers 422 and is still stored (`keepWrites`, ADR 0005): GET /inventory-feeds/{feedId} shows it.

## Events: CloudEvents 1.0 is MANDATORY
Published: type `com.retailnetwork.commerce.offer-availability.<entity>.<Event>` (entity: catalogitem, listing, inventoryfeed); source `/retailnetwork/offer-availability`; dataschema `urn:retailnetwork:offer-availability:events:<Event>:v1`;
all seven events on `retailnetwork.offer-availability.events` (nothing analytics-only); subject and Kafka key = aggregate id; header `content-type: application/cloudevents+json; charset=UTF-8`.
Consumed: `com.retailnetwork.logistics.node-topology.node.{NodeRegistered,NodeActivated,NodeSuspended,NodeRetired}` from `retailnetwork.node-topology.events`, and `com.retailnetwork.partner.seller-inbound.seller.{SellerSuspended,SellerReinstated}` + `...inboundshipment.InboundShipmentReceived` from `retailnetwork.seller-inbound.events` (other types counted, ADR 0013/0014); inbox `processed_events`, DLQ `<topic>.dlq`, groups from `NODE_TOPOLOGY_CONSUMER_GROUP` / `SELLER_INBOUND_CONSUMER_GROUP` (never a literal).
Use internal/adapters/kafka/cloudevents only. Transactional outbox: aggregates + outbox rows in ONE Postgres transaction, id minted once at append, at-least-once delivery. No `warehouse.*` topic, ever.
A new event: domain struct + apis/asyncapi.yaml + ADR 0004 `type:` line in the SAME commit + encoder payload + golden test (.claude/skills/how-to-add-an-integration-event).

## Domain
Aggregates, invariants and assumptions A1-A24 are in docs/adr/0002; consumed contracts and the local node status in 0003; relay cap, dead letters, janitor and the FAILED feed in 0005.
A feed is ONE transaction across many listings (G23): a stale line is skipped and counted, an older feed is SUPERSEDED, a FAILED feed id may be resent, at most 10000 lines. Listings start SUPPRESSED on a node that is not ACTIVE, discontinuing suppresses them, zeroing keeps the basis (G24).

## Workflow
GitFlow: feature/* -> PR into develop, CI green before merge, never push develop or main. lefthook: pre-commit fmt/vet/lint, pre-push `make check`. Commit and push after each step.
Deployment: `charts/offer-availability` (one `api` component; refuses to render without a database source, `kafka.brokers`, `config.nodeTopologyConsumerGroup`, `config.sellerInboundConsumerGroup`; tests in `charts/offer-availability/tests`, see docs/docs/overview/runtime.md). Open follow-up: repository secrets (docs/docs/operations/before-first-release.md row 11).

A2A: `cmd/a2a` (port 8093) is this context's read-only Agent2Agent agent, skills `check_availability` (read), `feed_outcome` (read), decided in `docs/adr/0010-a2a-inbound-adapter.md`; delegation only (facts stay CloudEvents on Kafka), unauthenticated like REST and MCP; rules in `.claude/rules/fleet/a2a.md`.
 Agent authority: every MCP tool and A2A skill declares a level (`com.warehouse/authority` _meta / `authority:L<n>` skill tag; L1 read, L2 recommend, L3 write - ADR 12); the MCP Streamable HTTP handler is stateless and answers the 2026-07-28 revision.

<!-- harness:system-assets:start (generated by tools/migrate_v4.py in warehouse-harness-template; do not hand-edit) -->
## System assets: every contract change produces a new asset

A change to a REST API, an event (channel, type, payload), an MCP tool, an A2A skill, or a call this context makes or an event it consumes is only done when the release that carries it has its folder `system/<version>/` on develop. Order: merge the change, release, deploy, then build the folder with the `system-assets-release` skill and PR it. Update `system/interactions.overlay.yaml` in the SAME PR as the integration change. The fleet `harness-health` report flags a release without its folder.
<!-- harness:system-assets:end -->

<!-- harness:scoped-rules:start (generated by tools/migrate_v3.py in warehouse-harness-template; do not hand-edit) -->
## Scoped rules and harness

Claude Code loads each rule below automatically when you touch the matching paths. OpenCode and Codex do NOT: read the rule BEFORE editing matching files.

| When touching | Read |
|---|---|
| `internal/adapters/**/kafka/**`, `internal/adapters/outbound/outbox/**`, `apis/asyncapi*` | `.claude/rules/integration-events.md` |
| `internal/adapters/inbound/http/**`, `apis/openapi*.yaml`, `apis/openapi/**` | `.claude/rules/rest-api.md` |

Hooks (`scripts/harness/hook.py`, wired for Claude Code, Codex and OpenCode) block pushes to develop/main, `--no-verify`, bare `rm -rf`, and edits to generated files, and feed gofmt/vet findings back after each edit. Before saying "done" run `make check-fast`; the full gate is `make check-all`. `HARNESS_OFF=1` disables the hooks when debugging the harness itself.
<!-- harness:scoped-rules:end -->
