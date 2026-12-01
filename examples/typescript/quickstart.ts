import { KENYA_BOUNDS, KenyaMapsClient } from '../../sdk/typescript/index.ts';

const client = new KenyaMapsClient({
  baseUrl: process.env.KENYA_MAPS_URL ?? 'http://127.0.0.1:8086',
  token: process.env.KENYA_MAPS_TOKEN ?? '',
  timeoutMs: 2000,
});

const route = await client.route({
  profile: 'auto',
  waypoints: [
    { lat: -1.2921, lon: 36.8219 },
    { lat: -1.2647, lon: 36.8019 },
  ],
  include_directions: true,
});
console.log('Route:', route.distance_meters, 'm,', route.duration_seconds, 's');

const places = await client.search({
  query: 'Westlands',
  bbox: KENYA_BOUNDS,
  lang: 'en',
  limit: 5,
});
console.log('Places:', places.map((p) => p.name));
