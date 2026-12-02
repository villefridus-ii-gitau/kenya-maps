# Ride-hailing maps readiness

Kenya Maps serves the geographic layer. Driver availability, matching policy,
trip state, fares, geofences and payments belong to the application or dispatch
service. A spatial prefilter in dispatch can shortlist nearby drivers before
requesting a directed travel-time matrix; straight-line distance alone is not
a pickup ETA.

## Repeat the serving check

Run against staging with the same immutable Kenya release, versions and access
controls planned for production. Use a test credential and only public
landmarks/synthetic coordinates; do not pass phone numbers, rider locations or
GPS histories. Save stdout as a CI artifact rather than logging requests.

```sh
python3 scripts/verify-kenya-quality.py \
  --api https://maps-api.example.org \
  --assets https://maps.example.org/basemaps/kenya-2026-12-01 \
  --browser-origin https://staging-app.example.org \
  --token-file /run/secrets/kenya-maps-probe-token > kenya-smoke.json
```

`--assets` is the deployed public base from which the style references the
archive, not an internal Nginx alias. For an entirely local release, build the
style with its loopback archive URL. HTTPS or loopback HTTP only; redirects and
proxies are disabled, and auth is sent only to gateway POST calls. Exit codes:
0 means all checks passed, 1 means a probe or latency gate failed, and 2 means
invalid configuration.

The checker validates forward search rank and distance, reverse-geocode offset,
route and trace-match endpoints decoded from polyline6, matrix dimensions and
reachable cells, style source and attribution, and a CORS-readable PMTiles v3
header returned with HTTP 206. The JSON reports rank, offsets, result status and
client-observed timing with a separate breakdown per probe, without dumping
URLs, credentials, queries or bodies.
These are service checks, not a claim that MapLibre renders the whole map or
that a vehicle can legally reach a particular curb.

On hosts with the newer endpoints, add `--extended` to check profile-specific
road-snap offset, bounded reverse-search results and distance metadata, and
static alternative routes. Zero alternatives is valid: if alternatives are
returned, each must terminate near the same destination. The bounded
reverse-search smoke expects at least one result for its urban fixture; empty
results outside mapped areas can still be valid API responses. Structured
geocoding is not a hard gate in this sample because it lacks verified
address components; use a separately curated address corpus before asserting
that street and house-number coverage is adequate.

After a successful smoke check, add `--repeat 20 --workers 4` to take a
bounded concurrent sample. The optional `--max-p95-ms` caps the pooled
client-observed latency of search, reverse, route, matrix, and match; static
assets and readiness are excluded. Report the release, host, network,
concurrency and warm-up state alongside results. This tool creates connection
overhead and probes reused inputs; it is not a sustained capacity test.

## Release gates for real pickup quality

| Area | Evidence to collect before promising ride-hailing parity |
| --- | --- |
| Search coverage | A reviewed benchmark across multiple counties plus a denser Nairobi sample: common abbreviations, estate names, misspellings, landmarks, and duplicate names. Track top-1/top-3 and no-result rates separately by query category and language. |
| Reverse geocoding | Check the label that riders can recognize at each public pickup point, not just offset. Record street/place ambiguity and distinguish a nearby point of interest from the actual address. |
| Pickup geometry | Set verified vehicle entrances on both sides of divided roads, at estates, airports, malls and transport hubs. Inspect route terminal edge, traffic direction, vehicle access and observed pickup success. |
| Matrix and route quality | Compare directed OD pairs during peak and off-peak hours. Record null rate, wrong-turn/access failures, ETA absolute error and error by trip length. Verify supported vehicle profiles separately. |
| Production behavior | Run sustained mixed load on the target host, with readiness, latency, busy/error rate, memory and dependency failure checks. Verify release rollbacks and preserve basemap cache integrity. |
| Browser integration | From the actual app origin, render and pan the MapLibre style, confirm a PMTiles range, verify visible attribution and labels, persist a synthetic pickup pin, route to that pin, and try manual coordinates with map service unavailable. |

The bundled fixture is an **unverified smoke example** based on public Nairobi
locations and example coordinates, not an entrance ground truth corpus. For
quality scoring copy it with a new ID, populate externally reviewed metadata
(including source, timestamp and verified entrance rules in a separate record),
then pass the custom JSON with `--fixture`. Two independently confirmed stops
are better than twenty unchecked pins.

## What to build next

1. **Curated pickups.** Maintain a licensed or independently surveyed set of
   vehicle entrances, aliases and on-the-ground access notes. Keep it versioned
   beside releases; don't promote a POI centroid to a pickup point. Compare
   candidate dataset licenses and provenance before merging.
2. **Traffic and ETA calibration.** Use operator-authorized, privacy-preserving
   observed trip times to measure the baseline and quantify the gain from
   historical speed profiles. Live ETA claims require an actual traffic signal,
   measured coverage and a documented fallback when feeds are unavailable.
   A time-aware route alone does not provide live traffic.
3. **Scale-out.** Pin release IDs across API, routing, geocoding and basemap;
   tune from sustained tests rather than the pooled smoke benchmark. Set
   measurable latency and geographic quality targets per consuming application.
