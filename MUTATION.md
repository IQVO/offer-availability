# MUTATION.md — mutants gremlins reports that tests cannot kill

Measured 2026-11-15 with gremlins v0.6.0 (`make mutation-full`, then `make mutation`).
Nothing here is silenced by configuration; each entry is a mutant that stays LIVED.
Because of the one below, `catalog` measures 98.95% efficacy, so the efficacy gate in
`.gremlins.yaml` is 98 (gremlins fails at or below the threshold) instead of 99.

## Equivalent (LIVED)

| Package | File:line | Mutator | Why it is equivalent |
|---|---|---|---|
| catalog | packaging.go:195:8 | CONDITIONALS_NEGATION (`d > 0` -> `d <= 0` in `checkDims`) | The loop counts the non-zero dimensions in `set` and the next check is `set != 0 && set != len(dims)`. The mutant counts the zero dimensions instead (negative values already returned above), which is `len(dims) - set`; that condition is symmetric under `set -> len(dims) - set`, so every input gets the same verdict and the same error. |

## Mutation on PRs, per package (wave 2, model-based tests)

`mutation-fast` (CI) and `make mutation` already loop gremlins over EVERY `internal/domain/<pkg>` (the
`./internal/domain/*/` glob, so a new package is gated the moment it exists), with `timeout-minutes: 30` and the
plain-number thresholds of `.gremlins.yaml` (efficacy 98, mutant-coverage 99: not quoted, so the gate is live). Every
package is class A or B and every one passes, so nothing is left out of the loop; ci.yml and the Makefile needed no
change. Measured 2026-12-19 with gremlins v0.6.0, a private GOCACHE and `go clean -testcache` first, per package
exactly as CI runs it; "before" on a copy of origin/develop, "after" on the wave-2 branch:

| Package | Class | Before: killed / lived / not covered (efficacy, coverage) | After | In the PR loop |
|---|---|---|---|---|
| catalog | A | 94 / 1 / 0 (98.95%, 100%) | 94 / 1 / 0 (98.95%, 100%) | yes |
| feed | A | 67 / 0 / 0 (100%, 100%) | 67 / 0 / 0 (100%, 100%) | yes |
| listing | A | 56 / 0 / 0 (100%, 100%) | 56 / 0 / 0 (100%, 100%) | yes |
| nodestatus | A | 15 / 0 / 0 (100%, 100%) | 15 / 0 / 0 (100%, 100%) | yes |
| sellerstatus | A | 8 / 0 / 0 (100%, 100%) | 8 / 0 / 0 (100%, 100%) | yes |
| shared (incl. gs1) | B | 187 / 0 / 0 (100%, 100%) | 187 / 0 / 0 (100%, 100%) | yes |

The numbers did not move because the example tests already killed every killable mutant; the model tests add the
cases gremlins' operators cannot express (illegal sequences, ordering, exact events, round trips), each proven by a
hand mutation (PBT.md, "Mutation check"). The one survivor is the equivalent mutant above; thresholds unchanged.
