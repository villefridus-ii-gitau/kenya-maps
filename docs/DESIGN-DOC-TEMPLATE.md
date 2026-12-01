# Design document template — kenya-maps

Copy this file to `docs/designs/<feature>.md` for every non-trivial change.
"Out of scope", "Tradeoffs", and "Bottlenecks" are mandatory.

## 1. Use cases
- Primary caller and trigger.
- Expected outcome and observable success signal.
- Callers explicitly denied access.

## 2. Out of scope
State explicitly what this change does not own (e.g. user identity, patient or
order persistence, live traffic feeds, billing).

## 3. Constraints and assumptions
- Memory/CPU footprint on constrained VPS hosts (4 GiB reference profile).
- Payload limits, latency targets, and offline/checksummed artifact constraints.
- OpenStreetMap / ODbL attribution and privacy obligations (Kenya DPA 2019).

## 4. High-level design
```text
[consumer SDK] -> [kenya-maps API] -> [Valhalla / Photon]
[browser map]  -> [tiles nginx]    -> [style.json / kenya.pmtiles]
```

## 5. Core components
Inputs, validation bounds, upstream error mapping, caching/coalescing, and
fallback behavior for each affected component.

## 6. Failure and resilience
- Behavior when Valhalla, Photon, or tiles storage is unreachable or slow.
- Error classification (`ErrInvalidInput` vs `ErrNoResult` vs `ErrBusy` vs `ErrUnavailable`).
- Concurrency saturation, timeouts, and rollback path.

## 7. Security and privacy
- Endpoint validation, redirect rejection, IMDS blocking, TLS 1.2+.
- Token storage, constant-time verification, and zero-downtime rotation.
- Guarantee that coordinates, search text, and tokens never enter logs or error messages.

## 8. Observability
Latency, error rate, HTTP 429 rate, `/readyz` health, and cgroup memory events.

## 9. Tradeoffs
What was traded away and which alternative was rejected.

## 10. Bottlenecks and next three months
Measured bottleneck, evidence, and planned mitigation.
