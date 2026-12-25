# 0018. Fleet observability standard v2

- Status: Accepted (2026-12-25)

## Context

ADR 0009 gave every binary OTLP traces and metrics, trace ids in logs and
consumer spans. SQL, outbound Kafka publishes and MCP tool calls were still
invisible, `/readyz` polluted traces and RED metrics, and decode errors quoted
message payloads into logs.

## Decision

- One HTTP chain (`internal/adapters/httpobs`) on all three routers; `/healthz`
  and `/readyz` produce no span, metric or log line. It adds the active-request
  metric.
- Every pgxpool uses the `otelpgx` tracer (no argument values) and exports its
  pool statistics.
- One producer span per relayed or dead-lettered message; its context is sent as
  `traceparent`. The run loop logs and dead-letters inside the consumer trace.
- One `mcp.tool` span per tool call. Client-chosen tool names, skill ids and
  problem details never reach a span.
- Decode failures are described without quoting the message.
- A fitness test fails on an unwrapped JSON log handler or an untraced pool.

## Consequences

Supersedes ADR 0009 where it names `inbound/requestlog` and traces `/readyz`.
`x-dlq-error` now carries the short description instead of the decoder's text.
No API, event, schema or auth change. No outbound HTTP client exists, so none
is instrumented. The `web/` static nginx remote has no browser telemetry.
