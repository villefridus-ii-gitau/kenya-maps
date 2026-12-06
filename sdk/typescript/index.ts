export const MAX_WAYPOINTS = 16;
export const MAX_ROUTE_ALTERNATES = 2;
export const MAX_MATRIX_PAIRS = 100;
export const MAX_TRACE_POINTS = 256;
export const MAX_PLACES = 10;
export const MAX_QUERY_BYTES = 480;
export const MAX_RAW_QUERY_BYTES = 512;
export const MIN_QUERY_RUNES = 2;
export const MIN_TOKEN_LENGTH = 32;
export const MAX_TOKEN_LENGTH = 256;
export const MAX_RESPONSE_BYTES = 2 * 1024 * 1024;
const MAX_POLYLINE_POINTS = 200_000;
const EARTH_RADIUS_METERS = 6_371_000;

export type Profile = 'auto' | 'motorcycle' | 'motor_scooter' | 'truck' | 'bicycle' | 'pedestrian';

const VALID_PROFILES: ReadonlySet<string> = new Set([
  'auto', 'motorcycle', 'motor_scooter', 'truck', 'bicycle', 'pedestrian',
]);

export interface Point {
  lat: number;
  lon: number;
}

export interface BoundingBox {
  min_lon: number;
  min_lat: number;
  max_lon: number;
  max_lat: number;
}

export const KENYA_BOUNDS: Readonly<BoundingBox> = Object.freeze({
  min_lon: 33.9,
  min_lat: -4.72,
  max_lon: 41.91,
  max_lat: 5.51,
});

export interface RouteRequest {
  waypoints: Point[];
  profile?: Profile;
  include_directions?: boolean;
  depart_now?: boolean;
  alternates?: number;
}

export interface TravelTime {
  distance_meters: number;
  duration_seconds: number;
}

export interface Maneuver extends TravelTime {
  instruction: string;
  begin_shape_index: number;
  end_shape_index: number;
}

export interface Leg extends TravelTime {
  shape: string;
  maneuvers?: Maneuver[];
}

export interface Route extends TravelTime {
  legs: Leg[];
  alternates?: Route[];
}

export interface MatrixRequest {
  sources: Point[];
  targets: Point[];
  profile?: Profile;
}

export interface Matrix {
  rows: (TravelTime | null)[][];
}

export interface MatchRequest {
  trace: Point[];
  profile?: Profile;
}

export interface SearchRequest {
  query: string;
  near?: Point;
  bbox?: BoundingBox;
  lang?: string;
  limit?: number;
}

export type PlaceLayer =
  | 'house' | 'street' | 'locality' | 'district' | 'city'
  | 'county' | 'state' | 'country' | 'other';

export interface GeocodeRequest {
  country_code?: string;
  region?: string;
  county?: string;
  locality?: string;
  postcode?: string;
  district?: string;
  house_number?: string;
  street?: string;
  near?: Point;
  bbox?: BoundingBox;
  lang?: string;
  limit?: number;
  layers?: PlaceLayer[];
}

export interface ReverseSearchRequest {
  location: Point;
  radius_meters?: number;
  lang?: string;
  limit?: number;
  layers?: PlaceLayer[];
}

export interface SnapRequest {
  location: Point;
  profile?: Profile;
  max_distance_meters?: number;
}

export interface SnapResult {
  location: Point;
  distance_meters: number;
  osm_way_id?: number;
  side_of_street?: string;
}

export interface Place {
  location: Point;
  name: string;
  street?: string;
  house_number?: string;
  locality?: string;
  county?: string;
  region?: string;
  postcode?: string;
  country_code?: string;
  osm_type?: string;
  osm_id?: number;
  osm_key?: string;
  osm_value?: string;
  distance_meters?: number;
}

export type MapsErrorCode =
  | 'invalid_input'
  | 'unauthorized'
  | 'no_result'
  | 'busy'
  | 'not_configured'
  | 'aborted'
  | 'unavailable';

export class KenyaMapsError extends Error {
  readonly code: MapsErrorCode;
  readonly status?: number;

  constructor(code: MapsErrorCode, message: string, status?: number) {
    super(message);
    this.name = 'KenyaMapsError';
    this.code = code;
    this.status = status;
  }
}

export interface ClientConfig {
  baseUrl: string;
  token: string;
  timeoutMs?: number;
  allowPrivateHttp?: boolean;
  fetchImpl?: typeof fetch;
}

const PLACE_LAYERS: ReadonlySet<string> = new Set([
  'house', 'street', 'locality', 'district', 'city', 'county', 'state', 'country', 'other',
]);

function validateIntegerLimit(value: number | undefined, max: number, field: string): void {
  // null is treated like undefined for optional fields: JS callers routinely
  // pass a nullable variable straight through.
  if (value != null && (!Number.isInteger(value) || value < 0 || value > max)) {
    throw new KenyaMapsError('invalid_input', `${field} must be an integer from 0 to ${max}`);
  }
}

function requireRequestObject(value: unknown, name: string): Record<string, unknown> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) {
    throw new KenyaMapsError('invalid_input', `${name} must be an object`);
  }
  return value as Record<string, unknown>;
}

function pointPayload(point: Point): Point {
  validatePoint(point);
  return { lat: point.lat, lon: point.lon };
}

function bboxPayload(bbox: BoundingBox): BoundingBox {
  validateBoundingBox(bbox);
  return { min_lon: bbox.min_lon, min_lat: bbox.min_lat, max_lon: bbox.max_lon, max_lat: bbox.max_lat };
}

function optionalBoolean(value: unknown, field: string): boolean | undefined {
  if (value == null) return undefined;
  if (typeof value !== 'boolean') {
    throw new KenyaMapsError('invalid_input', `${field} must be a boolean`);
  }
  return value;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function invalidResponse(): KenyaMapsError {
  return new KenyaMapsError('unavailable', 'invalid maps response payload');
}

function assertValidPayload(method: string, parsed: unknown): void {
  const nonNegative = (v: unknown): boolean => typeof v === 'number' && Number.isFinite(v) && v >= 0;
  switch (method) {
    case 'route':
    case 'match': {
      if (!isRecord(parsed) || !nonNegative(parsed.distance_meters) || !nonNegative(parsed.duration_seconds) ||
          !Array.isArray(parsed.legs) || parsed.legs.length === 0) {
        throw invalidResponse();
      }
      for (const leg of parsed.legs as unknown[]) {
        if (!isRecord(leg) || typeof leg.shape !== 'string' || leg.shape === '' ||
            !nonNegative(leg.distance_meters) || !nonNegative(leg.duration_seconds)) {
          throw invalidResponse();
        }
      }
      return;
    }
    case 'matrix':
      if (!isRecord(parsed) || !Array.isArray(parsed.rows)) throw invalidResponse();
      return;
    case 'search':
    case 'geocode':
    case 'reverse-search':
      if (!Array.isArray(parsed)) throw invalidResponse();
      return;
    case 'reverse':
    case 'snap': {
      if (!isRecord(parsed) || !isRecord(parsed.location)) throw invalidResponse();
      try {
        validatePoint(parsed.location as unknown as Point);
      } catch {
        throw invalidResponse();
      }
      return;
    }
    default:
      return;
  }
}

function validateGeocodeOptions(request: { lang?: string; limit?: number; layers?: PlaceLayer[] }): void {
  validateIntegerLimit(request.limit, MAX_PLACES, 'limit');
  if (request.lang != null && (typeof request.lang !== 'string' || !/^[a-z]{2}$/.test(request.lang))) {
    throw new KenyaMapsError('invalid_input', 'lang must be a 2-letter lowercase ISO code');
  }
  const layers = request.layers;
  if (layers !== undefined && (!Array.isArray(layers) || layers.length > PLACE_LAYERS.size ||
      new Set(layers).size !== layers.length || layers.some((layer) => !PLACE_LAYERS.has(layer)))) {
    throw new KenyaMapsError('invalid_input', 'invalid place layers');
  }
}

function isControlChar(str: string): boolean {
  for (let i = 0; i < str.length; i++) {
    const c = str.charCodeAt(i);
    if (c < 0x20 || c === 0x7f) return true;
  }
  return false;
}

function unmapIPv4FromIPv6(bare: string): [number, number, number, number] | undefined {
  // Node WHATWG URL normalizes ::ffff:127.0.0.1 to ::ffff:7f00:1.
  const hexMatch = /^::ffff:([0-9a-f]{1,4}):([0-9a-f]{1,4})$/i.exec(bare);
  if (hexMatch) {
    const hi = parseInt(hexMatch[1], 16);
    const lo = parseInt(hexMatch[2], 16);
    return [(hi >> 8) & 0xff, hi & 0xff, (lo >> 8) & 0xff, lo & 0xff];
  }
  const dottedMatch = /^::ffff:(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/i.exec(bare);
  if (dottedMatch) {
    const octets = dottedMatch.slice(1).map(Number);
    if (octets.every((n) => n >= 0 && n <= 255)) {
      return [octets[0], octets[1], octets[2], octets[3]];
    }
  }
  return undefined;
}

function parseIPv4(bare: string): [number, number, number, number] | undefined {
  const ipv4 = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/.exec(bare);
  if (ipv4) {
    const octets = ipv4.slice(1).map(Number);
    if (octets.every((n) => n >= 0 && n <= 255)) {
      return [octets[0], octets[1], octets[2], octets[3]];
    }
  }
  return unmapIPv4FromIPv6(bare);
}

function isLoopbackHost(host: string): boolean {
  const bare = (host.startsWith('[') && host.endsWith(']') ? host.slice(1, -1) : host).toLowerCase().replace(/\.$/, '');
  if (bare === 'localhost' || bare.endsWith('.localhost') || bare === '::1') return true;
  const ipv4 = parseIPv4(bare);
  return ipv4 !== undefined && ipv4[0] === 127;
}

function isPrivateOrInternalHost(host: string): boolean {
  if (isLoopbackHost(host)) return true;
  const bare = (host.startsWith('[') && host.endsWith(']') ? host.slice(1, -1) : host).toLowerCase().replace(/\.$/, '');
  const ipv4 = parseIPv4(bare);
  if (ipv4) {
    const [a, b] = ipv4;
    // RFC 1918 and CGNAT 100.64.0.0/10; explicitly excludes link-local 169.254.0.0/16 (IMDS).
    if (a === 10) return true;
    if (a === 172 && b >= 16 && b <= 31) return true;
    if (a === 192 && b === 168) return true;
    if (a === 100 && b >= 64 && b <= 127) return true;
    return false;
  }
  if (bare.includes(':')) {
    // IPv6 ULA fc00::/7; excludes fe80::/10 link-local and ::ffff: mapped public IPs.
    return /^f[cd][0-9a-f]{2}:/i.test(bare);
  }
  if (!bare.includes('.')) {
    return /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/.test(bare);
  }
  return ['.internal', '.local', '.svc', '.cluster.local', '.lan', '.home.arpa'].some((s) => bare.endsWith(s));
}

export function validateEndpoint(raw: string, allowPrivateHttp = false): URL {
  if (typeof raw !== 'string' || !raw || raw.trim() !== raw || isControlChar(raw) || raw.includes('#')) {
    throw new KenyaMapsError('invalid_input', 'invalid maps endpoint: include a scheme such as https://maps.example.org');
  }
  let u: URL;
  try {
    u = new URL(raw);
  } catch {
    throw new KenyaMapsError('invalid_input', 'invalid maps endpoint');
  }
  if (!u.hostname || u.username || u.password || u.search || u.hash || raw.endsWith('?')) {
    throw new KenyaMapsError('invalid_input', 'invalid maps endpoint');
  }
  const afterScheme = raw.slice(raw.indexOf('://') + 3);
  const slashIdx = afterScheme.indexOf('/');
  if (slashIdx >= 0) {
    const rawPath = afterScheme.slice(slashIdx);
    if (rawPath.split('/').some((seg) => seg === '..' || seg.toLowerCase() === '%2e%2e')) {
      throw new KenyaMapsError('invalid_input', 'invalid maps endpoint path');
    }
  }
  if (u.protocol === 'https:') return u;
  if (u.protocol === 'http:') {
    if (isLoopbackHost(u.hostname)) return u;
    if (allowPrivateHttp && isPrivateOrInternalHost(u.hostname)) return u;
    throw new KenyaMapsError(
      'invalid_input',
      allowPrivateHttp
        ? 'maps plaintext HTTP endpoint must target loopback or a private/internal host'
        : 'maps endpoint requires HTTPS',
    );
  }
  throw new KenyaMapsError('invalid_input', 'maps endpoint requires HTTPS');
}

/** Validate a public MapLibre style.json URL (HTTPS, or loopback HTTP for local testing). */
export function validateMapStyleURL(raw?: string): URL | undefined {
  if (!raw) return undefined;
  try {
    return validateEndpoint(raw, false);
  } catch {
    return undefined;
  }
}

export function validateToken(token: string): void {
  if (typeof token !== 'string' || token.length < MIN_TOKEN_LENGTH || token.length > MAX_TOKEN_LENGTH) {
    throw new KenyaMapsError('invalid_input', 'maps token must contain 32 to 256 printable non-space ASCII characters (trim surrounding whitespace and newlines)');
  }
  for (let i = 0; i < token.length; i++) {
    const c = token.charCodeAt(i);
    if (c < 0x21 || c > 0x7e) {
      throw new KenyaMapsError('invalid_input', 'maps token must contain 32 to 256 printable non-space ASCII characters (trim surrounding whitespace and newlines)');
    }
  }
}

export function validatePoint(point: Point): void {
  if (
    !point ||
    typeof point.lat !== 'number' ||
    typeof point.lon !== 'number' ||
    !Number.isFinite(point.lat) ||
    !Number.isFinite(point.lon) ||
    point.lat < -90 ||
    point.lat > 90 ||
    point.lon < -180 ||
    point.lon > 180
  ) {
    throw new KenyaMapsError('invalid_input', 'latitude or longitude outside WGS84 range');
  }
}

export function validateBoundingBox(bbox: BoundingBox): void {
  if (
    !bbox ||
    !Number.isFinite(bbox.min_lon) ||
    !Number.isFinite(bbox.min_lat) ||
    !Number.isFinite(bbox.max_lon) ||
    !Number.isFinite(bbox.max_lat) ||
    bbox.min_lat < -90 ||
    bbox.max_lat > 90 ||
    bbox.min_lon < -180 ||
    bbox.max_lon > 180 ||
    bbox.min_lat >= bbox.max_lat ||
    bbox.min_lon >= bbox.max_lon
  ) {
    throw new KenyaMapsError('invalid_input', 'invalid bounding box');
  }
}

const PROFILE_ALIASES = new Map<string, Profile>([
  ['car', 'auto'], ['automobile', 'auto'], ['driving', 'auto'], ['drive', 'auto'], ['vehicle', 'auto'],
  ['motorbike', 'motorcycle'], ['motor_bike', 'motorcycle'], ['motor_cycle', 'motorcycle'],
  ['scooter', 'motor_scooter'], ['moped', 'motor_scooter'], ['motorscooter', 'motor_scooter'],
  ['lorry', 'truck'], ['hgv', 'truck'],
  ['bike', 'bicycle'], ['cycle', 'bicycle'], ['cycling', 'bicycle'],
  ['walk', 'pedestrian'], ['walking', 'pedestrian'], ['foot', 'pedestrian'], ['on_foot', 'pedestrian'],
]);

/**
 * Map forgiving profile spellings to the canonical wire value: whitespace and
 * case are ignored, separators unified, and common synonyms accepted
 * ("car" -> auto, "motorbike" -> motorcycle, "walk" -> pedestrian).
 * Client methods apply this automatically.
 */
export function normalizeProfile(profile?: Profile | string | null): Profile | undefined {
  if (profile == null) return undefined;
  if (typeof profile !== 'string') {
    throw new KenyaMapsError('invalid_input', `unsupported routing profile (valid profiles: ${[...VALID_PROFILES].join(', ')})`);
  }
  const canonical = profile.trim().toLowerCase().replace(/-/g, '_').replace(/_+/g, '_');
  if (canonical === '') return undefined;
  if (VALID_PROFILES.has(canonical)) return canonical as Profile;
  const alias = PROFILE_ALIASES.get(canonical);
  if (alias) return alias;
  throw new KenyaMapsError('invalid_input', `unsupported routing profile (valid profiles: ${[...VALID_PROFILES].join(', ')})`);
}

/** Map "EN", "en-US", and "en_US" to the 2-letter lowercase ISO code "en". */
export function normalizeLangCode(lang?: string | null): string | undefined {
  if (lang == null) return undefined;
  if (typeof lang !== 'string') {
    throw new KenyaMapsError('invalid_input', 'lang must be a 2-letter lowercase ISO code');
  }
  const primary = lang.trim().toLowerCase().split(/[-_]/)[0];
  if (primary === '') return undefined;
  if (!/^[a-z]{2}$/.test(primary)) {
    throw new KenyaMapsError('invalid_input', 'lang must be a 2-letter lowercase ISO code (or a locale such as en-US)');
  }
  return primary;
}

/** Trim/lowercase layer names and validate them against the known set. */
export function normalizeLayers(layers?: readonly string[] | null): PlaceLayer[] | undefined {
  if (layers == null) return undefined;
  if (!Array.isArray(layers)) {
    throw new KenyaMapsError('invalid_input', 'layers must be an array of layer names');
  }
  const normalized = layers.map((layer) => {
    if (typeof layer !== 'string') {
      throw new KenyaMapsError('invalid_input', 'invalid place layers');
    }
    return layer.trim().toLowerCase();
  });
  if (normalized.length > PLACE_LAYERS.size || new Set(normalized).size !== normalized.length ||
      normalized.some((layer) => !PLACE_LAYERS.has(layer))) {
    throw new KenyaMapsError('invalid_input', 'invalid place layers');
  }
  return normalized as PlaceLayer[];
}

export function haversineMeters(a: Point, b: Point): number {
  validatePoint(a);
  validatePoint(b);
  const toRad = Math.PI / 180;
  const dLat = (b.lat - a.lat) * toRad;
  const dLon = (b.lon - a.lon) * toRad;
  const sinLat = Math.sin(dLat / 2);
  const sinLon = Math.sin(dLon / 2);
  const h = Math.min(1, Math.max(0, sinLat * sinLat + Math.cos(a.lat * toRad) * Math.cos(b.lat * toRad) * sinLon * sinLon));
  return 2 * EARTH_RADIUS_METERS * Math.atan2(Math.sqrt(h), Math.sqrt(1 - h));
}

export function decodePolyline6(encoded: string): Point[] {
  if (typeof encoded !== 'string' || encoded === '') {
    throw new KenyaMapsError('invalid_input', 'empty polyline');
  }
  const points: Point[] = [];
  let lat = 0;
  let lon = 0;
  let index = 0;
  const nextSigned = (): number => {
    let result = 0n;
    let shift = 0n;
    while (index < encoded.length) {
      if (shift >= 60n) throw new KenyaMapsError('invalid_input', 'polyline varint overflow');
      const c = encoded.charCodeAt(index++) - 63;
      if (c < 0 || c > 0x3f) throw new KenyaMapsError('invalid_input', 'invalid polyline character');
      result |= BigInt(c & 0x1f) << shift;
      shift += 5n;
      if (c < 0x20) {
        return Number((result & 1n) !== 0n ? -((result >> 1n) + 1n) : result >> 1n);
      }
    }
    throw new KenyaMapsError('invalid_input', 'truncated polyline');
  };
  while (index < encoded.length) {
    if (points.length >= MAX_POLYLINE_POINTS) {
      throw new KenyaMapsError('invalid_input', 'polyline exceeds maximum point count');
    }
    lat += nextSigned();
    lon += nextSigned();
    const pt: Point = { lat: lat / 1e6, lon: lon / 1e6 };
    validatePoint(pt);
    points.push(pt);
  }
  return points;
}

async function cancelQuietly(body: unknown): Promise<void> {
  try {
    await (body as { cancel?: () => Promise<void> } | null)?.cancel?.();
  } catch {
    // Best-effort cancellation of a (possibly mocked) body.
  }
}

async function readBoundedText(response: Response): Promise<string> {
  const headerLen = response.headers?.get?.('content-length');
  if (headerLen != null && Number(headerLen) > MAX_RESPONSE_BYTES) {
    throw new KenyaMapsError('unavailable', 'maps response exceeds limits', response.status);
  }
  // Hand-written fetch mocks in user tests often return a minimal object
  // ({status, text}) without a real ReadableStream body or Headers.
  if (!response.body || typeof response.body.getReader !== 'function') {
    if (typeof response.text === 'function') {
      const text = await response.text();
      if (new TextEncoder().encode(text).length > MAX_RESPONSE_BYTES) {
        throw new KenyaMapsError('unavailable', 'maps response exceeds limits', response.status);
      }
      return text;
    }
    return '';
  }
  const reader = response.body.getReader();
  const chunks: Uint8Array[] = [];
  let total = 0;
  while (true) {
    const { done, value } = await reader.read();
    if (done) break;
    total += value.byteLength;
    if (total > MAX_RESPONSE_BYTES) {
      await cancelQuietly(reader);
      throw new KenyaMapsError('unavailable', 'maps response exceeds limits', response.status);
    }
    chunks.push(value);
  }
  const out = new Uint8Array(total);
  let offset = 0;
  for (const chunk of chunks) {
    out.set(chunk, offset);
    offset += chunk.byteLength;
  }
  return new TextDecoder().decode(out);
}

export class KenyaMapsClient {
  private readonly baseUrl: string;
  private readonly token: string;
  private readonly timeoutMs: number;
  private readonly fetchImpl: typeof fetch;

  constructor(config: ClientConfig) {
    if (!config || typeof config !== 'object' || Array.isArray(config)) {
      throw new KenyaMapsError('invalid_input', 'client config must be an object with baseUrl and token');
    }
    const endpoint = validateEndpoint(config.baseUrl, Boolean(config.allowPrivateHttp));
    validateToken(config.token);
    const timeoutMs = config.timeoutMs ?? 2000;
    if (!Number.isFinite(timeoutMs) || timeoutMs <= 0 || timeoutMs > 30_000) {
      throw new KenyaMapsError('invalid_input', 'maps timeout must be 1 to 30000 ms');
    }
    const fetchImpl = config.fetchImpl ?? globalThis.fetch;
    if (typeof fetchImpl !== 'function') {
      throw new KenyaMapsError('invalid_input', 'fetchImpl must be a function (or run where global fetch is available)');
    }
    if (config.allowPrivateHttp != null && typeof config.allowPrivateHttp !== 'boolean') {
      throw new KenyaMapsError('invalid_input', 'allowPrivateHttp must be a boolean');
    }
    this.baseUrl = endpoint.href.replace(/\/+$/, '');
    this.token = config.token;
    this.timeoutMs = timeoutMs;
    this.fetchImpl = fetchImpl;
  }

  async health(signal?: AbortSignal): Promise<void> {
    await this.probe('healthz', signal);
  }

  async ready(signal?: AbortSignal): Promise<void> {
    await this.probe('readyz', signal);
  }

  async route(request: RouteRequest, signal?: AbortSignal): Promise<Route> {
    requireRequestObject(request, 'route request');
    if (!Array.isArray(request.waypoints) || request.waypoints.length < 2 || request.waypoints.length > MAX_WAYPOINTS) {
      throw new KenyaMapsError('invalid_input', `expected 2 to ${MAX_WAYPOINTS} waypoints`);
    }
    const waypoints = request.waypoints.map(pointPayload);
    const profile = normalizeProfile(request.profile);
    const includeDirections = optionalBoolean(request.include_directions, 'include_directions');
    const departNow = optionalBoolean(request.depart_now, 'depart_now');
    const alternates = request.alternates ?? 0;
    if (!Number.isInteger(alternates) || alternates < 0 || alternates > MAX_ROUTE_ALTERNATES ||
        (alternates > 0 && (waypoints.length !== 2 || departNow))) {
      throw new KenyaMapsError('invalid_input', 'alternatives require two waypoints, static costing and a count from 0 to 2');
    }
    const payload: Record<string, unknown> = { waypoints };
    if (profile !== undefined) payload.profile = profile;
    if (includeDirections) payload.include_directions = true;
    if (departNow) payload.depart_now = true;
    if (alternates) payload.alternates = alternates;
    return this.call<Route>('route', payload, signal);
  }

  async matrix(request: MatrixRequest, signal?: AbortSignal): Promise<Matrix> {
    requireRequestObject(request, 'matrix request');
    if (
      !Array.isArray(request.sources) ||
      !Array.isArray(request.targets) ||
      request.sources.length === 0 ||
      request.targets.length === 0 ||
      request.sources.length * request.targets.length > MAX_MATRIX_PAIRS
    ) {
      throw new KenyaMapsError('invalid_input', `matrix must contain 1 to ${MAX_MATRIX_PAIRS} source-target pairs`);
    }
    const profile = normalizeProfile(request.profile);
    const payload: Record<string, unknown> = {
      sources: request.sources.map(pointPayload),
      targets: request.targets.map(pointPayload),
    };
    if (profile !== undefined) payload.profile = profile;
    return this.call<Matrix>('matrix', payload, signal);
  }

  async match(request: MatchRequest, signal?: AbortSignal): Promise<Route> {
    requireRequestObject(request, 'match request');
    if (!Array.isArray(request.trace) || request.trace.length < 2 || request.trace.length > MAX_TRACE_POINTS) {
      throw new KenyaMapsError('invalid_input', `expected 2 to ${MAX_TRACE_POINTS} trace points`);
    }
    const profile = normalizeProfile(request.profile);
    const payload: Record<string, unknown> = { trace: request.trace.map(pointPayload) };
    if (profile !== undefined) payload.profile = profile;
    return this.call<Route>('match', payload, signal);
  }

  async search(request: SearchRequest, signal?: AbortSignal): Promise<Place[]> {
    requireRequestObject(request, 'search request');
    if (typeof request.query !== 'string') {
      throw new KenyaMapsError('invalid_input', 'query must be a string');
    }
    const raw = request.query;
    const rawBytes = new TextEncoder().encode(raw).length;
    const trimmed = raw.trim();
    const trimmedBytes = new TextEncoder().encode(trimmed).length;
    if (
      rawBytes > MAX_RAW_QUERY_BYTES ||
      trimmedBytes > MAX_QUERY_BYTES ||
      Array.from(trimmed).length < MIN_QUERY_RUNES ||
      isControlChar(raw)
    ) {
      throw new KenyaMapsError('invalid_input', 'invalid search query');
    }
    validateIntegerLimit(request.limit, MAX_PLACES, 'limit');
    const lang = normalizeLangCode(request.lang);
    const payload: Record<string, unknown> = { query: raw };
    if (request.near != null) payload.near = pointPayload(request.near);
    if (request.bbox != null) payload.bbox = bboxPayload(request.bbox);
    if (lang !== undefined) payload.lang = lang;
    if (request.limit != null) payload.limit = request.limit;
    return this.call<Place[]>('search', payload, signal);
  }

  async reverse(location: Point, signal?: AbortSignal): Promise<Place> {
    return this.call<Place>('reverse', pointPayload(location), signal);
  }

  async geocode(request: GeocodeRequest, signal?: AbortSignal): Promise<Place[]> {
    requireRequestObject(request, 'geocode request');
    const componentKeys = ['region', 'county', 'locality', 'postcode', 'district', 'house_number', 'street'] as const;
    const components = componentKeys.map((k) => request[k]);
    const countryCode = typeof request.country_code === 'string'
      ? request.country_code.trim().toUpperCase()
      : request.country_code;
    if (!components.some((x) => typeof x === 'string' && x.trim()) ||
        components.some((x) => x != null && (typeof x !== 'string' ||
          new TextEncoder().encode(x).length > 128 || /[\u0000-\u001f\u007f-\u009f]/.test(x))) ||
        (typeof countryCode === 'string' && countryCode !== '' && !/^[A-Z]{2}$/.test(countryCode)) ||
        (countryCode != null && typeof countryCode !== 'string')) {
      throw new KenyaMapsError('invalid_input', 'invalid address components');
    }
    const lang = normalizeLangCode(request.lang);
    const layers = normalizeLayers(request.layers);
    validateGeocodeOptions({ lang, limit: request.limit, layers });
    const payload: Record<string, unknown> = {};
    if (typeof countryCode === 'string' && countryCode !== '') payload.country_code = countryCode;
    for (const key of componentKeys) {
      const value = request[key];
      if (typeof value === 'string' && value !== '') payload[key] = value;
    }
    if (request.near != null) payload.near = pointPayload(request.near);
    if (request.bbox != null) payload.bbox = bboxPayload(request.bbox);
    if (lang !== undefined) payload.lang = lang;
    if (request.limit != null) payload.limit = request.limit;
    if (layers !== undefined) payload.layers = layers;
    return this.call<Place[]>('geocode', payload, signal);
  }

  async reverseSearch(request: ReverseSearchRequest, signal?: AbortSignal): Promise<Place[]> {
    requireRequestObject(request, 'reverse-search request');
    const lang = normalizeLangCode(request.lang);
    const layers = normalizeLayers(request.layers);
    validateGeocodeOptions({ lang, limit: request.limit, layers });
    validateIntegerLimit(request.radius_meters, 50_000, 'radius_meters');
    const payload: Record<string, unknown> = { location: pointPayload(request.location) };
    if (request.radius_meters != null) payload.radius_meters = request.radius_meters;
    if (lang !== undefined) payload.lang = lang;
    if (request.limit != null) payload.limit = request.limit;
    if (layers !== undefined) payload.layers = layers;
    return this.call<Place[]>('reverse-search', payload, signal);
  }

  async snap(request: SnapRequest, signal?: AbortSignal): Promise<SnapResult> {
    requireRequestObject(request, 'snap request');
    const profile = normalizeProfile(request.profile);
    validateIntegerLimit(request.max_distance_meters, 1000, 'max_distance_meters');
    const payload: Record<string, unknown> = { location: pointPayload(request.location) };
    if (profile !== undefined) payload.profile = profile;
    if (request.max_distance_meters != null) payload.max_distance_meters = request.max_distance_meters;
    return this.call<SnapResult>('snap', payload, signal);
  }

  private mergedSignal(signal?: AbortSignal): AbortSignal {
    if (signal != null && !(signal instanceof AbortSignal)) {
      throw new KenyaMapsError('invalid_input', 'signal must be an AbortSignal');
    }
    let timeout: AbortSignal;
    if (typeof AbortSignal.timeout === 'function') {
      timeout = AbortSignal.timeout(this.timeoutMs);
    } else {
      const controller = new AbortController();
      const timer = setTimeout(() => controller.abort(), this.timeoutMs);
      (timer as { unref?: () => void }).unref?.();
      timeout = controller.signal;
    }
    if (!signal) return timeout;
    if (typeof AbortSignal.any === 'function') return AbortSignal.any([signal, timeout]);
    const controller = new AbortController();
    const abort = (): void => controller.abort();
    if (signal.aborted || timeout.aborted) controller.abort();
    else {
      signal.addEventListener('abort', abort, { once: true });
      timeout.addEventListener('abort', abort, { once: true });
    }
    return controller.signal;
  }

  private transportError(err: unknown, signal?: AbortSignal): KenyaMapsError {
    if (err instanceof KenyaMapsError) return err;
    if (signal?.aborted) return new KenyaMapsError('aborted', 'maps request aborted');
    return new KenyaMapsError('unavailable', 'maps transport failed');
  }

  private async probe(path: string, signal?: AbortSignal): Promise<void> {
    let resp: Response;
    try {
      resp = await this.fetchImpl(`${this.baseUrl}/${path}`, {
        method: 'GET',
        redirect: 'manual',
        signal: this.mergedSignal(signal),
      });
    } catch (err) {
      throw this.transportError(err, signal);
    }
    await cancelQuietly(resp.body);
    if (resp.status !== 204) {
      throw new KenyaMapsError('unavailable', `maps probe failed (HTTP ${resp.status})`, resp.status);
    }
  }

  private async call<T>(method: string, payload: unknown, signal?: AbortSignal): Promise<T> {
    let resp: Response;
    try {
      resp = await this.fetchImpl(`${this.baseUrl}/v1/${method}`, {
        method: 'POST',
        redirect: 'manual',
        headers: {
          'Accept': 'application/json',
          'Content-Type': 'application/json',
          'Authorization': `Bearer ${this.token}`,
        },
        body: JSON.stringify(payload),
        signal: this.mergedSignal(signal),
      });
    } catch (err) {
      throw this.transportError(err, signal);
    }

    if (resp.status >= 300 && resp.status < 400) {
      await cancelQuietly(resp.body);
      throw new KenyaMapsError('unavailable', `maps redirect rejected (HTTP ${resp.status})`, resp.status);
    }
    const raw = await readBoundedText(resp);
    if (resp.status === 200) {
      let parsed: unknown;
      try {
        parsed = JSON.parse(raw) as unknown;
      } catch {
        throw new KenyaMapsError('unavailable', 'invalid maps response payload', resp.status);
      }
      if (parsed === null || parsed === undefined) {
        throw new KenyaMapsError('unavailable', 'invalid maps response payload', resp.status);
      }
      try {
        assertValidPayload(method, parsed);
      } catch {
        throw new KenyaMapsError('unavailable', 'invalid maps response payload', resp.status);
      }
      return parsed as T;
    }
    switch (resp.status) {
      case 400:
      case 413:
      case 415:
        throw new KenyaMapsError('invalid_input', `invalid maps request (HTTP ${resp.status})`, resp.status);
      case 401:
      case 403:
        throw new KenyaMapsError('unauthorized', `maps authorization failed (HTTP ${resp.status})`, resp.status);
      case 404: {
        try {
          const problem = JSON.parse(raw) as { code?: string };
          if (problem?.code === 'no_result') {
            throw new KenyaMapsError('no_result', 'no map result (HTTP 404)', 404);
          }
        } catch (err) {
          if (err instanceof KenyaMapsError) throw err;
        }
        throw new KenyaMapsError('unavailable', 'maps endpoint not found (HTTP 404)', 404);
      }
      case 429:
        throw new KenyaMapsError('busy', 'maps service busy (HTTP 429)', 429);
      case 501:
        throw new KenyaMapsError('not_configured', 'maps capability is not configured (HTTP 501)', 501);
      default:
        throw new KenyaMapsError('unavailable', `maps service unavailable (HTTP ${resp.status})`, resp.status);
    }
  }
}
