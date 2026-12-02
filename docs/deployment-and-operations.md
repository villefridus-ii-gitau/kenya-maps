# Deployment and Operations — Kenya Maps

## Building an immutable data release

1. Download a dated [Geofabrik Kenya PBF](https://download.geofabrik.de/africa/kenya.html)
   and optional [Kenya Photon export](https://download1.graphhopper.com/public/africa/kenia/index.html).
2. Verify and record their SHA-256 checksums.
3. Run the pinned release builder:

```sh
export MAPS_PUBLIC_BASE_URL=https://maps.example.org/basemaps/kenya-2026-12-01
bash scripts/build-release.sh kenya-2026-12-01 \
  /data/kenya.osm.pbf VERIFIED_OSM_SHA256 \
  /data/photon-dump-kenia.jsonl.zst VERIFIED_PHOTON_SHA256
```

Offline builds require `MAPS_OFFLINE=1`, preloaded container images, and
`MAPS_TIMEZONE_ARCHIVE=/path/to/timezones-with-oceans-1970.shapefile.zip`.
The script stages into a locked temporary directory, builds with `--network none`,
`--cap-drop ALL`, and `--security-opt no-new-privileges:true`, validates
`style.json`, writes `BUILD-MANIFEST` and `SHA256SUMS`, and atomically moves
the release into `artifacts/<release>`.

## Serving host setup

1. Transfer `artifacts/<release>` to the serving host and verify:

```sh
cd /srv/kenya-maps/releases/kenya-2026-12-01
sha256sum -c SHA256SUMS
```

2. Create the dedicated token file with `0600` permissions owned by `MAPS_UID`:

```sh
umask 077
mkdir -p /srv/kenya-maps/secrets
openssl rand -hex 32 > /srv/kenya-maps/secrets/api-token
```

3. Copy `deploy/.env.example` to `deploy/.env`, set absolute paths for
   `MAPS_RELEASE_DIR` and `MAPS_TOKEN_FILE`, and launch Compose:

```sh
docker compose --env-file deploy/.env -f deploy/compose.yaml \
  -f deploy/compose.search.yaml --profile search up --build -d --wait
```

The search override connects the gateway to the bundled Photon; `--profile search`
alone only starts Photon. Use only `-f deploy/compose.yaml` for routing and
tiles without search, or set `MAPS_PHOTON_URL` for a separately operated
Photon. Keep `MAPS_STOP_GRACE_PERIOD` longer than
`MAPS_SHUTDOWN_TIMEOUT` so the container is allowed to drain requests.

4. Configure reverse proxy TLS termination on the host:
   - Terminate HTTPS and forward the authenticated API to `127.0.0.1:8086`.
     Disable request/response body and raw URL logging at the proxy. If it
     forwards an `X-Request-Id`, use an opaque value, never patient data,
     coordinates, or credentials.
   - Proxy `MAPS_PUBLIC_BASE_URL` (e.g., `/basemaps/kenya-2026-12-01/`) to
     `127.0.0.1:8087/` (or upload `public/` to range-capable object storage/CDN).
     Ensure `Range` headers and `HTTP 206` responses pass through unmodified.

## Bearer token rotation

Tokens are loaded on startup. Overlapping credentials prevent authorization
failures during consumer migration; a single gateway can still have a short
interruption when recreated. For uninterrupted rotation, drain and replace
gateway replicas one at a time behind a readiness-aware proxy, and wait for
each new replica to report HTTP 204 before routing to it.

1. Generate a new `0600` token file, e.g. `api-token.next`. Keep the existing
   file untouched during the rollout.
2. Set `MAPS_TOKEN_FILE` to the new file and `MAPS_PREVIOUS_TOKEN_FILE` to
   the old file in the deployment environment file. Add
   `-f deploy/compose.rotation.yaml` to the regular Compose flags and run
   `up -d --no-deps --force-recreate --wait maps` to recreate the gateway.
   The override mounts the old token read-only; both credentials work.
3. Move consumers to the new token and verify each consumer's traffic.
4. Recreate the gateway without the rotation override, leaving
   `MAPS_TOKEN_FILE` set to the new file. Verify the previous token gets HTTP
   401, then remove it from the deployment environment and secret store.

## Photon data custody

New searchable releases include every regular file in the Photon index in
`SHA256SUMS`. Verify the pristine tree before starting Photon. Older manifests
do not retroactively cover the index; rebuild to get the expanded coverage.

For production, take a dedicated writable working copy after verification:

```sh
mkdir -p /srv/kenya-maps/photon-work
# Use a new, nonexistent destination for each release or replica.
cp -a /srv/kenya-maps/releases/kenya-2026-12-01/search \
  /srv/kenya-maps/photon-work/kenya-2026-12-01
```

Set `MAPS_SEARCH_RUNTIME_DIR` to that absolute path in `deploy/.env`, and
make sure the copy is writable by `MAPS_UID:MAPS_GID`. This keeps the source
release verifiable after Photon writes runtime metadata and lock files. If
the variable is unset, Compose mounts the release's own `search/` directory
for backward compatibility, and that directory may no longer match the
build-time checksums once serving starts. Never share a writable search
directory across Photon instances.

## Release promotion and rollback

- Keep the previous public basemap URL active until browser clients finish
  reloading the new `style.json`.
- Preserve the previous release and its verified Photon source. For rollback,
  point `MAPS_RELEASE_DIR` back to it, and set `MAPS_SEARCH_RUNTIME_DIR` to
  the matching dedicated working copy (or create a fresh copy).

## Sizing and monitoring

- The default 4 GiB serving profile allocates 128 MiB (`maps`), 1,792 MiB
  (`valhalla`, 1 worker thread), 1,280 MiB (`photon`, 768 MiB heap), and 96 MiB
  (`tiles`) — 3,296 MiB total.
- Monitor container cgroup `memory.events` for OOM kills, `/readyz` HTTP 204
  status, p95 route/matrix/search latencies, and HTTP 429 rates.
- Routing ETAs estimate road travel time only; dispatch wait, packing, and
  handoff belong in the consumer application.

## Attribution and licensing

Display the OpenStreetMap attribution (`© OpenStreetMap contributors`) on every
map view and verify ODbL obligations when publishing extracts or derivative
databases: <https://www.openstreetmap.org/copyright>.
