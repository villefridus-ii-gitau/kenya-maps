# Kenya Maps

Kenya Maps serves self-hosted routing, travel-time matrices, GPS trace matching,
road snapping, place search, structured address geocoding, and reverse geocoding
backed by OpenStreetMap data. Consumer
applications connect over a versioned, Bearer-authenticated JSON HTTP API or
using the zero-dependency Go, TypeScript, and Python SDKs. A separate static
endpoint serves MapLibre GL styles and PMTiles vector basemaps over HTTP range
requests. Geographic data builds run offline or ahead of deployment into
checksummed immutable releases.

| Capability | Component |
| --- | --- |
| Road routing, alternate routes, turn-by-turn directions, matrices, trace matching, and road snapping | Valhalla 3.9.3 |
| Place autocomplete, structured and bounding-box search, and radius-based reverse geocoding | Photon 1.3.0 with embedded OpenSearch |
| Streets, places, buildings, waterways, and parks | Planetiler 0.10.2 and OpenStreetMap |
| Vector basemap delivery | PMTiles over HTTP 206 range requests (Nginx unprivileged) |
| Application integration | Authenticated `/v1` HTTP API + zero-dependency Go, TypeScript, and Python SDKs |

## Quick start (Go SDK)

The module path is `github.com/villefridus-ii-gitau/kenya-maps` (Go 1.25+, zero external
dependencies, `CGO_ENABLED=0` portable across Linux, macOS, and Windows).

```go
import (
	"context"
	"errors"
	"os"
	"time"

	maps "github.com/villefridus-ii-gitau/kenya-maps"
)

token, err := maps.LoadToken(os.Getenv("MAPS_TOKEN"), os.Getenv("MAPS_TOKEN_FILE"))
if err != nil {
	return err
}

client, err := maps.NewClient(maps.Config{
	BaseURL: baseURL, // HTTPS required; loopback HTTP allowed; private/internal HTTP opt-in via AllowPrivateHTTP
	Token:   token,
	Timeout: 2 * time.Second,
})
if err != nil {
	return err
}

route, err := client.Route(ctx, maps.RouteRequest{
	Profile:           maps.Auto,
	Waypoints:         []maps.Point{{Lat: -1.2921, Lon: 36.8219}, {Lat: -1.2647, Lon: 36.8019}},
	IncludeDirections: true,
})
if errors.Is(err, maps.ErrNoResult) {
	// Pin is not routable on the road network; fall back or prompt user.
}
```

Use `errors.Is` with `ErrInvalidInput`, `ErrUnauthorized`, `ErrNoResult`,
`ErrBusy`, `ErrNotConfigured`, and `ErrUnavailable` to choose application
fallbacks. The root package also exports `KenyaBounds`, `LoadToken`,
`HaversineMeters`, and `DecodePolyline6` (and mirrors the facade at
`github.com/villefridus-ii-gitau/kenya-maps/sdk/go`).

Client methods forgive common spelling mistakes before sending: profiles
accept case/whitespace variants and synonyms (`"car"`/`"driving"` → `auto`,
`"motorbike"` → `motorcycle`, `"scooter"` → `motor_scooter`, `"lorry"` →
`truck`, `"bike"`/`"cycling"` → `bicycle`, `"walk"`/`"walking"` →
`pedestrian`; see `Profile.Normalize`), languages accept locales (`"EN"`,
`"en-US"`, `"en_US"` → `"en"`; see `NormalizeLangCode`), layer names are
trimmed/lowercased, and country codes are uppercased. Everything else fails
with a typed error — never a panic: a nil `context.Context` is treated as
`context.Background()`, token files may carry a BOM or editor whitespace, and
structurally impossible success payloads surface as `ErrUnavailable`.

## Deploy a release

Use a workstation or build runner with Docker, Bash, `curl`, and `zstd` to
prepare immutable data artifacts. Obtain a dated
[Geofabrik Kenya extract](https://download.geofabrik.de/africa/kenya.html) and,
for place search, a compatible
[Kenya Photon export](https://download1.graphhopper.com/public/africa/kenia/index.html),
recording each verified SHA-256 checksum.

```sh
export MAPS_PUBLIC_BASE_URL=https://maps.example.org/basemaps/kenya-2026-12-01
bash scripts/build-release.sh kenya-2026-12-01 \
  /data/kenya.osm.pbf VERIFIED_OSM_SHA256 \
  /data/photon-dump-kenia.jsonl.zst VERIFIED_PHOTON_SHA256
```

Omit the final two arguments for routing and tiles without search. For fully
offline builds with container images preloaded, set `MAPS_OFFLINE=1` and
`MAPS_TIMEZONE_ARCHIVE=/path/to/timezones.zip`.

On the serving host, verify artifact integrity (`sha256sum -c SHA256SUMS`),
provision a 0600 bearer token owned by `MAPS_UID`, and start the stack:

```sh
umask 077
mkdir -p deploy/secrets
openssl rand -hex 32 > deploy/secrets/api-token
cp deploy/.env.example deploy/.env
docker compose --env-file deploy/.env -f deploy/compose.yaml --profile search up --build -d --wait
```

Compose binds the API to loopback `127.0.0.1:8086` and static basemap artifacts
to loopback `127.0.0.1:8087`, keeps Valhalla and Photon on an internal-only
Docker network, and enforces read-only root filesystems, dropped capabilities,
`no-new-privileges`, memory limits, and `pids_limit`. Publish both endpoints
through host TLS termination.

## API overview

All `/v1` endpoints require `Authorization: Bearer <token>` and
`Content-Type: application/json`. Health endpoints `GET /healthz` and
`GET /readyz` return HTTP 204 when healthy (readiness probes are coalesced and
short-cached to prevent DoS amplification into Valhalla/Photon).

| Method and path | Request fields | Result |
| --- | --- | --- |
| `GET /healthz` | — | HTTP 204 process liveness |
| `GET /readyz` | — | HTTP 204 when Valhalla (and Photon if enabled) pass `/status` |
| `POST /v1/route` | `waypoints`, optional `profile`, `include_directions`, `depart_now`, `alternates` | Best route and optional alternatives, with travel time, distance, and legs with `polyline6` geometry |
| `POST /v1/matrix` | `sources`, `targets`, optional `profile` | Source-by-target travel time matrix (`null` for unreachable pairs) |
| `POST /v1/match` | `trace`, optional `profile` | GPS trace snapped to road edges |
| `POST /v1/search` | `query`, optional `near`, `bbox`, `lang`, `limit` | Matching places array (empty array `[]` when no matches) |
| `POST /v1/reverse` | `Point` (`lat`, `lon`) | Closest place returned by Photon (`404 no_result` if none) |
| `POST /v1/geocode` | Address components (e.g. `locality`, `street`, `house_number`); optional `country_code`, `near`, `bbox`, `lang`, `layers`, `limit` | Ranked structured address candidates |
| `POST /v1/reverse-search` | `location`, optional `radius_meters`, `lang`, `layers`, `limit` | Nearby indexed candidates and straight-line distance |
| `POST /v1/snap` | `location`, optional `profile`, `max_distance_meters` | Candidate road coordinate and offset (`404 no_result` if none within tolerance) |

Coordinates use WGS84 decimal degrees (`{"lat":-1.2921,"lon":36.8219}`).
Distances are integer metres and durations are integer seconds. Supported
profiles are `auto` (default), `motorcycle`, `motor_scooter`, `truck`,
`bicycle`, and `pedestrian`. Hard bounds: 16 waypoints, 100 matrix pairs, 256
trace points, 10 search places, 32 KiB request bodies, and 2 MiB upstream
responses.

Road snapping does not verify a safe pickup entrance, and route durations are not
live-traffic ETAs with the standard data release. See the
[ride-hailing readiness guide](docs/ride-hailing-readiness.md) for a staging
test and the remaining data and operational requirements.

## Security, performance, and portability

- **Fail-closed transport**: All SDKs require HTTPS for remote endpoints, reject
  all HTTP redirects, strip cookies, cap response reads at 2 MiB, and redact
  URLs/queries from transport errors. Explicit `AllowPrivateHTTP` permits
  plaintext HTTP only for validated RFC 1918, CGNAT, ULA, or internal service
  hosts and explicitly blocks cloud IMDS link-local (`169.254.0.0/16`, `fe80::/10`).
- **Zero-downtime token rotation**: Supply `KENYA_MAPS_PREVIOUS_TOKEN_FILE` (or
  `KENYA_MAPS_PREVIOUS_TOKEN`) alongside the primary token; every configured
  token is evaluated in constant time without short-circuiting.
- **Privacy-safe telemetry**: Structured JSON logs record only `request_id`,
  `method`, `path`, `status`, and `duration_ms` — never coordinates, search
  queries, or bearer credentials. Panic recovery returns sanitized 500 JSON.
- **Strict request hygiene**: Duplicate JSON object keys, unknown fields,
  wrong media types, and oversized bodies are rejected; unknown paths and
  wrong methods return the JSON problem shape (`404 not_found`,
  `405 method_not_allowed`) instead of plain text. SDKs validate argument
  types at runtime so JS/Python callers get typed errors, not `TypeError`s.
- **Portability**: Zero external Go, TypeScript, or Python SDK dependencies;
  `CGO_ENABLED=0` cross-compilation verified for Linux, macOS, and Windows.

## Documentation

| Document | Contents |
| --- | --- |
| [Architecture](docs/architecture.md) | System boundaries, security controls, privacy guarantees, and sizing |
| [OpenAPI contract](docs/openapi.json) | Machine-readable HTTP request and response schemas |
| [Geocoding quality](docs/geocoding-quality.md) | Structured address and nearby-place behavior, biases and limits |
| [Routing quality](docs/routing-quality.md) | Alternate routing, road snapping, and pickup limitations |
| [Ride-hailing readiness](docs/ride-hailing-readiness.md) | Repeatable Nairobi verification and remaining production gates |
| [API and CLI reference](docs/api-and-cli.md) | Endpoints, status codes, headers, CLI subcommands, and env vars |
| [Deployment and operations](docs/deployment-and-operations.md) | Release builds, offline mode, token rotation, TLS, rollback, and licensing |
| [SDK guides](docs/sdks.md) | Go, TypeScript, Python, and MapLibre GL + PMTiles frontend setup |
| [Architecture decisions](docs/adr/README.md) | Recorded design decisions and invariants |
| [Release gate checklist](docs/audit-checklists/RELEASE_GATE.md) | Pre-release security and operational verification checklist |
| [Remaining work](docs/remaining-work.md) | Everything not yet done (CI/packaging gaps, data‑quality work, host‑evidence gates) and known limitations by design |

## Verify source changes

```sh
go mod verify
go mod tidy -diff
go vet ./...
go test -race -cover ./...
go build ./...
node --test sdk/typescript/index.test.ts
PYTHONPATH=sdk/python python3 -m unittest discover -s sdk/python/tests -v
python3 -m unittest discover -s scripts -p 'test_verify_kenya_quality.py' -v
bash -n scripts/build-release.sh && sh -n deploy/build-timezones.sh
docker compose --env-file deploy/.env.example -f deploy/compose.yaml --profile search config --quiet
```

## Kenya release verification

On 1 December 2026, the build pipeline processed the full Geofabrik Kenya
extract and the dated Kenya Photon export. The routing archive was 289 MiB and
the PMTiles archive was 352 MiB on disk. All generated routing and basemap
checksums passed. The serving check returned a 483 km Nairobi–Mombasa route, a
Nairobi road route and matrix, Kenyan forward and reverse search, and HTTP 206
for a PMTiles range.

A local sample of 120 mixed route, matrix, and search requests with four
concurrent callers recorded 70.9 ms p95 and 25.7 ms median latency. The sum of
individual container cgroup memory peaks was approximately 480 MiB, with zero
restarts or out-of-memory kills under the runtime Compose limits. Use a
sustained load test on the target host to size production capacity.

Keep the [OpenStreetMap copyright and licence](https://www.openstreetmap.org/copyright)
attribution visible on all rendered maps.
