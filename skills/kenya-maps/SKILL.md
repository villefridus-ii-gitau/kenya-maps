# Kenya Maps skill

## Trigger
Use when modifying the Kenya Maps HTTP gateway, Valhalla/Photon adapters, Go/TS/Python SDKs, container deployment stack, or geographic data release scripts.

## Workflow
1. Read `docs/architecture.md` and `docs/api-and-cli.md`.
2. Keep the root Go module (`github.com/villefridus-ii-gitau/kenya-maps`) and the TypeScript and Python SDKs strictly zero-dependency and `CGO_ENABLED=0` portable.
3. Enforce fail-closed transport rules everywhere: HTTPS by default, redirects disabled, cookie storage disabled, 2 MiB response caps, and link-local IMDS (`169.254.0.0/16`, `fe80::/10`) blocked even when private HTTP is opted in.
4. Keep coordinates, search queries, and bearer tokens out of logs, metrics, and error messages.
5. Keep all container images, JARs, and data archives digest-pinned; maintain read-only, non-root, `cap_drop: [ALL]` runtime specs.
6. Run `gofmt -l .` (expect no output), `go vet ./...`, `go test -race -cover ./...`, `node --test sdk/typescript/index.test.ts`, `PYTHONPATH=sdk/python python3 -m unittest discover -s sdk/python/tests`, and `docker compose --env-file deploy/.env.example -f deploy/compose.yaml --profile search config --quiet`. CI also smoke‑tests fuzzing/benchmarks, builds both Docker images, and packages the Python wheel / npm tarball; see `.github/workflows/ci.yml`, `stress.yml`, and `docs/remaining-work.md` for what is deliberately not gated.

## References
- `docs/DESIGN-DOC-TEMPLATE.md`, `docs/audit-checklists/RELEASE_GATE.md`, `docs/adr/`
- `types.go`, `client.go`, `internal/httpx/http.go`, `internal/api/server.go`, `internal/engine/`
