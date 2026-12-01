# Kenya Maps

Kenya Maps serves self-hosted routing, travel-time matrices, GPS trace matching,
place search and reverse geocoding. Consumer applications use a versioned JSON API
or the dependency-free Go client. A separate static endpoint serves MapLibre
styles and PMTiles archives. Geographic data builds run ahead of deployment.

| Capability | Component |
| --- | --- |
| Road routing, directions, matrices and matching | Valhalla 3.9.3 |
| Autocomplete and reverse geocoding | Photon 1.3.0 with embedded OpenSearch |
| Streets, places, buildings, waterways and parks | Planetiler 0.10.2 and OpenStreetMap |
| Vector map delivery | PMTiles over HTTP range requests |
| Application integration | Go client and authenticated `/v1` HTTP API |

## Deploy a release

Use a workstation or build runner with Docker, Bash, `curl` and `zstd` to
prepare data. The serving host needs Docker with the Compose plugin. Pick an
immutable release name and get a dated [Geofabrik Kenya extract](https://download.geofabrik.de/africa/kenya.html)
and, for search, a compatible [Kenya Photon export](https://download1.graphhopper.com/public/africa/kenia/index.html).
Record the SHA-256 of each verified download in your release records.

```sh
export MAPS_PUBLIC_BASE_URL=https://maps.example.org/basemaps/kenya-2026-12-01
bash scripts/build-release.sh kenya-2026-12-01 \
  /data/kenya.osm.pbf VERIFIED_OSM_SHA256 \
  /data/photon-dump-kenia.jsonl.zst VERIFIED_PHOTON_SHA256
```

Omit the final two arguments for routing and tiles alone. The builder pins
images and the timezone archive, verifies checksums and installs the release
under `artifacts/` once all steps succeed. Set `MAPS_ARTIFACT_ROOT` to choose the
output filesystem. For an offline build with the images already loaded, set
`MAPS_TIMEZONE_ARCHIVE` to the verified timezone archive. Its version and digest
are in the build script. If the Photon image is already built locally, the
Docker build cache can reuse the verified JAR.

Copy the release to the serving host. Verify its immutable artifacts with
`sha256sum -c SHA256SUMS` from the release directory. Set the runtime variables
in a copy of [deploy/.env.example](deploy/.env.example).

```sh
umask 077
mkdir -p deploy/secrets
openssl rand -hex 32 > deploy/secrets/api-token
cp deploy/.env.example deploy/.env
```

Set `MAPS_RELEASE_DIR` and `MAPS_TOKEN_FILE` to absolute paths and set
`MAPS_UID` and `MAPS_GID` to a dedicated service account that can read the token
and routing data and write the Photon index. Use `MAPS_PHOTON_URL=http://photon:2322`
when enabling search.

```sh
docker compose --env-file deploy/.env -f deploy/compose.yaml --profile search up --build -d --wait
```

For a release built without search, leave `MAPS_PHOTON_URL` empty and run Compose
with the default profiles. Compose binds the API to loopback port 8086 and the
public map artifacts to loopback port 8087. Publish them through TLS
termination on the host. Proxy the path configured in `MAPS_PUBLIC_BASE_URL`
to the root of the tiles service, or publish the files in `public/` at that URL
using storage that supports HTTP ranges. Serve both files on the same origin.
The web style uses local glyph generation in MapLibre GL JS 5.11 or later.
Clients that need glyph tiles can supply a glyph URL in their style.
Keep the router and geocoder on the internal Docker network. Use a private
TLS endpoint for the authenticated Maps API when applications connect remotely.

Both services use a separate data release from the binaries. Make each public
archive available at its versioned URL until clients have switched to the next
style. Keep the previous release for rollback and update the pointer
`MAPS_RELEASE_DIR` when switching runtime containers. Photon writes to its
embedded index directory during serving. Prepare its replacement index in a new
release and let a single Photon process own each live index.

## API

Each `/v1` endpoint takes a JSON body and an `Authorization: Bearer` header.
`GET /healthz` reports the process status. `GET /readyz` checks Valhalla and, if
configured, Photon. Both health endpoints respond with 204 when healthy.

| Method and path | JSON request | Result |
| --- | --- | --- |
| `POST /v1/route` | `waypoints`, optional `profile`, `include_directions`, `depart_now` | Travel time, distance and legs with polyline6 geometry |
| `POST /v1/matrix` | `sources`, `targets`, optional `profile` | Source-by-target rows with null for unreachable pairs |
| `POST /v1/match` | `trace`, optional `profile` | Route aligned to nearby road edges |
| `POST /v1/search` | `query`, optional `near` and `limit` | A list of matching places |
| `POST /v1/reverse` | A `Point` | The closest place returned by the search index |

Points are `{"lat":-1.29,"lon":36.82}` in WGS84 degrees. Distances are metres
and durations are seconds. The default profile is `auto`. Other profiles are
`motorcycle`, `motor_scooter`, `truck`, `bicycle` and `pedestrian`. Requests
are limited to 16 waypoints, 100 matrix pairs, 256 trace points and 10 search
results. The service returns `{"code":"..."}` for invalid input (400), missing or
invalid token (401), unavailable results (404), oversized requests (413),
unsupported media type (415), overload (429), unconfigured search (501) and
upstream failures (503). An empty search is a successful empty array.

```go
import (
    "time"
    maps "github.com/mwangigitau/kenya-maps"
)

client, err := maps.NewClient(maps.Config{
    BaseURL: baseURL,
    Token: token,
    Timeout: 2 * time.Second,
})
if err != nil {
    return err
}
route, err := client.Route(ctx, maps.RouteRequest{
    Profile: maps.Auto,
    Waypoints: []maps.Point{{Lat: -1.2921, Lon: 36.8219}, {Lat: -1.2864, Lon: 36.8172}},
})
```

Use `errors.Is` with `ErrNoResult`, `ErrBusy`, `ErrNotConfigured` and
`ErrUnavailable` to choose the fallback in your application. The SDK reuses
connections, sets timeouts and disables redirects. Serve bearer tokens from a
secret manager or an access-restricted file. Authenticate and scope users in the
application before sharing their coordinates with the maps service.

## Operations

- The 4 GiB serving profile starts with one Valhalla worker, four concurrent
  API calls and a 768 MiB Photon Java heap. Its configured container memory
  limits sum to 3,296 MiB with search enabled. Size from measured peak usage and
  latency with your routes, matrices and autocomplete load. Track cgroup
  `memory.events` for OOM kills and test cold starts and data replacement.
- Measure travel time against observed trips by vehicle class and time of day.
  A routing ETA excludes dispatch wait, packing and handoff. Live or historical
  traffic requires compatible Valhalla traffic data tied to the deployed graph.
- This service receives opaque tokens and location inputs. Restrict access to
  deployment secrets, disable body logging at TLS termination and send no patient
  or order identifiers in maps calls. Persist delivery state and authorization in
  the application that owns them.
- Keep the OpenStreetMap attribution visible on maps. Confirm the data licence
  obligations when publishing an extract or derivative database.
  [OSM copyright and licence](https://www.openstreetmap.org/copyright)

## Verify source changes

```sh
go vet ./...
go test -race ./...
go build ./...
bash -n scripts/build-release.sh
docker compose --env-file deploy/.env.example -f deploy/compose.yaml --profile search config --quiet
```

For a serving check, verify a known route and its matrix, fetch a known place
from Photon, request `Range: bytes=0-126` on the PMTiles URL and expect HTTP 206.
Test the same route and search at your intended concurrency before promoting
the release. Check that only the configured loopback ports are published.

## Kenya release verification

On 1 December 2026, the build pipeline processed the full Geofabrik Kenya
extract and the dated Kenya Photon export. The routing archive was 289 MiB and
the PMTiles archive was 352 MiB on disk. All generated routing and basemap
checksums passed. The serving check returned a 483 km Nairobi–Mombasa route, a
Nairobi road route and matrix, Kenyan forward and reverse search, and HTTP 206
for a PMTiles range.

A local sample of 120 mixed route, matrix and search requests with four
concurrent callers recorded 70.9 ms p95 and 25.7 ms median latency. The sum of
individual container cgroup memory peaks was approximately 480 MiB. The
containers recorded zero restarts or out-of-memory kills. This sample used the
runtime limits in the Compose file on a shared development host. Use a sustained
load test on the target VPS to measure production capacity.
