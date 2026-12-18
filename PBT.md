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
| `TestListingModelProp` | `internal/domain/listing` | TestListingModelProp drives a Listing through random Create + ApplyAvailability / ZeroOut / Restock / Suppress / Restore / Reconcile sequences against the model above. |
| `TestRestockOrderDoesNotChangeTheTotalProp` | `internal/domain/listing` | TestRestockOrderDoesNotChangeTheTotalProp: a restock is a delta (ADR 0015), so the quantity is the sum of the restocks whatever the order they arrive in. |

## Not covered, and why

- Aggregates and consumers not listed above have example and BDD tests only; they are the next targets.
- Projector replay and database-backed behaviour: integration tests (testcontainers) cover them.

## Findings

- decodeJSON and the A2A decodeStrict accepted a body with a stray closing bracket (`{}}`): `dec.More()` is false before `}` / `]`; fixed (second token must be EOF), seeds in the fuzz targets.

## Observations (documented behaviour, not changed)

- Kafka consumers: with never-failing use cases every `HandleMessage` outcome is `nil` (not a CloudEvent, unhandled type, applied) or an error wrapping `errPoison` (a handled type whose payload can never be applied; dead-lettered without retry). No other (retryable) error is possible without a failing use case, so the fuzz oracle allows exactly `nil` and `errPoison`.
- `internal/domain/shared/gs1` is a byte-identical copy of the harness template (`TestPackageIsByteIdenticalToTemplate`), so the GTIN/SSCC round-trip and check-digit properties live in `internal/domain/catalog` (`gs1_prop_test.go`); the template's own `FuzzParseScan` already covers the scan parser.
- Whitespace-only input to `decodeStrict` is the documented "absent arguments = `{}`" case; the oracle allows it.

## Mutation check

Each property was checked by breaking the code under test and seeing it fail (rapid shrank the counterexample), then reverting: Listing stale guard, restock overflow guard, restock provenance rule, Reconcile/Restore DISCONTINUED finality, Suppress precedence, feed zero-omitted node filter, feed negative-quantity validation, partial feed zeroing, duplicate lines, submission aliasing, keyset cursor, variable-measure GTIN rejection, pack-level parse, id grammar, UTC truncation, consumer poison classification, `linesPresent`, MCP URI slash rule, MCP error classification, A2A validation mapping.
