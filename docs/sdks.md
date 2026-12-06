# SDK Guides — Kenya Maps

All three SDKs have **zero external dependencies**, enforce HTTPS by default,
reject HTTP redirects, block cloud IMDS link-local addresses, cap response
reads at 2 MiB, and validate coordinates/bounds before making network calls.

All three SDKs also forgive common spelling mistakes instead of failing:
profile strings are trimmed, lowercased, separator-unified, and synonyms are
mapped (`car`/`driving` → `auto`, `motorbike` → `motorcycle`, `scooter` →
`motor_scooter`, `lorry` → `truck`, `bike`/`cycling` → `bicycle`,
`walk`/`walking`/`foot` → `pedestrian`); languages accept case and locales
(`EN`, `en-US`, `en_US` → `en`); layer names are trimmed/lowercased; country
codes are trimmed/uppercased. Helpers: Go `Profile.Normalize()` /
`NormalizeLangCode`, TypeScript `normalizeProfile` / `normalizeLangCode` /
`normalizeLayers`, Python `normalize_profile` / `normalize_lang_code` /
`normalize_layers`. The HTTP wire format itself stays canonical.

Wrongly-typed arguments (a `null` request, a numeric token, a string where a
boolean belongs, …) raise each SDK's typed invalid-input error — never a
bare `TypeError`/`AttributeError` — and structurally impossible success
payloads fail as unavailable rather than returning zero values. In Go, a nil
`context.Context` is treated as `context.Background()`; in TypeScript, a
caller-aborted signal surfaces as error code `aborted`; in Python, points
and bounding boxes may be passed as mappings (`{"lat": …, "lon": …}`).

## Go SDK

Install the Go module from GitHub. Pin a reviewed tag or commit for deployments.

```sh
go get github.com/villefridus-ii-gitau/kenya-maps@latest
```

Import either the root package or the `sdk/go` alias facade:

```go
import maps "github.com/villefridus-ii-gitau/kenya-maps"
// or: import maps "github.com/villefridus-ii-gitau/kenya-maps/sdk/go"
```

```go
// (imports: "os", "time", and the maps package above)
token, err := maps.LoadToken(os.Getenv("MAPS_TOKEN"), os.Getenv("MAPS_TOKEN_FILE"))
if err != nil {
	return err
}
client, err := maps.NewClient(maps.Config{
	BaseURL:          os.Getenv("MAPS_URL"),
	Token:            token,
	Timeout:          2 * time.Second,
	AllowPrivateHTTP: os.Getenv("MAPS_PRIVATE_HTTP") == "true",
})
```

Available methods: `Health`, `Ready`, `Route`, `Matrix`, `Match`, `Search`,
`Reverse`, `Geocode`, `ReverseSearch`, `Snap`, `CloseIdleConnections`.
Geometry helpers: `HaversineMeters(a, b)`, `DecodePolyline6(shape)`,
`KenyaBounds`.

## TypeScript / JavaScript SDK (Node 22+ / modern Fetch)

Located at `sdk/typescript/`:

```ts
import { KENYA_BOUNDS, KenyaMapsClient, validateMapStyleURL } from '@kenya-maps/sdk';

const client = new KenyaMapsClient({
  baseUrl: process.env.KENYA_MAPS_URL!,
  token: process.env.KENYA_MAPS_TOKEN!,
  timeoutMs: 2000,
});

const route = await client.route({
  profile: 'auto',
  waypoints: [{ lat: -1.2921, lon: 36.8219 }, { lat: -1.2647, lon: 36.8019 }],
});

const places = await client.search({ query: 'Westlands', bbox: KENYA_BOUNDS, lang: 'en' });
const nearby = await client.reverseSearch({ location: { lat: -1.2921, lon: 36.8219 }, radius_meters: 250 });
const snapped = await client.snap({ location: { lat: -1.2921, lon: 36.8219 }, max_distance_meters: 75 });
```

For browser MapLibre GL + PMTiles integration:
- Validate `NEXT_PUBLIC_*_MAPS_STYLE_URL` with `validateMapStyleURL` (HTTPS or
  loopback HTTP, no credentials/query/fragment).
- Allow `styleURL.origin` in your web application's `Content-Security-Policy`
  `connect-src` directive and allow `worker-src 'self' blob:` for the MapLibre
  worker.
- Keep the bearer token strictly on your backend; proxy place search and
  reverse geocoding through authenticated application endpoints.

## Python SDK (Python 3.9+)

Located at `sdk/python/` (installable via `pip install ./sdk/python`):

```python
from kenya_maps import KENYA_BOUNDS, KenyaMapsClient, Point, load_token

token = load_token(token_file="/run/maps-api-token")
client = KenyaMapsClient("https://maps-api.example.org", token, timeout=2.0)

route = client.route([Point(-1.2921, 36.8219), Point(-1.2647, 36.8019)], profile="auto")
places = client.search("Westlands", bbox=KENYA_BOUNDS, lang="en", limit=5)
addresses = client.geocode(country_code="KE", locality="Nairobi", street="Kenyatta Avenue")
nearby = client.reverse_search(Point(-1.2921, 36.8219), radius_meters=250)
snapped = client.snap(Point(-1.2921, 36.8219), max_distance_meters=75)
```

Runnable examples for all three languages live in `examples/`.
