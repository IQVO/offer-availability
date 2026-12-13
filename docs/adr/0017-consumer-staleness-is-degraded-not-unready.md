# ADR 0017: A lagging or stuck consumer is DEGRADED on /readyz, not unready

## Status

Accepted (2026-12-12). Amends the consequence line of [ADR 0003](./0003-consumed-contracts-and-local-node-status.md)
("a node's status can lag its true status by the consumer lag") and closes hotspot H8 of the EventStorming boards; the
body of ADR 0003 is unchanged and carries a dated pointer here.

## Context

Three Kafka consumers (node-topology ADR 0003, seller-inbound ADR 0013/0014, customer-returns ADR 0015) feed local read
models and create or restock listings. They share one run loop (`internal/adapters/inbound/kafka/kafka.go`,
`consumeLoop`): fetch one message, handle it (retries, then the dead-letter topic), commit the offset (retried forever).

While such a loop lags, listings keep their last state ("no event means no change") and `/readyz` stays 200: it checks
the drain gate, Postgres and a Kafka broker, never what the consumers are doing (hotspot H8).

A loop that is DEAD already restarts the pod: a fatal fetch error, or more than 10 consecutive transient fetch failures,
returns the worker and the process exits non-zero. The residual gap is a loop that is ALIVE but behind or stuck:

- a backlog being worked through (a restart, a burst, a slow database);
- one message blocked in the handler, in the dead-letter publish or in the offset commit, each of which retries forever
  rather than skip a message;
- a fetch-failure streak that has not yet reached the cap.

Options weighed:

1. **Fail `/readyz` (503) while a consumer is stale.** Rejected. Every read of this service comes from its own database
   and keeps working; the consumers belong to a consumer group, so a lag episode (a slow broker, a poison backlog, a
   database stall) hits every replica at the same time and a 503 would pull ALL pods out of rotation to protect data
   that is only a little old. Catch-up after a restart would flap pods in and out. Readiness is for "can this pod serve",
   and it can.
2. **Fail `/healthz` (liveness) so the pod restarts.** Rejected for the same reason: a restart does not shorten a lag
   and re-joining the group rebalances the partitions.
3. **Ask the broker for the group lag** (committed offset against the log end). Rejected: it needs a second connection
   and a metadata round trip per probe, and a broker that cannot answer is already covered by the Kafka dependency.
4. **Report it, do not act on it.** Chosen: keep the pod ready, say on `/readyz` and in a metric that a consumer is
   behind, and let a human or an alert decide.

## Decision

1. **`Progress`** (`internal/adapters/inbound/kafka/progress.go`) is an in-memory record of what one consumer loop is
   doing. `consumeLoop` reports into it (`OnFetch`, `OnFetchFailure`, `OnHandled`, `OnCommit`); every consumer exposes
   it as `Progress()`. It reads local data only: the clock, the broker timestamp of the message in flight and its own
   counters. All methods are nil-safe, so a hand-built consumer works unchanged.
2. **Three staleness signals**, judged against `CONSUMER_STALE_AFTER`:
   - **head-of-line age**: now minus the broker timestamp of the message in flight, which catches a backlog;
   - **in-flight time**: how long the message in flight has been in flight, which catches one stuck in the handler, the
     dead-letter publish or the commit retry, even when the message itself is fresh;
   - **fetch-failure streak**: failing fetches for longer than the threshold.
   An **idle topic is never stale**: while the loop waits in `FetchMessage` nothing is in flight. A message dead-lettered
   and committed counts as progress. For the 5 s after a commit the lag of the message just committed is kept, so a
   consumer working through a backlog does not flicker between behind and idle between two fetches.
3. **`CONSUMER_STALE_AFTER`** (`cmd/api/config.go`, default `2m`, a Go duration; unparsable or non-positive falls back to
   the default with a warning, so a typo never switches the signal off). Rendered by the chart as
   `config.consumerStaleAfter`.
4. **`/readyz` reports DEGRADED, separately from the dependencies.** `inboundhttp.Readiness` gains `Signal{Name,
   Check func() (stale bool, detail string)}`, `WithSignals(...)` and `Degraded() []string`. The answer stays **200**
   `{"status":"ready","degraded":["node-topology-consumer"]}`; the `degraded` key is omitted when nothing is stale, so
   the body of a healthy pod is unchanged. 503 stays reserved for the drain gate and the dependencies. `/readyz` is not
   part of `apis/openapi.yaml`. Each probe is the moment a change is noticed: ONE `WARN` (`readiness: degraded, still
   ready`, with `signal` and `detail`) when a signal turns stale and ONE `INFO` when it recovers, nothing in between.
5. **Metric `availability.consumer.lag_seconds{consumer}`**, an OTel observable float gauge in seconds
   (`internal/adapters/outbound/telemetry/consumer_metrics.go`), `consumer` = `node-topology`, `seller-inbound`,
   `customer-returns`. 0 for a consumer waiting on a quiet topic.
6. **Wiring** is in `cmd/api` only (`staleness.go`, `run.go`): `Progress` lives in the inbound Kafka adapter, readiness in
   the inbound HTTP adapter, the gauge in the telemetry adapter, and none imports another.

## Consequences

- An operator sees a lagging or stuck consumer in `/readyz`, the one WARN line and the gauge, while the pod keeps
  serving. An alert can be written on `availability_consumer_lag_seconds`; none ships with this change.
- During a legitimate catch-up the pod shows `degraded` for as long as it is behind by more than the threshold. That is
  the intent: listings are stale during that time.
- **Limit.** A reader wedged inside `FetchMessage` without ever returning cannot be told from an idle topic with local
  data only: nothing is in flight and no failure is reported. Detecting it would need the broker's log-end offset
  (option 3) or a heartbeat from the producer, neither of which this context has.
- **Limit.** With the default threshold the fetch-failure signal never fires: the loop gives up and the process exits
  after 10 consecutive failures (about 30 s of capped backoff), well before 2 minutes. The signal matters only when
  `CONSUMER_STALE_AFTER` is tuned below that. A transient failure followed by a fetch that simply blocks is counted as
  a quiet topic once the retry window has passed.
- `Progress` adds a mutex acquisition per fetch, handle and commit, negligible next to a database transaction.
- Alerting on the gauge, and a per-partition view, are left open.
