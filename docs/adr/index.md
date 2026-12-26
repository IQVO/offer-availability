---
id: index
title: Architecture decision records
sidebar_label: ADR index
slug: /
sidebar_position: 0
---

# Architecture decision records

The decisions of `offer-availability`, in the order they were taken. The ADR bodies
are immutable; a changed decision gets a new ADR that supersedes the old one.
The *Status* column is copied from each ADR's own `## Status` section.

| ADR | Title | Status |
| --- | --- | --- |
| [0001](./0001-offer-availability-bounded-context.md) | Offer & Availability is a bounded context of the retail network | Accepted (bootstrap) |
| [0002](./0002-aggregates-and-invariants.md) | Aggregates, invariants and assumptions | Accepted (2026-10-23) |
| [0003](./0003-consumed-contracts-and-local-node-status.md) | Consumed contracts and the local node status view | Accepted (2026-10-23) |
| [0004](./0004-cloudevents-envelope-and-type-catalogue.md) | CloudEvents envelope and type catalogue | Accepted (2026-10-23) |
| [0005](./0005-runtime-relay-consumer-and-idempotency.md) | Runtime: outbox relay cap, consumer dead letters, retention janitor and the FAILED feed | Accepted (2026-10-23) |
| [0006](./0006-catalog-gtin-packaging-and-listing-owner.md) | Catalogue GTIN and packaging hierarchy, and the optional owner of a listing | Accepted (2026-10-24) |
| [0007](./0007-mcp-server-adoption.md) | A read-only MCP server | Accepted (2026-10-24) |
| [0008](./0008-console-remote.md) | The console remote (offer_availability_mfe) — read-only screens over the existing REST | Accepted (2026-10-24) |
| [0009](./0009-fleet-observability-standard.md) | Adopt the fleet observability standard (logs, metrics, traces) | Accepted (2026-10-26) |
| [0010](./0010-a2a-inbound-adapter.md) | A2A inbound adapter: a read-only agent with two skills | Accepted (2026-10-29) |
| [0011](./0011-adopt-the-fleet-rest-api-guideline.md) | Adopt the fleet REST API guideline | Accepted (2026-11-01) |
| [0012](./0012-agent-authority-levels-and-complete-mcp-surface.md) | Agent authority levels and complete MCP surface | Accepted (2026-11-02) |
| [0013](./0013-seller-status-and-received-stock-drive-owner-listings.md) | Seller status and received stock drive owner listings | Accepted (2026-11-08) |
| [0014](./0014-received-stock-creates-owner-listings.md) | Received stock creates owner listings | Accepted (2026-11-09) |
| [0015](./0015-return-completions-restock-owner-listings.md) | Return completions restock owner listings | Accepted (2026-11-14) |
| [0016](./0016-idempotency-replay-classes.md) | Every problem type has an idempotency replay class | Accepted (2026-11-19) |
| [0017](./0017-consumer-staleness-is-degraded-not-unready.md) | A lagging or stuck consumer is DEGRADED on /readyz, not unready | Accepted (2026-12-12) |
| [0018](./0018-fleet-observability-standard-v2.md) | Fleet observability standard v2 | Accepted (2026-12-25) |

Superseded in part: 0013's "Rule 8 is blocked on the producer payload" by [0014](./0014-received-stock-creates-owner-listings.md).
Superseded in part: 0005 decision 4, 0011's idempotency bullet and 0002 A22 (the `keepWrites` flag and "every 4xx is stored") by [0016](./0016-idempotency-replay-classes.md).
