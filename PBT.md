# Property-based and fuzz tests

> Fleet rule: `.claude/rules/fleet/property-and-fuzz-testing.md`. Run: `make prop` (rapid, 1000 checks), `make fuzz-smoke` (every `Fuzz*`, 10s each).

## Fuzz targets (Go native fuzzing)

| Target | Package | Contract |
|---|---|---|
| `FuzzDecodeStrictAcceptsOnlyOneJSONValue` | `internal/adapters/inbound/a2a` | FuzzDecodeStrictAcceptsOnlyOneJSONValue: any bytes either decode or are rejected; an accepted document is one JSON value (trailing data, including a stray closing bracket, is never accepted), or empty (documented: an absent docume |
| `FuzzAnswerSkillRequest` | `internal/adapters/inbound/a2a` | FuzzAnswerSkillRequest: any text a client sends as the first part is ANSWERED, never raised: the reply is exactly one of a result or a problem, and a problem is a client-side or not-found one (400, 404, 422), never an internal err |
| `FuzzParseCatalogItemURI` | `internal/adapters/inbound/mcp` | FuzzParseCatalogItemURI: an accepted URI names a non-empty id without a slash and rebuilds to the same URI, so what a client sends is exactly what was parsed; everything else is an error that carries no id. |
| `FuzzToolArguments` | `internal/adapters/inbound/mcp` | FuzzToolArguments: any well-typed argument values, on any of the four read tools, give a tool RESULT (never a protocol error, never a panic): either structured content, or an isError result of the two classified kinds a read can r |
| `FuzzReadResource` | `internal/adapters/inbound/mcp` | FuzzReadResource: any URI read through the session never panics the server and leaves the session usable (a following tool call still answers). |
| `FuzzDecodeJSONAcceptsOnlyOneJSONValue` | `internal/adapters/inbound/http` | FuzzDecodeJSONAcceptsOnlyOneJSONValue: any request body either decodes or is rejected; an accepted body is exactly one JSON value (trailing data, including a stray closing bracket, is never accepted). |
| `FuzzContainsNULAgreesWithJSONStrings` | `internal/adapters/inbound/http` | FuzzContainsNULAgreesWithJSONStrings: containsNUL never panics on any bytes, and for a JSON string it agrees with the string itself (raw NUL byte or the \u0000 escape found; an escaped backslash followed by "u0000" is not a NUL). |
| `FuzzDecodeCursor` | `internal/adapters/inbound/http/page` | FuzzDecodeCursor: any string is either rejected with ErrInvalidCursor or decodes to a position with a non-empty id that re-encodes to a cursor decoding to the same position. |
| `FuzzLimitAndCursorQuery` | `internal/adapters/inbound/http/page` | FuzzLimitAndCursorQuery: any raw query string never panics the query readers, and Limit only ever returns a value inside 1..MaxLimit. |
| `FuzzConsumersHandleEventData` | `internal/adapters/inbound/kafka` | FuzzConsumersHandleEventData: a well-formed CloudEvents 1.0 envelope around ANY data payload never panics a consumer; with never-failing use cases the outcome is nil or a classified poison; and every event that reaches a use case  |
| `FuzzConsumersHandleRawMessage` | `internal/adapters/inbound/kafka` | FuzzConsumersHandleRawMessage: any bytes at all on a topic never panic a consumer and never make it return anything but nil (a non-CloudEvent is logged and skipped; a CloudEvent of a handled type with a bad payload is the only way |
| `FuzzGS1ParseGTINRoundTrip` | `internal/domain/catalog` | FuzzGS1ParseGTINRoundTrip: an accepted GTIN is its 14-digit, zero-padded spelling; parsing that spelling gives the same GTIN back, and the input is the tail of it. |
| `FuzzGS1ParseSSCCRoundTrip` | `internal/domain/catalog` | FuzzGS1ParseSSCCRoundTrip: an accepted SSCC is exactly the 18 digits given, and re-parses to itself. |
| `FuzzParsePackLevel` | `internal/domain/catalog` | FuzzParsePackLevel: exactly the four documented spellings are accepted, and Parse(String(x)) == x. |
| `FuzzParseGTINRejectsVariableMeasure` | `internal/domain/catalog` | FuzzParseGTINRejectsVariableMeasure: an accepted GTIN is 14 digits that re-parse to the same value and never carries the variable-measure indicator 9; a rejection wraps ErrInvalidGTIN. |
| `FuzzValidIDMatchesItsDocumentedGrammar` | `internal/domain/shared` | FuzzValidIDMatchesItsDocumentedGrammar: ValidID is exactly the grammar of its doc comment (1..64 characters from A-Z a-z 0-9 . _ : -, starting with a letter or a digit), checked against an independent regular expression. |
| `FuzzValidTextRules` | `internal/domain/shared` | FuzzValidTextRules: an accepted text is trimmed, within MaxText characters and free of control characters; ValidTextN is monotone in its limit. |
| `FuzzUTCIsCanonical` | `internal/domain/shared` | FuzzUTCIsCanonical: UTC is idempotent, keeps the zero time zero, lands in UTC at microsecond precision and never moves an instant by a microsecond or more. |
| `FuzzParseScan` | `internal/domain/shared/gs1` | FuzzParseScan: whatever a scanner (or an attacker) sends, the parser must not panic, and a successful parse must satisfy the structural rules the callers rely on. |

## Properties (pgregory.net/rapid)

| Test | Package | Property |
|---|---|---|
| `TestCursorRoundTripProp` | `internal/adapters/inbound/http/page` | TestCursorRoundTripProp: Decode(Encode(p)) == p for every position with a non-empty id. |
| `TestPagesConcatenateToTheFullListProp` | `internal/adapters/inbound/http/page` | TestPagesConcatenateToTheFullListProp: walking a keyset-ordered collection page by page returns every row once, in order, never more than `limit` per page, and ends on a page without a cursor. |
| `TestLimitProp` | `internal/adapters/inbound/http/page` | TestLimitProp: Limit accepts exactly the integers 1..MaxLimit and rejects everything else. |
| `TestListListingsKeysetPaginationProp` | `internal/application/usecases` | TestListListingsKeysetPaginationProp: following nextCursor through ListListings, whatever the insertion order, filter and page size, visits exactly the matching listings once each in id order; every page but the last is full, the  |
| `TestGS1GTINSpellingsAreOneNumberProp` | `internal/domain/catalog` | TestGS1GTINSpellingsAreOneNumberProp: the check digit NewGTIN appends validates, the GTIN-8/12/13 spellings of one number are equal to their zero-padded GTIN-14 (GTINs are comparable), and a single wrong digit is always caught by  |
| `TestGS1SSCCCheckDigitProp` | `internal/domain/catalog` | TestGS1SSCCCheckDigitProp: NewSSCC appends the check digit that ParseSSCC accepts, and a single wrong digit is always caught. |
| `TestFeedApplyModelProp` | `internal/domain/feed` | TestFeedApplyModelProp checks Apply against the documented rules for random worlds and feeds: a refused feed changes nothing; an applied one changes exactly the listings the model names, with the counters, the changed set and the  |
| `TestNewSubmissionProp` | `internal/domain/feed` | TestNewSubmissionProp: an accepted submission has unique listings, no more than MaxLines, at least one line when partial, and owns its lines (changing the caller's slice afterwards does not change it). |
| `TestListingModelProp` | `internal/domain/listing` | Wave 2 (rewritten): an independent model (state, reason, the four availability fields, version) predicts every return value, error and event of Create / ApplyAvailability / ZeroOut / Restock / Suppress / Restore / Reconcile, legal and illegal; refusals change nothing; every step round-trips Snapshot/Restore; a corrupt action breaks one Restore invariant at a time. `...Coverage` twin. |
| `TestRestockOrderDoesNotChangeTheTotalProp` | `internal/domain/listing` | TestRestockOrderDoesNotChangeTheTotalProp: a restock is a delta (ADR 0015), so the quantity is the sum of the restocks whatever the order they arrive in. |
| `TestCatalogItemModelProp` | `internal/domain/catalog` | Wave 2: one item through DeclarePackLevel / RetirePackLevel / Discontinue against a model of ADR 0006 and A3 (check order, chain, supersession in one version, in-place dims, identical no-op, held GTINs, DISCONTINUED); exact events; `Packaging()` order; RestorePackaged round trip; corrupt rows. `...Coverage` twin. |
| `TestFeedLifecycleModelProp` | `internal/domain/feed` | Wave 2: one InventoryFeed through Resubmit / MarkApplied / MarkFailed / MarkSuperseded / Apply, legal and illegal for each state (G23, A11); snapshot, getters, the InventoryFeedApplied event, Restore round trip and one-invariant-broken rows. `...Coverage` twin. |
| `TestNodeStatusModelProp` | `internal/domain/nodestatus` | Wave 2: Observe against a model of A13 (older ignored, RETIRED terminal, repeated, changed, malformed), with the UTC-truncation boundaries (1ns before, 999ns after in another zone); Restore round trip and corrupt rows. `...Coverage` twin. |
| `TestSellerStatusModelProp` | `internal/domain/sellerstatus` | Wave 2: the same for the SellerStatusView (ADR 0013 rule 2). `...Coverage` twin. |
| `TestApplyInventoryFeedServiceModelProp` | `internal/application/usecases` | Wave 2: ApplyInventoryFeed over the memory adapters against a model of the stored feeds, every listing and the node marks; the feedId is the idempotency key (APPLIED/SUPERSEDED re-sent = ErrFeedAlreadyApplied and no event; FAILED re-sent = evaluated again); published CloudEvents decoded through the real Kafka encoder and `cloudevents.Decode` match the model in type, subject, order, count and quantity. `...Coverage` twin. |
| `TestFeedIdempotencyKeyModelProp` | `internal/adapters/inbound/http` | Wave 2: POST /inventory-feeds through the real router and the real Idempotency-Key middleware (memPool) over the memory store: a 2xx is always held under its key, a 5xx never; a held key replays the identical status and body with `Idempotency-Replayed: true` and writes nothing; another body under a held key is 409 `idempotency-key-reused` and writes nothing; missing/overlong/non-ASCII keys are 400 and leave no row. `...Coverage` twin. |

## Model-based coverage

Classes follow the fleet rule (A stateful aggregate, B pure policy/value object, C projection, D untrusted-input
decoder, E nothing to test). Every class-A package has a model-based rapid test with illegal commands, exact event
postconditions, a Snapshot/Restore invariant and a generator-coverage twin (`TestProp...Coverage`: every action ran,
every state and outcome was reached, stable at rapid's default 100 checks: each twin was run 300-500 times in a row).

| Package | Class | Model-based / property tests | Notes |
|---|---|---|---|
| `internal/domain/catalog` | A (CatalogItem + pack levels) | `TestCatalogItemModelProp` (new) | Generator builds the chain EACH -> PALLET and injects at most ONE fault per declaration, so every check of ADR 0006 is reached; Discontinue is weighted down (DISCONTINUED is absorbing). B/D parts: `TestGS1*Prop`, `FuzzParsePackLevel`, `FuzzParseGTINRejectsVariableMeasure` (wave 1). |
| `internal/domain/feed` | A (InventoryFeed) | `TestFeedLifecycleModelProp` (new), `TestFeedApplyModelProp` (wave 1, one-shot Apply model), `TestNewSubmissionProp` | |
| `internal/domain/listing` | A (Listing) | `TestListingModelProp` (upgraded) | Wave 1 read its oracle back from the aggregate (`cur := h.l.Availability()`), checked only event version/subject, had no coverage twin and no corrupt-row check: the model now keeps its own fields and builds the exact events. |
| `internal/domain/nodestatus` | A (event-fed view with a command and Snapshot/Restore) | `TestNodeStatusModelProp` (new) | A read model by name, but `Observe` is a command with ordering rules, so it gets the class-A treatment. |
| `internal/domain/sellerstatus` | A (same shape) | `TestSellerStatusModelProp` (new) | |
| `internal/domain/shared` | B (id/text grammar, UTC) | `FuzzValidIDMatchesItsDocumentedGrammar` (reference oracle), `FuzzValidTextRules`, `FuzzUTCIsCanonical` (wave 1) | Already covered well; nothing added. |
| `internal/domain/shared/gs1` | B/D | template tests + `FuzzParseScan` | Byte-identical to the harness template; GTIN/SSCC properties live in `catalog`. |
| `internal/application/usecases` | application service | `TestApplyInventoryFeedServiceModelProp` (new), `TestListListingsKeysetPaginationProp` (wave 1) | ApplyInventoryFeed is the main write use case. |
| `internal/adapters/inbound/http` | D + Idempotency-Key | `TestFeedIdempotencyKeyModelProp` (new) + wave-1 fuzz | The Idempotency-Key guard lives in the REST adapter, so the key-replay model test lives there. |

## Not covered, and why

- Consumers' node/seller/received-stock/return use cases: example and BDD tests plus the wave-1 consumer fuzz targets; the domain rules they call are model-tested above.
- Projector replay and database-backed behaviour: integration tests (testcontainers) cover them.

## Findings

- decodeJSON and the A2A decodeStrict accepted a body with a stray closing bracket (`{}}`): `dec.More()` is false before `}` / `]`; fixed (second token must be EOF), seeds in the fuzz targets.
- Wave 2: `catalog.RestorePackaged` dropped identifiers.gtin from `Spec()`: an item created with a GTIN and loaded again returned `Spec().GTIN` zero while `GTIN()` kept it, so Restore(Snapshot(x)) was not x (found by `TestCatalogItemModelProp` on its first run). Pure fix in its own commit (no caller reads `Spec().GTIN`; views use `GTIN()`), regression `TestRestoreKeepsTheGTINInTheSpec`.

## Observations (documented behaviour, not changed)

- Kafka consumers: with never-failing use cases every `HandleMessage` outcome is `nil` (not a CloudEvent, unhandled type, applied) or an error wrapping `errPoison` (a handled type whose payload can never be applied; dead-lettered without retry). No other (retryable) error is possible without a failing use case, so the fuzz oracle allows exactly `nil` and `errPoison`.
- `internal/domain/shared/gs1` is a byte-identical copy of the harness template (`TestPackageIsByteIdenticalToTemplate`), so the GTIN/SSCC round-trip and check-digit properties live in `internal/domain/catalog` (`gs1_prop_test.go`); the template's own `FuzzParseScan` already covers the scan parser.
- Whitespace-only input to `decodeStrict` is the documented "absent arguments = `{}`" case; the oracle allows it.
- O-W2-1 (OPEN DECISION): `RetirePackLevel` retires a pack level of a DISCONTINUED item (version bump + `CatalogItemPackLevelRetired`), while `DeclarePackLevel` refuses any packaging change on it with `ErrIllegalTransition` and documents "A DISCONTINUED item takes no packaging change". The model pins today's behaviour (retire works after discontinue); refusing it would add a 409 to `POST .../retirements`, a contract change for the owner.
- O-W2-2: retiring a child level does not cascade: an active parent keeps naming the retired child, and a later in-place redeclaration of the parent's dimensions deliberately skips the chain-order check (`ErrPackLevelOrder` is ignored in `redeclare`). The model follows that rule.
- O-W2-3: `InventoryFeed.MarkApplied` trusts the counters of its `Result` (it does not check them against the line count), while `Restore` refuses inconsistent counters. Only `Apply` produces a `Result`, so the lifecycle model draws exactly the counters `Apply` can produce (every line applied or stale, zeroing only for a full feed).
- O-W2-4: a pack level may be declared with the item's own identifiers.gtin (`gtinFree` excludes the same item and the domain only checks the pack levels); read as the intended EACH = item GTIN case, not changed.

## Mutation check

Each property was checked by breaking the code under test and seeing it fail (rapid shrank the counterexample), then reverting: Listing stale guard, restock overflow guard, restock provenance rule, Reconcile/Restore DISCONTINUED finality, Suppress precedence, feed zero-omitted node filter, feed negative-quantity validation, partial feed zeroing, duplicate lines, submission aliasing, keyset cursor, variable-measure GTIN rejection, pack-level parse, id grammar, UTC truncation, consumer poison classification, `linesPresent`, MCP URI slash rule, MCP error classification, A2A validation mapping.

Wave 2 hand mutations (each applied with `go test -overlay`, the worktree untouched; all 15 KILLED with a shrunk
counterexample): nodestatus RETIRED terminal rule; sellerstatus equal-instant observation ignored; feed Resubmit may
change the node; MarkFailed accepting any cause; Apply ignoring an asOf mismatch; listing restock stamping an equal
instant; Reconcile keeping a higher reason instead of handing over; a ListingSuppressed header not in UTC; catalog
redeclare refusing a retired child; RetirePackLevel forgetting retired history; supersession leaving RetiredAt zero;
ApplyInventoryFeed superseding an equal asOf; InventoryFeedApplied published before the listing events; the
Idempotency-Key fingerprint ignoring the body; a replay without `Idempotency-Replayed`.

- cloudevents.Decode tolerates member order and numbers beyond float64 inside `data` (harness-template decision 0003): the SDK failed the envelope, dropped the members after `data` or cut `data` short, so a valid event was rejected as not-a-CloudEvent. `cloudevents_order_test.go` pins it.
