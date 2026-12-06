import assert from 'node:assert/strict';
import http from 'node:http';
import test from 'node:test';
import {
  KENYA_BOUNDS,
  KenyaMapsClient,
  KenyaMapsError,
  decodePolyline6,
  haversineMeters,
  normalizeLangCode,
  normalizeLayers,
  normalizeProfile,
  validateEndpoint,
  validateMapStyleURL,
  validateToken,
} from './index.ts';

const TOKEN = 'ts-sdk-test-token-0123456789abcdefghijklmnopqrstuvwxyz';

test('endpoint policy enforces HTTPS and blocks IMDS/public HTTP', () => {
  assert.equal(validateEndpoint('https://maps.example.org').protocol, 'https:');
  assert.equal(validateEndpoint('http://127.0.0.1:8086').hostname, '127.0.0.1');
  assert.equal(validateEndpoint('http://maps:8080', true).hostname, 'maps');
  assert.equal(validateEndpoint('http://10.0.0.5:8080', true).hostname, '10.0.0.5');

  for (const bad of [
    'http://maps.example.org',
    'http://maps:8080',
    'https://user:pass@maps.example.org',
    'https://maps.example.org?q=1',
    'https://maps.example.org#frag',
    'https://maps.example.org/a/../b',
  ]) {
    assert.throws(() => validateEndpoint(bad, false), KenyaMapsError);
  }
  assert.throws(() => validateEndpoint('http://169.254.169.254', true), KenyaMapsError);
  assert.throws(() => validateEndpoint('http://[::ffff:169.254.169.254]', true), KenyaMapsError);
  assert.throws(() => validateEndpoint('http://[::ffff:8.8.8.8]:8080', true), KenyaMapsError);
  assert.throws(() => validateEndpoint('http://8.8.8.8:8080', true), KenyaMapsError);
  assert.equal(validateEndpoint('http://[::ffff:127.0.0.1]:8086').protocol, 'http:');
  assert.equal(validateEndpoint('http://[::ffff:10.0.0.5]:8086', true).protocol, 'http:');
  assert.equal(validateMapStyleURL('https://maps.example.org/basemaps/r1/style.json')?.origin, 'https://maps.example.org');
  assert.equal(validateMapStyleURL('http://maps.example.org/style.json'), undefined);
});

test('geometry helpers compute distance and decode polyline6', () => {
  const nairobi = { lat: -1.2921, lon: 36.8219 };
  const mombasa = { lat: -4.0435, lon: 39.6682 };
  const meters = haversineMeters(nairobi, mombasa);
  assert.ok(meters > 435_000 && meters < 445_000);
  assert.equal(haversineMeters(nairobi, nairobi), 0);

  // Encode two Nairobi points manually and decode them.
  const encodeVal = (v: number): string => {
    let u = v < 0 ? ~(v << 1) >>> 0 : (v << 1) >>> 0;
    let out = '';
    while (u >= 0x20) {
      out += String.fromCharCode((0x20 | (u & 0x1f)) + 63);
      u >>>= 5;
    }
    return out + String.fromCharCode(u + 63);
  };
  const encoded = encodeVal(-1292100) + encodeVal(36821900) + encodeVal(5700) + encodeVal(-4700);
  const pts = decodePolyline6(encoded);
  assert.equal(pts.length, 2);
  assert.ok(Math.abs(pts[0].lat - -1.2921) < 1e-6);
  assert.ok(Math.abs(pts[1].lon - 36.8172) < 1e-6);
  assert.throws(() => decodePolyline6(''), KenyaMapsError);
});

test('client handles API contracts, redirects, oversized responses, and status codes', async () => {
  let mode = 'ok';
  const server = http.createServer((req, res) => {
    if (req.url === '/healthz' || req.url === '/readyz') {
      res.writeHead(mode === 'down' ? 503 : 204);
      res.end();
      return;
    }
    if (req.headers.authorization !== `Bearer ${TOKEN}`) {
      res.writeHead(401, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify({ code: 'unauthorized' }));
      return;
    }
    if (mode === 'redirect') {
      res.writeHead(307, { Location: 'http://127.0.0.1:1/' });
      res.end();
      return;
    }
    if (mode === 'oversize') {
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(' '.repeat(2 * 1024 * 1024 + 64));
      return;
    }
    if (mode === 'no_result') {
      res.writeHead(404, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify({ code: 'no_result' }));
      return;
    }
    if (mode === 'busy') {
      res.writeHead(429, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify({ code: 'busy' }));
      return;
    }
    if (req.url === '/v1/route') {
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify({
        distance_meters: 2345,
        duration_seconds: 166,
        legs: [{ distance_meters: 2345, duration_seconds: 166, shape: 'abc' }],
      }));
      return;
    }
    if (req.url === '/v1/search') {
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify([
        { location: { lat: -1.2647, lon: 36.8019 }, name: 'Westlands', country_code: 'KE' },
      ]));
      return;
    }
    res.writeHead(404);
    res.end();
  });

  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve));
  const address = server.address();
  assert.ok(address && typeof address === 'object');
  const baseUrl = `http://127.0.0.1:${address.port}`;

  try {
    const client = new KenyaMapsClient({ baseUrl, token: TOKEN, timeoutMs: 2000 });
    await client.health();
    await client.ready();

    const route = await client.route({
      waypoints: [{ lat: -1.2921, lon: 36.8219 }, { lat: -1.2647, lon: 36.8019 }],
      profile: 'auto',
    });
    assert.equal(route.distance_meters, 2345);

    const places = await client.search({ query: 'Westlands', bbox: KENYA_BOUNDS, lang: 'en', limit: 5 });
    assert.equal(places.length, 1);
    assert.equal(places[0].name, 'Westlands');

    mode = 'redirect';
    await assert.rejects(() => client.route({ waypoints: [{ lat: -1.29, lon: 36.82 }, { lat: -1.26, lon: 36.80 }] }),
      (err: unknown) => err instanceof KenyaMapsError && err.code === 'unavailable');

    mode = 'oversize';
    await assert.rejects(() => client.route({ waypoints: [{ lat: -1.29, lon: 36.82 }, { lat: -1.26, lon: 36.80 }] }),
      (err: unknown) => err instanceof KenyaMapsError && err.code === 'unavailable');

    mode = 'no_result';
    await assert.rejects(() => client.route({ waypoints: [{ lat: -1.29, lon: 36.82 }, { lat: -1.26, lon: 36.80 }] }),
      (err: unknown) => err instanceof KenyaMapsError && err.code === 'no_result');

    mode = 'busy';
    await assert.rejects(() => client.route({ waypoints: [{ lat: -1.29, lon: 36.82 }, { lat: -1.26, lon: 36.80 }] }),
      (err: unknown) => err instanceof KenyaMapsError && err.code === 'busy');
  } finally {
    await new Promise<void>((resolve) => server.close(() => resolve()));
  }
});

test('ride-hailing methods send their versioned wire requests', async () => {
  const point = { lat: -1.28, lon: 36.81 };
  const points = [point, { lat: -1.31, lon: 36.83 }];
  const route = { distance_meters: 500, duration_seconds: 80, legs: [{ distance_meters: 500, duration_seconds: 80, shape: 'abc' }] };
  const calls: Array<[string, unknown]> = [];
  const client = new KenyaMapsClient({
    baseUrl: 'https://maps.example.org',
    token: TOKEN,
    fetchImpl: async (url, init) => {
      const path = String(url).split('/v1/')[1];
      calls.push([path, JSON.parse(String(init?.body))]);
      const responses: Record<string, unknown> = {
        route: { ...route, alternates: [route] },
        geocode: [{ location: point, name: 'Nairobi', osm_key: 'place' }],
        'reverse-search': [{ location: point, name: 'Nairobi', distance_meters: 0 }],
        snap: { location: point, distance_meters: 5, osm_way_id: 42, side_of_street: 'left' },
      };
      return Response.json(responses[path]);
    },
  });
  assert.equal((await client.route({ waypoints: points, alternates: 1 })).alternates?.[0].duration_seconds, 80);
  assert.equal((await client.geocode({ locality: 'Nairobi', country_code: 'KE' }))[0].osm_key, 'place');
  assert.equal((await client.reverseSearch({ location: point, layers: ['city'], radius_meters: 250 }))[0].distance_meters, 0);
  assert.equal((await client.snap({ location: point, max_distance_meters: 20 })).osm_way_id, 42);
  assert.deepEqual(calls, [
    ['route', { waypoints: points, alternates: 1 }],
    ['geocode', { locality: 'Nairobi', country_code: 'KE' }],
    ['reverse-search', { location: point, layers: ['city'], radius_meters: 250 }],
    ['snap', { location: point, max_distance_meters: 20 }],
  ]);
  await assert.rejects(() => client.route({ waypoints: points, alternates: 1, depart_now: true }), KenyaMapsError);
  await assert.rejects(() => client.geocode({ country_code: 'KE' }), KenyaMapsError);
  await assert.rejects(() => client.reverseSearch({ location: point, layers: ['city', 'city'] }), KenyaMapsError);
  await assert.rejects(() => client.snap({ location: point, max_distance_meters: 1001 }), KenyaMapsError);
  assert.equal(calls.length, 4);
});

test('wrongly-typed and null inputs raise KenyaMapsError, never TypeError', async () => {
  const isInvalidInput = (err: unknown): boolean =>
    err instanceof KenyaMapsError && err.code === 'invalid_input';

  for (const bad of [undefined, null, 42, []]) {
    assert.throws(() => validateToken(bad as never), isInvalidInput);
    assert.throws(() => decodePolyline6(bad as never), isInvalidInput);
    assert.throws(() => validateEndpoint(bad as never), isInvalidInput);
  }
  assert.throws(() => new KenyaMapsClient(null as never), isInvalidInput);
  assert.throws(() => new KenyaMapsClient({ baseUrl: 'https://x.example.org' } as never), isInvalidInput);
  assert.throws(() => new KenyaMapsClient({ baseUrl: 42, token: TOKEN } as never), isInvalidInput);
  assert.throws(() => new KenyaMapsClient({ baseUrl: 'https://x.example.org', token: 123 } as never), isInvalidInput);
  assert.throws(
    () => new KenyaMapsClient({ baseUrl: 'https://x.example.org', token: TOKEN, fetchImpl: 42 } as never),
    isInvalidInput,
  );
  // Trailing-dot loopback hosts are still loopback.
  assert.equal(validateEndpoint('http://localhost.:8086').hostname, 'localhost.');

  const bodies: unknown[] = [];
  const client = new KenyaMapsClient({
    baseUrl: 'https://maps.example.org',
    token: TOKEN,
    fetchImpl: async (_url, init) => {
      bodies.push(JSON.parse(String(init?.body)));
      return Response.json({
        distance_meters: 10, duration_seconds: 5,
        legs: [{ distance_meters: 10, duration_seconds: 5, shape: 'abc' }],
      });
    },
  });

  await assert.rejects(() => client.route(null as never), isInvalidInput);
  await assert.rejects(() => client.search({ query: 123 } as never), isInvalidInput);
  await assert.rejects(() => client.search(null as never), isInvalidInput);
  await assert.rejects(() => client.geocode(null as never), isInvalidInput);
  await assert.rejects(() => client.snap(null as never), isInvalidInput);
  await assert.rejects(() => client.reverseSearch({} as never), isInvalidInput);
  await assert.rejects(
    () => client.route({ waypoints: [{ lat: -1, lon: 36 }, { lat: -2, lon: 37 }], include_directions: 'yes' } as never),
    isInvalidInput,
  );
  await assert.rejects(() => client.health({ aborted: false } as never), isInvalidInput);
  assert.equal(bodies.length, 0);

  // Extra point fields are stripped and null optionals are treated as absent
  // instead of poisoning the wire payload (the server rejects unknown fields).
  await client.route({
    waypoints: [{ lat: -1, lon: 36, label: 'home' } as never, { lat: -2, lon: 37 }],
    profile: null as never,
  });
  assert.deepEqual(bodies[0], { waypoints: [{ lat: -1, lon: 36 }, { lat: -2, lon: 37 }] });

  // A caller-aborted signal is distinguishable from a transport failure.
  const controller = new AbortController();
  controller.abort();
  await assert.rejects(
    () => client.health(controller.signal),
    (err: unknown) => err instanceof KenyaMapsError && err.code === 'aborted',
  );
});

test('forgiving profile, language, layer, and country spellings are normalized', async () => {
  assert.equal(normalizeProfile(' Car '), 'auto');
  assert.equal(normalizeProfile('MOTORBIKE'), 'motorcycle');
  assert.equal(normalizeProfile('motor-scooter'), 'motor_scooter');
  assert.equal(normalizeProfile('walking'), 'pedestrian');
  assert.equal(normalizeProfile(''), undefined);
  assert.throws(() => normalizeProfile('airplane'), KenyaMapsError);
  assert.equal(normalizeLangCode('EN'), 'en');
  assert.equal(normalizeLangCode('en-US'), 'en');
  assert.equal(normalizeLangCode('en_US'), 'en');
  assert.throws(() => normalizeLangCode('eng'), KenyaMapsError);
  assert.deepEqual(normalizeLayers([' City ']), ['city']);
  assert.throws(() => normalizeLayers(['City', 'city']), KenyaMapsError);

  const bodies: unknown[] = [];
  const client = new KenyaMapsClient({
    baseUrl: 'https://maps.example.org',
    token: TOKEN,
    fetchImpl: async (_url, init) => {
      bodies.push(JSON.parse(String(init?.body)));
      return Response.json([]);
    },
  });
  await client.search({ query: 'Nairobi', lang: 'EN-us' as never });
  assert.deepEqual(bodies[0], { query: 'Nairobi', lang: 'en' });
  await client.geocode({ locality: 'Nairobi', country_code: ' ke ', lang: 'SW', layers: [' City '] as never });
  assert.deepEqual(bodies[1], { country_code: 'KE', locality: 'Nairobi', lang: 'sw', layers: ['city'] });
});

test('minimal hand-written fetch mocks do not crash the client', async () => {
  const routeBody = JSON.stringify({
    distance_meters: 10, duration_seconds: 5,
    legs: [{ distance_meters: 10, duration_seconds: 5, shape: 'abc' }],
  });
  // No Headers, no ReadableStream body — the shape a quick Jest/Vitest mock returns.
  const client = new KenyaMapsClient({
    baseUrl: 'https://maps.example.org',
    token: TOKEN,
    fetchImpl: (async () => ({ status: 200, text: async () => routeBody })) as never,
  });
  const route = await client.route({ waypoints: [{ lat: -1, lon: 36 }, { lat: -2, lon: 37 }] });
  assert.equal(route.distance_meters, 10);

  const probeClient = new KenyaMapsClient({
    baseUrl: 'https://maps.example.org',
    token: TOKEN,
    fetchImpl: (async () => ({ status: 204 })) as never,
  });
  await probeClient.health();
});

test('malformed success payloads fail closed as unavailable', async () => {
  const point = { lat: -1.28, lon: 36.81 };
  const client = new KenyaMapsClient({
    baseUrl: 'https://maps.example.org',
    token: TOKEN,
    fetchImpl: async () => Response.json({}),
  });
  const isUnavailable = (err: unknown): boolean =>
    err instanceof KenyaMapsError && err.code === 'unavailable';
  await assert.rejects(() => client.route({ waypoints: [point, point] }), isUnavailable);
  await assert.rejects(() => client.search({ query: 'Nairobi' }), isUnavailable);
  await assert.rejects(() => client.reverse(point), isUnavailable);
});
