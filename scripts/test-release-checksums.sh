#!/usr/bin/env bash
# Test the manifest generator without Docker or real Kenya data.
set -euo pipefail
repo=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
fixture=$(mktemp -d)
trap 'rm -rf -- "$fixture"' EXIT
cd -- "$fixture"
if command -v sha256sum >/dev/null 2>&1; then
    checksum=(sha256sum)
else
    checksum=(shasum -a 256)
fi
generate() { bash "$repo/scripts/write-release-checksums.sh" "$fixture" "$1"; }
verify() { "${checksum[@]}" -c SHA256SUMS; }

mkdir -p routing public search/photon_data/node/index
for file in BUILD-MANIFEST \
    routing/{valhalla_tiles.tar,valhalla.json,timezones.sqlite,admins.sqlite} \
    public/{kenya.pmtiles,style.json}; do
    printf 'fixture %s\n' "$file" > "$file"
done
generate false
verify
if grep -q 'search/' SHA256SUMS; then
    echo "routing-only manifest includes search files" >&2; exit 1
fi
cp SHA256SUMS baseline
if generate true; then
    echo "manifest accepted an empty Photon index" >&2; exit 1
fi
cmp SHA256SUMS baseline
index='search/photon_data/node/index/segment data'
printf '%s\n' 'fixture index' > "$index"
generate true
grep -Fq "$index" SHA256SUMS
verify
printf '%s\n' 'fixture corruption in transit' > "$index"
if verify > /dev/null 2>&1; then
    echo "manifest failed to detect modified search data" >&2; exit 1
fi
cp SHA256SUMS baseline
ln -s 'segment data' search/photon_data/node/index/symlink
if generate true; then
    echo "manifest accepted an untracked symlink" >&2; exit 1
fi
cmp SHA256SUMS baseline
echo "Immutable release checks passed"
