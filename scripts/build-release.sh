#!/usr/bin/env bash
set -euo pipefail

usage() {
    printf '%s\n' 'Usage: MAPS_PUBLIC_BASE_URL=https://maps.example.org/maps/RELEASE scripts/build-release.sh RELEASE OSM_PBF OSM_SHA256 [PHOTON_DUMP PHOTON_SHA256]' >&2
    exit 2
}

[[ $# == 3 || $# == 5 ]] || usage
release=$1
[[ $release =~ ^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$ ]] || usage
public_url=${MAPS_PUBLIC_BASE_URL:-}
if [[ ! $public_url =~ ^https://[A-Za-z0-9.:-]+(/[A-Za-z0-9._~/-]+)?$ &&
      ! $public_url =~ ^http://(localhost|127\.0\.0\.1):[0-9]+(/[A-Za-z0-9._~/-]+)?$ ]]; then
    usage
fi
public_url=${public_url%/}

repo_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)
artifact_root=${MAPS_ARTIFACT_ROOT:-"$repo_dir/artifacts"}
mkdir -p -- "$artifact_root"
artifact_root=$(cd -- "$artifact_root" && pwd -P)
destination="$artifact_root/$release"
build_threads=${MAPS_BUILD_THREADS:-2}
[[ $build_threads =~ ^([1-9]|1[0-6])$ ]] || usage

if command -v sha256sum >/dev/null 2>&1; then
    hash_command=(sha256sum)
else
    hash_command=(shasum -a 256)
fi

absolute_file() {
    local path=$1
    [[ -f $path && -r $path ]] || { printf 'Invalid input file %s\n' "$path" >&2; exit 1; }
    printf '%s/%s\n' "$(cd -- "$(dirname -- "$path")" && pwd -P)" "$(basename -- "$path")"
}

verify_digest() {
    local file=$1 expected=$2 actual
    [[ $expected =~ ^[[:xdigit:]]{64}$ ]] || usage
    actual=$("${hash_command[@]}" < "$file")
    actual=${actual%% *}
    if [[ $actual != "$expected" ]]; then
        printf 'SHA-256 mismatch for %s\n' "$file" >&2
        exit 1
    fi
}

osm=$(absolute_file "$2")
verify_digest "$osm" "$3"
photon=""
if [[ $# == 5 ]]; then
    photon=$(absolute_file "$4")
    verify_digest "$photon" "$5"
    command -v zstd >/dev/null
fi
command -v docker >/dev/null

lock="$artifact_root/.$release.lock"
mkdir -- "$lock" || { printf 'Build already locked for %s\n' "$release" >&2; exit 1; }
staging=""
cleanup() {
    if [[ -n $staging ]]; then
        rm -rf -- "$staging"
    fi
    rmdir -- "$lock"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
if [[ -e $destination || -L $destination ]]; then
    printf 'Release %s already exists\n' "$release" >&2
    exit 1
fi
staging=$(mktemp -d "$artifact_root/.$release.XXXXXXXX")
mkdir -p -- "$staging/routing" "$staging/public"
uid_gid="$(id -u):$(id -g)"

valhalla_image=ghcr.io/valhalla/valhalla-scripted:3.9.3@sha256:d438516425e785442562852d2f38d048478b6895bb15850491b81332f85bc4be
planetiler_image=ghcr.io/onthegomap/planetiler:0.10.2@sha256:cf32202dbc001a9ab4bc11534b642b13de3798179817da8558e567a3d13dd403
photon_image=kenya-maps-photon:1.3.0
timezone_digest=1e9829c867229c1cbc9ebd20a3d77211e63e54e20376583b056f642802dcc3d3
if [[ -n ${MAPS_TIMEZONE_ARCHIVE:-} ]]; then
    timezones=$(absolute_file "$MAPS_TIMEZONE_ARCHIVE")
else
    timezones="$staging/timezones.zip"
    curl --fail --silent --show-error --location --proto '=https' --proto-redir '=https' --max-time 180 \
        -o "$timezones" \
        https://github.com/evansiroky/timezone-boundary-builder/releases/download/2026f/timezones-with-oceans-1970.shapefile.zip
fi
verify_digest "$timezones" "$timezone_digest"

docker run --rm --network none --user "$uid_gid" --entrypoint /bin/sh \
    --mount "type=bind,src=$staging/routing,dst=/custom_files" \
    --mount "type=bind,src=$timezones,dst=/inputs/timezones.zip,readonly" \
    --mount "type=bind,src=$repo_dir/deploy/build-timezones.sh,dst=/inputs/build-timezones.sh,readonly" \
    "$valhalla_image" /inputs/build-timezones.sh
test -s "$staging/routing/timezones.sqlite"
if [[ $timezones == "$staging/timezones.zip" ]]; then
    rm -- "$timezones"
fi

docker run --rm --network none --user "$uid_gid" \
    --mount "type=bind,src=$staging/routing,dst=/custom_files" \
    --mount "type=bind,src=$osm,dst=/custom_files/region.osm.pbf,readonly" \
    -e serve_tiles=False -e use_default_speeds_config=False -e build_elevation=False \
    -e build_admins=True -e build_time_zones=False -e build_tar=True -e server_threads="$build_threads" \
    "$valhalla_image"
test -s "$staging/routing/valhalla.json"
test -s "$staging/routing/valhalla_tiles.tar"
rm -rf -- "$staging/routing/valhalla_tiles"

docker run --rm --network none --user "$uid_gid" --workdir /work \
    --mount "type=bind,src=$staging,dst=/work" \
    --mount "type=bind,src=$repo_dir/deploy/basemap.yml,dst=/inputs/basemap.yml,readonly" \
    --mount "type=bind,src=$osm,dst=/inputs/region.osm.pbf,readonly" \
    -e JAVA_TOOL_OPTIONS="-Xmx${MAPS_TILE_BUILD_HEAP:-1g} -XX:ActiveProcessorCount=$build_threads" \
    "$planetiler_image" generate-custom --schema=/inputs/basemap.yml \
    --output=/work/public/kenya.pmtiles --threads="$build_threads" --maxzoom=15
test -s "$staging/public/kenya.pmtiles"
sed "s|__MAPS_PUBLIC_BASE_URL__|$public_url|g" "$repo_dir/deploy/style.json" > "$staging/public/style.json"

if [[ -n $photon ]]; then
    docker build -f "$repo_dir/deploy/Dockerfile.photon" -t "$photon_image" "$repo_dir"
    mkdir -- "$staging/search"
    zstd -dc -- "$photon" | docker run --rm -i --network none --user "$uid_gid" \
        --mount "type=bind,src=$staging/search,dst=/search" \
        -e JDK_JAVA_OPTIONS="-Xmx${MAPS_SEARCH_BUILD_HEAP:-2g} -XX:ActiveProcessorCount=$build_threads" \
        "$photon_image" import -data-dir /search -import-file -
    test -d "$staging/search/photon_data"
fi

printf '%s\n' "release=$release" "osm_sha256=$3" "photon_dump_sha256=${5:-}" \
    "timezone_archive_sha256=$timezone_digest" \
    "valhalla_image=$valhalla_image" "planetiler_image=$planetiler_image" "photon_image=$photon_image" \
    > "$staging/BUILD-MANIFEST"
(
    cd -- "$staging"
    "${hash_command[@]}" routing/valhalla_tiles.tar routing/valhalla.json routing/timezones.sqlite \
        routing/admins.sqlite public/kenya.pmtiles public/style.json > SHA256SUMS
)
chmod 0755 "$staging"
chmod 0755 "$staging/public"
chmod 0644 "$staging/public/kenya.pmtiles" "$staging/public/style.json"
mv -- "$staging" "$destination"
staging=""
printf '%s\n' "$destination"
