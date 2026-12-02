#!/usr/bin/env bash
# Check release configuration without starting containers or using real secrets.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
if [[ -n ${DOCKER_COMPOSE_BIN:-} ]]; then
    compose=("$DOCKER_COMPOSE_BIN")
else
    compose=(docker compose)
fi
compose+=(--env-file deploy/.env.example -f deploy/compose.yaml)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
export MAPS_PHOTON_URL= MAPS_STOP_GRACE_PERIOD=15s
export MAPS_SEARCH_RUNTIME_DIR=/test/photon-work

"${compose[@]}" config --format json > "$tmp/routing.json"
"${compose[@]}" -f deploy/compose.search.yaml --profile search config \
    --format json > "$tmp/search.json"
MAPS_PREVIOUS_TOKEN_FILE=/test/previous-token \
    "${compose[@]}" -f deploy/compose.search.yaml -f deploy/compose.rotation.yaml \
    --profile search config --format json > "$tmp/rotation.json"
if MAPS_PREVIOUS_TOKEN_FILE= "${compose[@]}" -f deploy/compose.rotation.yaml \
    config --quiet > "$tmp/missing-rotation.txt" 2>&1; then
    echo "rotation configuration unexpectedly accepted a missing previous-token path" >&2
    exit 1
fi
grep -q 'MAPS_PREVIOUS_TOKEN_FILE' "$tmp/missing-rotation.txt"

python3 - "$tmp" <<'PY'
import json
from pathlib import Path
import sys

root = Path(sys.argv[1])
routing, search, rotation = (
    json.loads((root / f"{mode}.json").read_text())["services"]
    for mode in ("routing", "search", "rotation")
)
assert "photon" not in routing
assert routing["maps"]["environment"]["KENYA_MAPS_PHOTON_URL"] == ""
assert search["maps"]["environment"]["KENYA_MAPS_PHOTON_URL"] == "http://photon:2322"
assert set(search["maps"]["depends_on"]) == {"valhalla", "photon"}
photon_volume = next(v for v in search["photon"]["volumes"] if v["target"] == "/search")
assert photon_volume["source"] == "/test/photon-work"
assert search["maps"]["stop_grace_period"] in ("15s", 15_000_000_000)
assert "KENYA_MAPS_PREVIOUS_TOKEN_FILE" not in search["maps"]["environment"]
assert rotation["maps"]["environment"]["KENYA_MAPS_PREVIOUS_TOKEN_FILE"] == "/run/maps-api-previous-token"
volumes = {v["target"]: v for v in rotation["maps"]["volumes"]}
assert volumes["/run/maps-api-token"]["read_only"] is True
assert volumes["/run/maps-api-previous-token"]["read_only"] is True
assert volumes["/run/maps-api-previous-token"]["bind"].get("create_host_path", False) is False
print("Compose routing, search, and rotation configuration verified")
PY
