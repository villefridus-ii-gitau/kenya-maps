# Release audit checklist — kenya-maps

Every item must be demonstrated with test or runtime evidence before promoting
a code or data release.

## Authentication and token custody
- [ ] Do all `/v1/*` routes reject missing, malformed, or wrong bearer tokens with HTTP 401 and `WWW-Authenticate: Bearer`?
- [ ] Are primary and rotation tokens compared in constant time without short-circuiting? (`internal/api/server.go:authorizeBearer`)
- [ ] Are gateway bearer credentials stripped before calling Valhalla or Photon?
- [ ] Is the deployment token file `0600`, owned by `MAPS_UID`, and excluded from git and container images?

## Input bounds, SSRF, and transport hardening
- [ ] Does `httpx.Endpoint` reject public plaintext HTTP and link-local IMDS (`169.254.0.0/16`, `fe80::/10`) even when `AllowPrivateHTTP` is true?
- [ ] Do Go, TypeScript, and Python SDKs disable redirects and cap response reads at 2 MiB?
- [ ] Are unknown JSON fields, trailing JSON tokens, oversized bodies (>32 KiB), NaN/Inf, out-of-range WGS84 coords, and control characters rejected with 400/413?
- [ ] Does `/readyz` coalesce and short-cache upstream probes, fail closed on a provider error, and recover while `/healthz` keeps reporting process liveness?
- [ ] Does the search deployment require both Photon and Valhalla to be ready, while the routing-only deployment needs Valhalla alone?

## Privacy and error hygiene
- [ ] Do structured logs record only `request_id`, `method`, `path`, `status`, and `duration_ms` (fixed routes only, not raw URLs or bodies)?
- [ ] Are upstream Valhalla/Photon error strings redacted before responding to callers?
- [ ] Does panic recovery return sanitized HTTP 500 JSON without leaking stack or request values?

## Container and data release integrity
- [ ] Are all container images and the Photon JAR / timezone archive digest-pinned?
- [ ] Does `sha256sum -c SHA256SUMS` pass on the serving host before deployment, including the pristine Photon index for searchable releases?
- [ ] Does each production Photon instance have its own writable working copy outside the verified release tree?
- [ ] Are all runtime containers read-only, non-root, `cap_drop: [ALL]`, `no-new-privileges:true`, with `mem_limit`, `memswap_limit`, and `pids_limit`?
- [ ] Are host ports bound exclusively to `127.0.0.1` behind TLS termination?
- [ ] Does `Range: bytes=0-126` on `kenya.pmtiles` return `HTTP 206` with `gzip off`?

## Verification commands
- [ ] `go mod verify && go mod tidy -diff && go vet ./... && go test -race -cover ./...`
- [ ] `go run golang.org/x/vuln/cmd/govulncheck@v1.10.0 ./...`
- [ ] `node --test sdk/typescript/index.test.ts`
- [ ] `PYTHONPATH=sdk/python python3 -m unittest discover -s sdk/python/tests -v`
- [ ] Cross-builds (`linux/amd64`, `linux/arm64`, `darwin/arm64`, `windows/amd64`, `CGO_ENABLED=0`)

Record reviewer, date, and commit SHA when signing off a release.
