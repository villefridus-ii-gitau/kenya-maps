# Routing and pickup quality

## Route choices

`POST /v1/route` accepts `"alternates": 1` or `2` for a static
two-waypoint route. The best route remains at the top level. If Valhalla finds
different viable paths, they appear in the optional `alternates` array in
Valhalla's preference order (not necessarily shortest distance or lowest
duration). Neither the request count nor the existence of a road network
guarantees an alternate. Each route includes its own legs, with the same
metres, seconds, and encoded polyline6 as the primary route.

Do not request alternatives on a route with intermediate stops or
`depart_now: true`. These modes are not supported together by Valhalla.
Existing requests that omit `alternates` are unchanged. GPS trace matching is
a different operation: its upstream alternate trips can represent disconnected
segments and are not route options.

## Candidate pickup coordinates

`POST /v1/snap` takes a `location`, an optional `profile` (default `auto`),
and an optional `max_distance_meters` (default 100; maximum 1,000). For example:

```json
{"location":{"lat":-1.2921,"lon":36.8219},"profile":"motorcycle","max_distance_meters":50}
```

The service picks the nearest coordinate among Valhalla's profile-correlated
edge candidates and returns `location` and `distance_meters`. The latter is
the direct displacement from the input pin, not walking or driving distance.
Optional `osm_way_id` is the matched OpenStreetMap way. Optional
`side_of_street` (`left`, `right`, or `neither`) is relative to the direction
of the selected road edge. A candidate outside the caller's limit is not
returned. An empty candidate set produces `404 no_result`.

Use the snap as a suggestion, not a guarantee that a driver can stop or reach
the rider there. Do not replace a confirmed pickup pin without showing the
change and letting the rider confirm it. A place name can refer to an entire
campus, and the closest road can be a flyover, divided highway, or outside a
fence. Keep the original pin and any operator-verified pickup entrance
separately. Validate the final approach with a route.

## Before production

- Run edge and approach checks in a staging release, using public landmarks at
  divided roads, service roads, multi-gate sites, and sites with restricted
  access. Record selected-road accuracy and rider-visible displacement.
- Use observed trip times to assess static ETA error. Treat live traffic as a
  separate capability that requires a licensed, recent traffic feed and a
  tested fallback. Do not describe the baseline ETA as live.
- Set a load target for the actual deployment and test routing, matrix and
  snapping together. Individual fast calls do not establish sustained p95
  latency or dispatch capacity.

Upstream contracts: [Valhalla route API][route], [Valhalla locate API][locate],
and the pinned [route serializer][serializer].

[route]: https://valhalla.github.io/valhalla/api/route/api-reference/
[locate]: https://valhalla.github.io/valhalla/api/locate/api-reference/
[serializer]: https://github.com/valhalla/valhalla/blob/3.9.3/src/tyr/route_serializer_valhalla.cc
