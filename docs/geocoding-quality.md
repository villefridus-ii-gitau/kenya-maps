# Structured and reverse geocoding

Use free-text `POST /v1/search` for landmark names, incomplete addresses, and
autocomplete. Use `POST /v1/geocode` when an address form or trusted source
already supplies separate fields:

```json
{"country_code":"KE","locality":"Nairobi","street":"Kenyatta Avenue","layers":["house","street"]}
```

The optional `region`, `county`, `locality`, `postcode`, `district`,
`house_number`, and `street` fields map to Photon's structured address
parameters. At least one must be non-blank. A `near` point biases ranking;
a `bbox` constrains the search. Each optional `lang` is one two-letter
lowercase code; the deployed Photon index determines which translations are
available and which language codes it accepts. Omit it when unsure. An omitted
`limit` yields up to five results; the maximum is ten.

Use `POST /v1/reverse-search` when users should choose from nearby mapped
features, rather than accept a single reverse-geocoded label:

```json
{"location":{"lat":-1.2921,"lon":36.8219},"radius_meters":250,"limit":3}
```

The radius defaults to 500 m and accepts up to 50 km. The result limit defaults
to five and is capped at ten. Optional `layers` on either operation limits
results to requested Photon layers: `house`, `street`, `locality`,
`district`, `city`, `county`, `state`, `country`, and `other`.
Both operations return arrays, with `[]` for no hits. Existing `/v1/reverse`
still returns a single result or 404.

New results expose Photon primary OSM tags in `osm_key` and `osm_value` when
available. Reverse search additionally returns `distance_meters`, the rounded
great-circle distance from the request to each feature point. The gateway
drops results outside the requested radius even if an upstream returns them.
A point may be a building or neighbourhood centroid. Distance measures neither
walking/driving distance nor certainty about the address. In a pickup/drop-off
flow, let a user refine the pin and use a routable entrance or road-access point
rather than silently substituting a feature centroid.

## Quality checks with a real Kenya release

Measure forward top-three hit rate, preferred name language where translations
exist, reverse precision at small radii, and route-to-entrance accuracy
separately. Include central Nairobi, suburban settlements with informal
addressing, towns outside Nairobi, spelling variants, and sites with more than
one vehicle entrance. A missing result is not evidence that a location is
unreachable; keep manual pin entry available.

See the [Photon 1.3.0 API contract](https://github.com/komoot/photon/blob/1.3.0/docs/api-v1.md)
for upstream details. Gateway fixture tests exercise the HTTP contract without
an imported Kenya dataset.
