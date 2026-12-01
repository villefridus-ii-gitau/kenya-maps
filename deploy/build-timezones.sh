#!/bin/sh
set -eu

work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
cd "$work"
unzip -q /inputs/timezones.zip
spatialite_tool -i -shp ./combined-shapefile-with-oceans-1970 \
    -d /custom_files/timezones.sqlite -t tz_world -s 4326 -g geom -c UTF-8
spatialite -batch -bail /custom_files/timezones.sqlite \
    "SELECT CreateSpatialIndex('tz_world','geom'); VACUUM; ANALYZE;"
