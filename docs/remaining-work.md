# Remaining work and known limitations

Last reviewed: 2026-12-07. This is the single inventory of everything that is
**not done yet**, plus limitations that are permanent by design. Items are
grouped by *why* they are open:

- **Decision** — needs a maintainer/product choice before work can start.
- **Host evidence** — can only be demonstrated on a real serving host or
  during a specific release; not a code defect.
- **Data work** — needs curated geographic data or field verification.
- **By design** — a documented constraint, listed so it is tracked rather
  than rediscovered. Not planned unless the design changes.

When an item is completed, delete it from this file in the same commit (or
mark the section historic) so the inventory stays trustworthy.

## 1. CI, packaging, and release automation

CI today (`.github/workflows/ci.yml` + nightly `stress.yml`) runs unit/race
tests, vet/gofmt, govulncheck, cross‑compilation, SDK tests, Python wheel and
`npm pack` packaging smokes, and both Docker image builds. Still missing:

| Item | Type | Done when |
| --- | --- | --- |
| No published artifacts: cross‑built binaries are discarded; there is no tag/release workflow, binary checksums, or signing (e.g. cosign) | Decision | A release workflow publishes versioned binaries + `SHA256SUMS` on tags, using SHA‑pinned actions and least‑privilege permissions |
| No registry publishing for the Python (`kenya-maps`) or TypeScript (`@kenya-maps/sdk`) packages; both are built and smoke‑tested in CI but never uploaded | Decision | Maintainer chooses registries/accounts/secrets and an automation cadence |
| No live‑provider integration tests: Valhalla/Photon are stubbed in CI; provider contract drift is caught only by the fixture‑based `scripts/verify-kenya-quality.py` | Host evidence | A staging job (or release‑time run) executes the smoke script against real engines with a real Kenya release |
| No sustained load/soak test in CI; nightly fuzz + repeated race runs stress correctness, not capacity or latency under load | Host evidence | A target‑host load run (routing+matrix+snapping mixed) records p95, 429 rate, memory, and OOM events per release; see `docs/ride-hailing-readiness.md` |
| Test matrices are narrow: tests execute on Linux only (windows/darwin are compile‑only); Python runs on 3.12 only although `requires-python >= 3.9`; Node runs on 24 only although `engines >= 22` | Decision | Matrix extended (e.g. Python 3.10/3.11/3.13, Node 22) or support claims narrowed in package metadata |
| TypeScript is never typechecked: Node strips types without checking them, there is no `tsconfig`, and `package.json` exports raw `./index.ts` with no `types` condition | Decision | A pinned `tsc --noEmit` step runs in CI, or the limitation is accepted in `docs/sdks.md` |
| Lint coverage is thin: Go gets `gofmt` + `go vet` only (no golangci‑lint/staticcheck); Python has no ruff/mypy; shell has `bash -n` only (no shellcheck); Dockerfiles have no hadolint; workflows have no actionlint | Decision | Chosen linters are pinned in CI with an agreed rule set |
| No coverage threshold: coverage is reported (~74–90% per package, 0% for the example) but never gated | Decision | A floor is agreed and enforced, or reporting‑only is accepted |
| OpenAPI drift is unchecked: CI validates JSON syntax of `docs/openapi.json`/`deploy/style.json` but not that schemas/routes still match the server; the per‑operation `404` responses also do not model the generic `not_found` problem | Data work (docs) | A drift check (or generated contract test) compares OpenAPI to the mux routes and shared problem codes |
| `scripts/build-release.sh` is syntax‑checked only in CI; a full release build needs multi‑hundred‑MiB inputs and network/registry access | Host evidence | Release builds are exercised on a build host per data release (already the documented operator flow) |
| Building the Photon image in CI downloads the Photon JAR from GitHub (SHA‑256 pinned); an upstream outage or URL change would fail CI unrelated to a PR | By design | Accepted flake risk, or the JAR is mirrored to a controlled registry |
| No `CODEOWNERS`, no Dependabot; SHA‑pinned actions are updated manually | Decision | Add ownership/automation if the maintainer team wants it |
| Branch protection / required checks are GitHub settings, not repo files, so they cannot be audited from this repository | Decision | Maintainer confirms required checks on the hosted repo |

## 2. Per‑release operator gates (host evidence, not code)

`docs/audit-checklists/RELEASE_GATE.md` is intentionally unsigned: every item
must be re‑demonstrated for each release with reviewer, date, and commit SHA.
Outstanding classes of evidence:

- Serving‑host state: token file is `0600` and owned by `MAPS_UID`; ports bound
  to loopback behind TLS termination; `sha256sum -c SHA256SUMS` passes on the
  host; PMTiles range request returns HTTP 206 through the deployed proxy.
- A fresh immutable data release built and verified on the build host (the
  2026‑12‑01 verification recorded in the README is historic, not transferable
  to future releases).
- Rollback rehearsal: prior release directory kept intact and re‑pointable;
  Photon directories are never shared between two containers.
- The verification command list in the release gate should be kept in sync
  with CI (it predates the gofmt/fuzz/benchmark/Docker‑build gates).

## 3. Geographic data quality (data work)

From `docs/ride-hailing-readiness.md`, `docs/routing-quality.md`, and
`docs/geocoding-quality.md`:

| Item | Done when |
| --- | --- |
| No curated, licensed/surveyed vehicle‑entrance (pickup) dataset exists; the bundled Nairobi fixture is an unverified smoke example, and `POST /v1/snap` returns a geometric road candidate — not a verified entrance, and not a guarantee that stopping is legal | A versioned entrance dataset with provenance exists beside releases and is used to score snap accuracy |
| No search‑quality benchmark corpus (multiple counties, abbreviations, estate names, misspellings, landmarks, duplicate names) with top‑1/top‑3 and no‑result rates by category/language | Corpus exists and Photon ranking is measured against it before quality claims are made |
| Reverse‑geocode label quality at real pickup points is unchecked (nearby POI vs. actual address ambiguity) | Field checks at representative pickup points are recorded |
| Structured geocoding has no hard quality gate: the smoke fixture lacks verified address components | A separately curated address corpus gates street/house‑number coverage |
| ETA calibration is unmeasured: no peak/off‑peak origin–destination comparison, ETA error by trip length, or per‑profile accuracy record | Observed trip times are compared against static ETAs and error is published per release |
| No historical speed profiles and no live‑traffic feed integration; ETAs are static estimates and must not be described as live | A licensed, recent traffic source is integrated with a tested fallback, or the limitation stays documented |
| Browser integration is unverified end‑to‑end: the smoke script checks services and PMTiles headers, not MapLibre rendering, attribution visibility, label legibility, or pin persistence from a real app origin | A manual/staging browser checklist passes from the consuming app's origin |

## 4. Known limitations by design

These are constraints, not defects; they are listed so consumers do not have
to rediscover them:

- **Kenya data only.** SDKs accept any valid WGS84 coordinate; points outside
  the Kenya extract return `no_result`/unavailable from the engines rather
  than a client validation error. There is no "swapped lat/lon" detection —
  swapped Kenyan coordinates are usually still in‑range ocean/land elsewhere.
- **Static routing semantics.** Alternates are supported only for static
  two‑waypoint routes (not with intermediate stops or `depart_now`), per
  Valhalla. Trace‑matching "alternates" are disconnected fragments, not
  alternative routes, and are not exposed as such.
- **Hard resource bounds** (abuse/DoS controls, not bugs): 16 waypoints, 100
  matrix pairs, 256 trace points, 10 places, 32 KiB requests, 2 MiB responses,
  10‑result caps, 50 km reverse radius, 1 km snap tolerance.
- **Centroid results.** Geocode/reverse results are feature points (possibly
  building/neighbourhood centroids); `distance_meters` is straight‑line, not
  walking/driving distance or certainty.
- **Single shared bearer token.** There are no per‑user accounts, quotas, or
  rate limits; admission control is one global concurrency semaphore (429
  `busy`). TLS termination is the host reverse proxy's job, not bundled.
- **No metrics endpoint.** Operations rely on structured logs, `/readyz`, and
  container cgroup counters; there is no Prometheus‑style `/metrics`.
- **SDK asymmetries.** Python has no caller‑cancellation API (timeout only);
  TypeScript caller aborts surface as error code `aborted`; Go treats a nil
  context as `context.Background()`. Wire format is canonical in all three
  SDKs (forgiving spellings are normalized client‑side only).
- **Language availability** depends on the deployed Photon index; the wire
  format accepts only two‑letter lowercase codes (SDKs normalize locales such
  as `en-US` before sending).
- **Consumer‑app scope.** Driver availability, matching, trip state, fares,
  geofences, and payments are explicitly out of scope (see ride‑hailing
  readiness guide).

## 5. Documentation maintenance

- `docs/audit-checklists/RELEASE_GATE.md` verification commands and
  `skills/kenya-maps/SKILL.md` step 6 lag the current CI (gofmt gate, fuzz,
  benchmarks, Docker image builds, packaging smokes) — update both when CI
  changes.
- This file replaces scattered "remaining" notes; when consolidating future
  gaps, add them here **and** keep the owning guide (routing/geocoding/
  deployment) as the detailed source of truth.
