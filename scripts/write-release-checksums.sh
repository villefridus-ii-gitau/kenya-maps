#!/usr/bin/env bash
# Write the immutable release manifest before any engines open their data.
set -euo pipefail
if [[ $# != 2 || ( "$2" != "true" && "$2" != "false" ) ]]; then
    echo "Usage: write-release-checksums.sh RELEASE_DIR SEARCH_ENABLED" >&2
    exit 2
fi
cd -- "$1"
search=$2
if command -v sha256sum >/dev/null 2>&1; then
    checksum=(sha256sum)
else
    checksum=(shasum -a 256)
fi

if [[ "$search" == "true" ]]; then
    [[ -d search/photon_data && ! -L search ]] || { echo "Missing Photon index" >&2; exit 1; }
    unexpected=$(find search ! -type d ! -type f -print -quit)
    [[ -z "$unexpected" ]] || { echo "Photon index includes non-regular entries" >&2; exit 1; }
    first=$(find search/photon_data -type f -print -quit)
    [[ -n "$first" ]] || { echo "Photon index is empty" >&2; exit 1; }
fi

temp=$(mktemp .SHA256SUMS.XXXXXXXX)
trap 'rm -f -- "$temp"' EXIT
{
    "${checksum[@]}" BUILD-MANIFEST \
        routing/valhalla_tiles.tar routing/valhalla.json routing/timezones.sqlite routing/admins.sqlite \
        public/kenya.pmtiles public/style.json
    if [[ "$search" == "true" ]]; then
        # find passes each name as its own argument, including names with spaces.
        find search -type f -exec "${checksum[@]}" {} +
    fi
} > "$temp"
chmod 0644 "$temp"
mv -f -- "$temp" SHA256SUMS
