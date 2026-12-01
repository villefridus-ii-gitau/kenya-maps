# Architecture — Kenya Maps

## Overview

Kenya Maps separates **offline geographic artifact compilation** from
**minimal, hardened runtime serving**. Consumer applications never talk
directly to Valhalla or Photon; all routing and geocoding calls pass through
the authenticated `kenya-maps` Go gateway.

```text
+--------------------+   HTTPS + Bearer    +-------------------+
| Consumer App       | ------------------> | kenya-maps API    |
| (Go / TS / Python) |                     | (scratch, nonroot)|
+--------------------+                     +----+---------+----+
                                                |         |
                            Docker internal     |         | Docker internal
                            network (engines)   v         v network (engines)
                                         +----------+ +----------+
                                         | Valhalla | |  Photon  |
                                         |  3.9.3   | |  1.3.0   |
                                         +----------+ +----------+

+--------------------+   HTTPS + Range     +-------------------+
| Browser / Mobile   | ------------------> | tiles (Nginx)     |
| (MapLibre + PMTile)|                     | style.json + .pmt |
+--------------------+                     +-------------------+
```

## Trust boundaries and privacy

1. **Application boundary owns identity and tenancy**: `kenya-maps` accepts
   opaque bearer tokens and coordinate/text inputs only. Consumer applications
   must authenticate users, enforce authorization/consent, and keep patient,
   customer, or order identifiers out of maps payloads.
2. **Engine isolation**: Valhalla (`8002`) and Photon (`2322`) bind only to the
   internal Docker network (`engines: internal: true`). Gateway credentials are
   stripped before upstream requests are sent.
3. **SSRF and transport defense**: Both the gateway engine client and consumer
   SDKs enforce HTTPS by default, allow loopback HTTP for local workflows, and
   restrict `AllowPrivateHTTP` strictly to RFC 1918, CGNAT (`100.64.0.0/10`),
   IPv6 ULA (`fc00::/7`), single-label internal service names, or reserved
   internal DNS suffixes (`.internal`, `.local`, `.svc`, `.cluster.local`,
   `.lan`, `.home.arpa`). Link-local addresses (`169.254.0.0/16`, `fe80::/10`)
   are always rejected to block cloud metadata (IMDS) SSRF.
4. **No PII in logs or errors**: Access logs record only `request_id`, `method`,
   `path`, `status`, and `duration_ms`. Error responses return static error
   codes (`{"code":"..."}`) and never echo upstream provider details or
   request coordinates.

## Performance and resource controls

- **Bounded concurrency**: A semaphore channel (`KENYA_MAPS_CONCURRENCY`, 1–64)
  protects Valhalla and Photon from request floods, failing fast with HTTP 429
  (`Retry-After: 1`) when saturated.
- **Readiness coalescing**: Unauthenticated `GET /readyz` probes coalesce
  concurrent upstream checks and cache results for 500 ms so probe bursts
  cannot starve routing traffic. Valhalla and Photon `/status` checks run in
  parallel within a 1 s budget.
- **Memory and body limits**: API request bodies are capped at 32 KiB, upstream
  and client responses at 2 MiB (pre-checked on `Content-Length` and enforced
  on stream reads), and containers enforce `mem_limit`, `memswap_limit`,
  `pids_limit`, and `GOMEMLIMIT`.
- **Static basemap efficiency**: Nginx disables gzip on PMTiles so HTTP 206
  byte-range responses work predictably with `sendfile`, `tcp_nopush`,
  `max_ranges 1`, and immutable 1-year cache headers.
