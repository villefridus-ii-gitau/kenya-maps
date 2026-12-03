# ADR-001 · Self-hosted maps and security boundaries

## Status
Accepted.

## Context
Kenyan healthcare, logistics, and field-care platforms require reliable road
routing, travel-time matrices, place search, reverse geocoding, and interactive
basemaps without sending sensitive home/patient coordinates to third-party SaaS
APIs or incurring unpredictable per-request map fees.

## Decision
1. Run Valhalla (routing/matrix/match), Photon (search/reverse), and Planetiler
   PMTiles (vector basemap) as self-hosted, digest-pinned containers built from
   checksum-verified immutable data releases.
2. Front Valhalla and Photon with a dependency-free Go gateway (`kenya-maps`)
   enforcing constant-time bearer authentication (with rotation), bounded
   request/response sizes, concurrency limits, readiness coalescing, and
   zero-PII logging.
3. Keep all consumer SDKs (Go, TypeScript, Python) dependency-free and
   fail-closed: HTTPS required by default, redirects rejected, link-local IMDS
   blocked even when private HTTP is explicitly enabled, and transport errors
   sanitized.
4. Keep identity, tenancy, authorization, and coordinate persistence strictly
   inside consumer applications.

## Consequences
- Consumer apps can adopt `github.com/villefridus-ii-gitau/kenya-maps` with zero
  transitive Go dependencies and `CGO_ENABLED=0` portability.
- Geographic data updates require running `scripts/build-release.sh` ahead of
  deployment and promoting a verified immutable release directory.
