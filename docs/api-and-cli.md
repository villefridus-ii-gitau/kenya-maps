# API and CLI Reference — Kenya Maps

## HTTP API

See the [OpenAPI contract](openapi.json) for machine-readable schemas.

Every response includes:

- `Cache-Control: no-store`
- `X-Content-Type-Options: nosniff`
- `X-Frame-Options: DENY`
- `Referrer-Policy: no-referrer`
- `Content-Security-Policy: default-src 'none'; frame-ancestors 'none'`
- `X-Request-Id` (echoed if caller supplies 1–64 chars of `[A-Za-z0-9._-]`,
  otherwise freshly generated)

All `/v1/*` endpoints require:

- `Authorization: Bearer <token>` (32–256 printable non-space ASCII bytes)
- `Content-Type: application/json`
- Body size ≤ 32 KiB, single JSON object, unknown fields rejected

### Health and readiness

| Endpoint | Auth | Response |
| --- | --- | --- |
| `GET /healthz` | None | `204 No Content` |
| `GET /readyz` | None | `204 No Content` when Valhalla (and Photon if configured) are healthy; `503 {"code":"unavailable"}` otherwise |

### Routing and geocoding endpoints

#### `POST /v1/route`
Computes road distance, travel time, legs, polyline6 shapes, and optional
turn-by-turn maneuvers.

```json
{
  "waypoints": [
    {"lat": -1.2921, "lon": 36.8219},
    {"lat": -1.2647, "lon": 36.8019}
  ],
  "profile": "auto",
  "include_directions": true,
  "depart_now": false,
  "alternates": 2
}
```

Limits: 2–16 waypoints. Set `alternates` to 1 or 2 to request up to that
many additional options, only with exactly two waypoints and `depart_now`
omitted or false. The best route remains at the top level; alternatives are
listed under the optional `alternates` response field. Fewer alternatives
may exist. Profiles: `auto`, `motorcycle`, `motor_scooter`,
`truck`, `bicycle`, `pedestrian`.

#### `POST /v1/matrix`
Computes an `M × N` source-by-target travel time matrix (`null` cells indicate
unreachable pairs).

```json
{
  "sources": [{"lat": -1.2921, "lon": 36.8219}],
  "targets": [{"lat": -1.2647, "lon": 36.8019}, {"lat": -1.3192, "lon": 36.9278}],
  "profile": "auto"
}
```

Limits: `len(sources) * len(targets)` between 1 and 100.

#### `POST /v1/match`
Snaps a GPS trace (`2–256` points) onto road network edges.

```json
{
  "trace": [{"lat": -1.2921, "lon": 36.8219}, {"lat": -1.2895, "lon": 36.8190}],
  "profile": "auto"
}
```

#### `POST /v1/search`
Searches places via Photon. Returns `[]` when no places match.

```json
{
  "query": "Westlands",
  "near": {"lat": -1.2921, "lon": 36.8219},
  "bbox": {"min_lon": 33.90, "min_lat": -4.72, "max_lon": 41.91, "max_lat": 5.51},
  "lang": "en",
  "limit": 5
}
```

Limits: 2+ runes, ≤ 480 UTF-8 bytes trimmed (≤ 512 raw bytes), no control
characters, `limit` 0–10 (default 5), optional `lang` 2-letter lowercase ISO
code.

#### `POST /v1/reverse`
Reverse-geocodes a single WGS84 `Point` to the nearest place (`404 no_result`
when none is found).

```json
{"lat": -1.2921, "lon": 36.8219}
```

#### `POST /v1/geocode`
Searches indexed addresses by component. Supply at least one of `region`,
`county`, `locality`, `postcode`, `district`, `house_number`, or `street`.
A component can contain at most 128 UTF-8 bytes. Optional `country_code` is
two ASCII letters; `near` biases results and `bbox` constrains them.

```json
{"country_code":"KE","locality":"Nairobi","street":"Kenyatta Avenue","limit":5}
```

Returns a ranked list, or `[]`. Optional `osm_key` and `osm_value` describe
the underlying feature when available. Does not guarantee a rooftop or an entrance.

#### `POST /v1/reverse-search`
Returns nearby indexed places and their straight-line `distance_meters`, or
`[]` if none qualify. Use `radius_meters` from 1 to 50,000 (omitted or 0
defaults to 500 m).

```json
{"location":{"lat":-1.2921,"lon":36.8219},"radius_meters":250,"limit":5}
```

Both new geocoders accept optional `lang` (two lowercase letters), `limit`
(0–10, default 5), and unique `layers` chosen from `house`, `street`,
`locality`, `district`, `city`, `county`, `state`, `country`, and `other`.

#### `POST /v1/snap`
Finds a profile-compatible road-edge candidate for a single location and
returns its `location` and integer `distance_meters`. Optional metadata:
`osm_way_id` and `side_of_street` (`left`, `right`, or `neither` relative
to the edge's direction). Use `max_distance_meters` from 1 to 1,000 (omitted
or 0 defaults to 100 m). No nearby candidate returns `404 no_result`.

```json
{"location":{"lat":-1.2921,"lon":36.8219},"profile":"auto","max_distance_meters":75}
```

A snap is not evidence that the road is an entrance or a legal stopping place.

### Error status codes

| HTTP status | `code` | Client sentinel |
| --- | --- | --- |
| 400 | `invalid_input` / `invalid_json` | `ErrInvalidInput` |
| 401 | `unauthorized` | `ErrUnauthorized` |
| 404 | `no_result` | `ErrNoResult` |
| 404 | `not_found` (unknown path) | `ErrUnavailable` |
| 405 | `method_not_allowed` (with `Allow` header) | `ErrUnavailable` |
| 413 | `request_too_large` | `ErrInvalidInput` |
| 415 | `json_required` | `ErrInvalidInput` |
| 429 | `busy` (`Retry-After: 1`) | `ErrBusy` |
| 501 | `not_configured` | `ErrNotConfigured` |
| 503 | `unavailable` | `ErrUnavailable` |
| 500 | `internal_error` | `ErrUnavailable` |

## CLI subcommands and environment variables

```sh
kenya-maps            # Start the HTTP API server
kenya-maps check      # Probe /readyz on KENYA_MAPS_LISTEN (exit 0 on 204)
kenya-maps health     # Probe /healthz on KENYA_MAPS_LISTEN (exit 0 on 204)
kenya-maps version    # Print build version
kenya-maps --help     # Show usage (also help / -h)
```

Misspelled subcommands print a `did you mean` suggestion. On startup the
server warns (names only, never values) about unrecognized `KENYA_MAPS_*`
variables with a closest-match hint, so a typo such as
`KENYA_MAPS_CONCURANCY` cannot silently do nothing. Trailing slashes on API
paths (`/v1/route/`) are tolerated; duplicate JSON object keys are rejected
as `invalid_json`.

| Variable | Default | Description |
| --- | --- | --- |
| `KENYA_MAPS_LISTEN` | `127.0.0.1:8080` | TCP host:port bind address |
| `KENYA_MAPS_TOKEN_FILE` | — | Path to 0600 file containing primary bearer token |
| `KENYA_MAPS_TOKEN` | — | Literal primary bearer token (mutually exclusive with `*_FILE`) |
| `KENYA_MAPS_PREVIOUS_TOKEN_FILE` | — | Optional secondary token file for zero-downtime rotation |
| `KENYA_MAPS_PREVIOUS_TOKEN` | — | Optional literal previous token (mutually exclusive with `*_FILE`) |
| `KENYA_MAPS_VALHALLA_URL` | (required) | Valhalla base URL |
| `KENYA_MAPS_PHOTON_URL` | — | Optional Photon base URL (unset returns 501 for search, geocode, reverse, and reverse-search) |
| `KENYA_MAPS_PRIVATE_HTTP` | `false` | Allow plaintext HTTP to validated private/internal engine hosts (`true/false`, `yes/no`, `on/off`, `1/0`) |
| `KENYA_MAPS_CONCURRENCY` | `8` | Max in-flight `/v1` calls (1–64) |
| `KENYA_MAPS_ENGINE_TIMEOUT` | `1500ms` | Per-upstream call timeout (`(0, 15s]`; a unit such as `ms`/`s` is required) |
| `KENYA_MAPS_SHUTDOWN_TIMEOUT` | `10s` | Graceful HTTP drain timeout (`(0, 60s]`) |
| `KENYA_MAPS_LOG_FORMAT` | `json` | Structured log format: `json` or `text` |
