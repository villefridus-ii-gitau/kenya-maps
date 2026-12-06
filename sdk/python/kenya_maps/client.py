"""Typed, zero-dependency HTTP client for self-hosted Kenya Maps."""

from __future__ import annotations

import ipaddress
import json
import math
import os
import re
import ssl
import stat
import urllib.error
import urllib.parse
import urllib.request
from collections.abc import Mapping
from dataclasses import dataclass
from unicodedata import category
from typing import Any, List, Optional, Sequence

MAX_WAYPOINTS = 16
MAX_ROUTE_ALTERNATES = 2
MAX_MATRIX_PAIRS = 100
MAX_TRACE_POINTS = 256
MAX_PLACES = 10
MAX_QUERY_BYTES = 480
MAX_RAW_QUERY_BYTES = 512
MIN_QUERY_RUNES = 2
MIN_TOKEN_LENGTH = 32
MAX_TOKEN_LENGTH = 256
MAX_RESPONSE_BYTES = 2 << 20
_MAX_POLYLINE_POINTS = 200_000
_EARTH_RADIUS_METERS = 6_371_000.0
_CGNAT = ipaddress.ip_network("100.64.0.0/10")
_DNS_LABEL_RE = re.compile(r"^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$")
_LANG_RE = re.compile(r"^[a-z]{2}$")
_INTERNAL_SUFFIXES = (".internal", ".local", ".svc", ".cluster.local", ".lan", ".home.arpa")

PROFILES = frozenset(("auto", "motorcycle", "motor_scooter", "truck", "bicycle", "pedestrian"))


class MapsError(Exception):
    """Base error raised by KenyaMapsClient."""

    def __init__(self, message: str, status: Optional[int] = None) -> None:
        super().__init__(message)
        self.status = status


class InvalidInputError(MapsError):
    pass


class UnauthorizedError(MapsError):
    pass


class NoResultError(MapsError):
    pass


class BusyError(MapsError):
    pass


class NotConfiguredError(MapsError):
    pass


class UnavailableError(MapsError):
    pass


@dataclass(frozen=True)
class Point:
    lat: float
    lon: float

    def validate(self) -> None:
        if (
            not isinstance(self.lat, (int, float))
            or not isinstance(self.lon, (int, float))
            or isinstance(self.lat, bool)
            or isinstance(self.lon, bool)
            or not math.isfinite(self.lat)
            or not math.isfinite(self.lon)
            or not (-90.0 <= self.lat <= 90.0 and -180.0 <= self.lon <= 180.0)
        ):
            raise InvalidInputError("latitude or longitude outside WGS84 range")

    def to_dict(self) -> dict[str, float]:
        self.validate()
        return {"lat": float(self.lat), "lon": float(self.lon)}


@dataclass(frozen=True)
class BoundingBox:
    min_lon: float
    min_lat: float
    max_lon: float
    max_lat: float

    def validate(self) -> None:
        vals = (self.min_lon, self.min_lat, self.max_lon, self.max_lat)
        if any(not isinstance(v, (int, float)) or isinstance(v, bool) or not math.isfinite(v) for v in vals):
            raise InvalidInputError("bounding box coordinates must be finite numbers")
        if not (-90.0 <= self.min_lat < self.max_lat <= 90.0 and -180.0 <= self.min_lon < self.max_lon <= 180.0):
            raise InvalidInputError("invalid bounding box range")

    def to_dict(self) -> dict[str, float]:
        self.validate()
        return {
            "min_lon": float(self.min_lon),
            "min_lat": float(self.min_lat),
            "max_lon": float(self.max_lon),
            "max_lat": float(self.max_lat),
        }


KENYA_BOUNDS = BoundingBox(min_lon=33.90, min_lat=-4.72, max_lon=41.91, max_lat=5.51)


@dataclass(frozen=True)
class TravelTime:
    distance_meters: int
    duration_seconds: int


@dataclass(frozen=True)
class Maneuver:
    distance_meters: int
    duration_seconds: int
    instruction: str
    begin_shape_index: int
    end_shape_index: int


@dataclass(frozen=True)
class Leg:
    distance_meters: int
    duration_seconds: int
    shape: str
    maneuvers: tuple[Maneuver, ...] = ()


@dataclass(frozen=True)
class Route:
    distance_meters: int
    duration_seconds: int
    legs: tuple[Leg, ...]
    alternates: tuple[Route, ...] = ()


@dataclass(frozen=True)
class Matrix:
    rows: tuple[tuple[Optional[TravelTime], ...], ...]


@dataclass(frozen=True)
class Place:
    location: Point
    name: str
    street: str = ""
    house_number: str = ""
    locality: str = ""
    county: str = ""
    region: str = ""
    postcode: str = ""
    country_code: str = ""
    osm_type: str = ""
    osm_id: int = 0
    osm_key: str = ""
    osm_value: str = ""
    distance_meters: Optional[int] = None


@dataclass(frozen=True)
class SnapResult:
    location: Point
    distance_meters: int
    osm_way_id: int = 0
    side_of_street: str = ""


def _validate_integer_limit(value: Optional[int], maximum: int, field: str) -> None:
    if value is not None and (type(value) is not int or not (0 <= value <= maximum)):
        raise InvalidInputError(f"{field} must be an integer from 0 to {maximum}")


def _validate_geocode_options(lang: Optional[str], limit: Optional[int], layers: Sequence[str]) -> None:
    known = frozenset(("house", "street", "locality", "district", "city", "county", "state", "country", "other"))
    _validate_integer_limit(limit, MAX_PLACES, "limit")
    if lang is not None and (not isinstance(lang, str) or (lang != "" and not _LANG_RE.fullmatch(lang))):
        raise InvalidInputError("lang must be a 2-letter lowercase ISO code")
    if layers is None:
        layers = ()
    if isinstance(layers, (str, bytes)) or not isinstance(layers, Sequence):
        raise InvalidInputError("layers must be a sequence of layer names")
    if len(layers) > len(known) or any(not isinstance(layer, str) or layer not in known for layer in layers):
        raise InvalidInputError("invalid place layers")
    if len(set(layers)) != len(layers):
        raise InvalidInputError("duplicate place layers")


def _coerce_point(value: Any, field: str = "point") -> Point:
    """Accept a Point or a {"lat": ..., "lon": ...} mapping; reject everything else cleanly."""
    if isinstance(value, Point):
        value.validate()
        return value
    if isinstance(value, Mapping):
        try:
            point = Point(lat=value["lat"], lon=value["lon"])  # type: ignore[arg-type]
        except KeyError as exc:
            raise InvalidInputError(f"{field} must include lat and lon") from exc
        point.validate()
        return point
    raise InvalidInputError(f"{field} must be a Point or a mapping with lat and lon")


def _coerce_bbox(value: Any, field: str = "bbox") -> BoundingBox:
    if isinstance(value, BoundingBox):
        value.validate()
        return value
    if isinstance(value, Mapping):
        try:
            bbox = BoundingBox(
                min_lon=value["min_lon"], min_lat=value["min_lat"],  # type: ignore[arg-type]
                max_lon=value["max_lon"], max_lat=value["max_lat"],
            )
        except KeyError as exc:
            raise InvalidInputError(f"{field} must include min_lon, min_lat, max_lon, and max_lat") from exc
        bbox.validate()
        return bbox
    raise InvalidInputError(f"{field} must be a BoundingBox or a mapping with min_lon, min_lat, max_lon, and max_lat")


def _coerce_points(value: Any, field: str, minimum: int, maximum: int) -> List[Point]:
    if value is None or isinstance(value, (str, bytes)):
        raise InvalidInputError(f"{field} must be a sequence of points")
    try:
        items = list(value)
    except TypeError as exc:
        raise InvalidInputError(f"{field} must be a sequence of points") from exc
    if not (minimum <= len(items) <= maximum):
        raise InvalidInputError(f"expected {minimum} to {maximum} {field}")
    return [_coerce_point(item, f"{field} entry") for item in items]


_PROFILE_ALIASES = {
    "car": "auto", "automobile": "auto", "driving": "auto", "drive": "auto", "vehicle": "auto",
    "motorbike": "motorcycle", "motor_bike": "motorcycle", "motor_cycle": "motorcycle",
    "scooter": "motor_scooter", "moped": "motor_scooter", "motorscooter": "motor_scooter",
    "lorry": "truck", "hgv": "truck",
    "bike": "bicycle", "cycle": "bicycle", "cycling": "bicycle",
    "walk": "pedestrian", "walking": "pedestrian", "foot": "pedestrian", "on_foot": "pedestrian",
}


def normalize_profile(profile: Optional[str]) -> Optional[str]:
    """Map forgiving profile spellings to the canonical wire value.

    Whitespace and case are ignored, separators are unified, and common
    synonyms are accepted ("car" -> "auto", "motorbike" -> "motorcycle",
    "walk" -> "pedestrian"). Client methods apply this automatically.
    """
    if profile is None:
        return None
    if not isinstance(profile, str):
        raise InvalidInputError(f"unsupported routing profile (valid profiles: {', '.join(sorted(PROFILES))})")
    canonical = re.sub(r"_+", "_", profile.strip().lower().replace("-", "_"))
    if canonical == "":
        return None
    if canonical in PROFILES:
        return canonical
    alias = _PROFILE_ALIASES.get(canonical)
    if alias is not None:
        return alias
    raise InvalidInputError(f"unsupported routing profile (valid profiles: {', '.join(sorted(PROFILES))})")


def _coerce_profile(profile: Optional[str]) -> Optional[str]:
    return normalize_profile(profile)


def normalize_lang_code(lang: Optional[str]) -> Optional[str]:
    """Map "EN", "en-US", and "en_US" to the 2-letter lowercase ISO code "en"."""
    if lang is None:
        return None
    if not isinstance(lang, str):
        raise InvalidInputError("lang must be a 2-letter lowercase ISO code")
    primary = re.split(r"[-_]", lang.strip().lower(), maxsplit=1)[0]
    if primary == "":
        return None
    if not _LANG_RE.fullmatch(primary):
        raise InvalidInputError("lang must be a 2-letter lowercase ISO code (or a locale such as en-US)")
    return primary


def normalize_layers(layers: Optional[Sequence[str]]) -> List[str]:
    """Trim/lowercase layer names and validate them; None means no layers."""
    if layers is None:
        return []
    if isinstance(layers, (str, bytes)) or not isinstance(layers, Sequence):
        raise InvalidInputError("layers must be a sequence of layer names")
    known = frozenset(("house", "street", "locality", "district", "city", "county", "state", "country", "other"))
    normalized = []
    for layer in layers:
        if not isinstance(layer, str):
            raise InvalidInputError("invalid place layers")
        normalized.append(layer.strip().lower())
    if len(normalized) > len(known) or len(set(normalized)) != len(normalized) or any(
        layer not in known for layer in normalized
    ):
        raise InvalidInputError("invalid place layers")
    return normalized


def _coerce_bool_flag(value: Any, field: str) -> bool:
    if not isinstance(value, bool):
        raise InvalidInputError(f"{field} must be a boolean")
    return value


def _has_control_chars(value: str) -> bool:
    return any(ord(ch) < 0x20 or ord(ch) == 0x7F for ch in value)


def _is_loopback_host(host: str) -> bool:
    lower = host.lower().rstrip(".")
    if lower == "localhost" or lower.endswith(".localhost"):
        return True
    try:
        addr = ipaddress.ip_address(lower)
        if isinstance(addr, ipaddress.IPv6Address) and addr.ipv4_mapped is not None:
            addr = addr.ipv4_mapped
        return addr.is_loopback
    except ValueError:
        return False


def _is_private_or_internal_host(host: str) -> bool:
    if _is_loopback_host(host):
        return True
    lower = host.lower().rstrip(".")
    try:
        addr = ipaddress.ip_address(lower)
        if isinstance(addr, ipaddress.IPv6Address) and addr.ipv4_mapped is not None:
            addr = addr.ipv4_mapped
        # Explicitly exclude link-local (169.254.0.0/16, fe80::/10) to block cloud IMDS SSRF.
        if addr.is_link_local:
            return False
        if isinstance(addr, ipaddress.IPv4Address) and addr in _CGNAT:
            return True
        return addr.is_private
    except ValueError:
        pass
    if "." not in lower:
        return bool(_DNS_LABEL_RE.match(lower))
    return lower.endswith(_INTERNAL_SUFFIXES)


def validate_endpoint(raw: str, allow_private_http: bool = False) -> str:
    if not isinstance(raw, str) or not raw or raw.strip() != raw or _has_control_chars(raw) or "#" in raw:
        raise InvalidInputError("invalid maps endpoint: include a scheme such as https://maps.example.org")
    parsed = urllib.parse.urlsplit(raw)
    if not parsed.hostname or parsed.username is not None or parsed.password is not None:
        raise InvalidInputError("invalid maps endpoint")
    if parsed.query or parsed.fragment or raw.endswith("?"):
        raise InvalidInputError("invalid maps endpoint")
    try:
        port = parsed.port
    except ValueError as exc:
        raise InvalidInputError("invalid maps endpoint port") from exc
    if port is not None and not (1 <= port <= 65535):
        raise InvalidInputError("invalid maps endpoint port")
    if ".." in parsed.path.split("/"):
        raise InvalidInputError("invalid maps endpoint path")

    scheme = parsed.scheme.lower()
    if scheme == "https":
        return raw.rstrip("/")
    if scheme == "http":
        if _is_loopback_host(parsed.hostname):
            return raw.rstrip("/")
        if allow_private_http and _is_private_or_internal_host(parsed.hostname):
            return raw.rstrip("/")
        if allow_private_http:
            raise InvalidInputError("maps plaintext HTTP endpoint must target loopback or a private/internal host")
        raise InvalidInputError("maps endpoint requires HTTPS")
    raise InvalidInputError("maps endpoint requires HTTPS (check for a misspelled scheme such as https://)")


def validate_token(token: str) -> None:
    if not isinstance(token, str) or not (MIN_TOKEN_LENGTH <= len(token) <= MAX_TOKEN_LENGTH) or any(
        ord(ch) < 0x21 or ord(ch) > 0x7E for ch in token
    ):
        raise InvalidInputError(
            "maps token must contain 32 to 256 printable non-space ASCII characters "
            "(trim surrounding whitespace and newlines)"
        )


def load_token(token: str = "", token_file: str = "") -> str:
    if token is not None and not isinstance(token, str):
        raise InvalidInputError("maps token must be a string")
    if token_file is not None and token_file != "" and not isinstance(token_file, (str, os.PathLike)):
        raise InvalidInputError("maps token file must be a filesystem path")
    token = token or ""
    if token_file:
        if token.strip():
            raise InvalidInputError("configure one maps token source")
        try:
            st = os.stat(token_file)
            if not stat.S_ISREG(st.st_mode):
                raise InvalidInputError("maps token file must be a regular file")
            with open(token_file, "rb") as handle:
                raw = handle.read(MAX_TOKEN_LENGTH + 16)
        except InvalidInputError:
            raise
        except OSError as exc:
            raise InvalidInputError("cannot read maps token file") from exc
        if len(raw) > MAX_TOKEN_LENGTH + 8:
            raise InvalidInputError("cannot read maps token file")
        # utf-8-sig transparently strips a BOM left by Windows editors.
        token = raw.decode("utf-8-sig", errors="replace").strip()
    else:
        token = token.strip().strip("\ufeff").strip()
    validate_token(token)
    return token


def haversine_meters(a: Point, b: Point) -> float:
    a = _coerce_point(a, "a")
    b = _coerce_point(b, "b")
    to_rad = math.pi / 180.0
    d_lat = (b.lat - a.lat) * to_rad
    d_lon = (b.lon - a.lon) * to_rad
    sin_lat = math.sin(d_lat / 2.0)
    sin_lon = math.sin(d_lon / 2.0)
    h = sin_lat * sin_lat + math.cos(a.lat * to_rad) * math.cos(b.lat * to_rad) * sin_lon * sin_lon
    h = min(1.0, max(0.0, h))
    return 2.0 * _EARTH_RADIUS_METERS * math.atan2(math.sqrt(h), math.sqrt(1.0 - h))


def decode_polyline6(encoded: str) -> list[Point]:
    if not isinstance(encoded, str):
        raise InvalidInputError("polyline must be a string")
    if not encoded:
        raise InvalidInputError("empty polyline")
    points: list[Point] = []
    lat = 0
    lon = 0
    idx = 0
    length = len(encoded)

    def next_signed() -> int:
        nonlocal idx
        result = 0
        shift = 0
        while idx < length:
            if shift >= 60:
                raise InvalidInputError("polyline varint overflow")
            c = ord(encoded[idx]) - 63
            if c < 0 or c > 0x3F:
                raise InvalidInputError("invalid polyline character")
            idx += 1
            result |= (c & 0x1F) << shift
            shift += 5
            if c < 0x20:
                return -((result >> 1) + 1) if (result & 1) else (result >> 1)
        raise InvalidInputError("truncated polyline")

    while idx < length:
        if len(points) >= _MAX_POLYLINE_POINTS:
            raise InvalidInputError("polyline exceeds maximum point count")
        lat += next_signed()
        lon += next_signed()
        pt = Point(lat=lat / 1e6, lon=lon / 1e6)
        pt.validate()
        points.append(pt)
    return points


def _response_int(value: Any, field: str) -> int:
    if type(value) is not int or value < 0:
        raise UnavailableError(f"invalid {field} in maps response")
    return value


def _response_str(value: Any, field: str) -> str:
    if value is None:
        return ""
    if not isinstance(value, str):
        raise UnavailableError(f"invalid {field} in maps response")
    return value


def _response_point(value: Any) -> Point:
    if not isinstance(value, Mapping):
        raise UnavailableError("invalid location in maps response")
    lat, lon = value.get("lat"), value.get("lon")
    if (
        isinstance(lat, bool) or isinstance(lon, bool)
        or not isinstance(lat, (int, float)) or not isinstance(lon, (int, float))
    ):
        raise UnavailableError("invalid location in maps response")
    point = Point(lat=float(lat), lon=float(lon))
    try:
        point.validate()
    except InvalidInputError as exc:
        raise UnavailableError("invalid location in maps response") from exc
    return point


class _NoRedirectHandler(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req: Any, fp: Any, code: int, msg: str, headers: Any, newurl: str) -> None:
        return None


class KenyaMapsClient:
    """Thread-safe, zero-dependency HTTP client for Kenya Maps."""

    def __init__(
        self,
        base_url: str,
        token: str,
        timeout: float = 2.0,
        allow_private_http: bool = False,
        ssl_context: Optional[ssl.SSLContext] = None,
    ) -> None:
        if not isinstance(allow_private_http, bool):
            raise InvalidInputError("allow_private_http must be a boolean")
        if ssl_context is not None and not isinstance(ssl_context, ssl.SSLContext):
            raise InvalidInputError("ssl_context must be an ssl.SSLContext or None")
        self._base_url = validate_endpoint(base_url, allow_private_http=allow_private_http)
        validate_token(token)
        if isinstance(timeout, bool) or not isinstance(timeout, (int, float)) or not math.isfinite(timeout) or timeout <= 0 or timeout > 30.0:
            raise InvalidInputError("maps timeout must be a number, positive and at most 30 seconds")
        self._token = token
        self._timeout = timeout
        if ssl_context is None:
            ssl_context = ssl.create_default_context()
            ssl_context.minimum_version = ssl.TLSVersion.TLSv1_2
        self._opener = urllib.request.build_opener(
            _NoRedirectHandler(),
            urllib.request.HTTPSHandler(context=ssl_context),
        )

    def health(self) -> None:
        self._probe("healthz")

    def ready(self) -> None:
        self._probe("readyz")

    def route(
        self,
        waypoints: Sequence[Point],
        profile: Optional[str] = None,
        include_directions: bool = False,
        depart_now: bool = False,
        alternates: int = 0,
    ) -> Route:
        points = _coerce_points(waypoints, "waypoints", 2, MAX_WAYPOINTS)
        profile = _coerce_profile(profile)
        include_directions = _coerce_bool_flag(include_directions, "include_directions")
        depart_now = _coerce_bool_flag(depart_now, "depart_now")
        if type(alternates) is not int or not (0 <= alternates <= MAX_ROUTE_ALTERNATES) or (
            alternates > 0 and (len(points) != 2 or depart_now)
        ):
            raise InvalidInputError("alternatives require two waypoints, static costing and a count from 0 to 2")
        payload: dict[str, Any] = {"waypoints": [p.to_dict() for p in points]}
        if profile:
            payload["profile"] = profile
        if include_directions:
            payload["include_directions"] = True
        if depart_now:
            payload["depart_now"] = True
        if alternates:
            payload["alternates"] = alternates
        data = self._call("route", payload)
        return self._parse_route(data)

    def matrix(
        self,
        sources: Sequence[Point],
        targets: Sequence[Point],
        profile: Optional[str] = None,
    ) -> Matrix:
        source_points = _coerce_points(sources, "sources", 1, MAX_MATRIX_PAIRS)
        target_points = _coerce_points(targets, "targets", 1, MAX_MATRIX_PAIRS)
        if len(source_points) * len(target_points) > MAX_MATRIX_PAIRS:
            raise InvalidInputError(f"matrix must contain 1 to {MAX_MATRIX_PAIRS} source-target pairs")
        profile = _coerce_profile(profile)
        payload: dict[str, Any] = {
            "sources": [p.to_dict() for p in source_points],
            "targets": [p.to_dict() for p in target_points],
        }
        if profile:
            payload["profile"] = profile
        data = self._call("matrix", payload)
        raw_rows = data.get("rows") if isinstance(data, dict) else None
        if not isinstance(raw_rows, list):
            raise UnavailableError("invalid matrix response")
        rows = []
        for row in raw_rows:
            if not isinstance(row, list):
                raise UnavailableError("invalid matrix response")
            parsed_row: List[Optional[TravelTime]] = []
            for cell in row:
                if cell is None:
                    parsed_row.append(None)
                elif isinstance(cell, dict):
                    parsed_row.append(
                        TravelTime(
                            distance_meters=_response_int(cell.get("distance_meters"), "distance_meters"),
                            duration_seconds=_response_int(cell.get("duration_seconds"), "duration_seconds"),
                        )
                    )
                else:
                    raise UnavailableError("invalid matrix cell")
            rows.append(tuple(parsed_row))
        return Matrix(rows=tuple(rows))

    def match(self, trace: Sequence[Point], profile: Optional[str] = None) -> Route:
        points = _coerce_points(trace, "trace", 2, MAX_TRACE_POINTS)
        profile = _coerce_profile(profile)
        payload: dict[str, Any] = {"trace": [p.to_dict() for p in points]}
        if profile:
            payload["profile"] = profile
        data = self._call("match", payload)
        return self._parse_route(data)

    def search(
        self,
        query: str,
        near: Optional[Point] = None,
        bbox: Optional[BoundingBox] = None,
        lang: Optional[str] = None,
        limit: Optional[int] = None,
    ) -> list[Place]:
        if not isinstance(query, str):
            raise InvalidInputError("query must be a string")
        if len(query.encode("utf-8")) > MAX_RAW_QUERY_BYTES or _has_control_chars(query):
            raise InvalidInputError("invalid search text")
        trimmed = query.strip()
        if len(trimmed.encode("utf-8")) > MAX_QUERY_BYTES or len(trimmed) < MIN_QUERY_RUNES:
            raise InvalidInputError("invalid search text")
        if limit is not None and (type(limit) is not int or not (0 <= limit <= MAX_PLACES)):
            raise InvalidInputError(f"limit must be 0 to {MAX_PLACES}")
        lang = normalize_lang_code(lang)
        payload: dict[str, Any] = {"query": query}
        if near is not None:
            payload["near"] = _coerce_point(near, "near").to_dict()
        if bbox is not None:
            payload["bbox"] = _coerce_bbox(bbox).to_dict()
        if lang is not None:
            payload["lang"] = lang
        if limit is not None:
            payload["limit"] = limit
        data = self._call("search", payload)
        if not isinstance(data, list):
            raise UnavailableError("invalid search response")
        return [self._parse_place(item) for item in data]

    def reverse(self, location: Point) -> Place:
        data = self._call("reverse", _coerce_point(location, "location").to_dict())
        return self._parse_place(data)

    def geocode(
        self, *, country_code: str = "", region: str = "", county: str = "",
        locality: str = "", postcode: str = "", district: str = "",
        house_number: str = "", street: str = "", near: Optional[Point] = None,
        bbox: Optional[BoundingBox] = None, lang: Optional[str] = None,
        limit: Optional[int] = None, layers: Sequence[str] = (),
    ) -> list[Place]:
        if country_code and not isinstance(country_code, str):
            raise InvalidInputError("country_code must be a 2-letter country code")
        if isinstance(country_code, str):
            country_code = country_code.strip().upper()
        fields = {
            "country_code": country_code, "region": region, "county": county,
            "locality": locality, "postcode": postcode, "district": district,
            "house_number": house_number, "street": street,
        }
        lang = normalize_lang_code(lang)
        layers = normalize_layers(layers)
        _validate_geocode_options(lang, limit, layers)
        if country_code and re.fullmatch(r"[A-Z]{2}", country_code) is None:
            raise InvalidInputError("country_code must be a 2-letter country code")
        components = [value for key, value in fields.items() if key != "country_code"]
        try:
            invalid = any(len(value.encode("utf-8")) > 128 or any(category(ch) == "Cc" for ch in value)
                          for value in components)
        except (AttributeError, UnicodeError) as exc:
            raise InvalidInputError("invalid address components") from exc
        if invalid or not any(value.strip() for value in components):
            raise InvalidInputError("invalid address components")
        payload: dict[str, Any] = {key: value for key, value in fields.items() if value}
        if near is not None:
            payload["near"] = _coerce_point(near, "near").to_dict()
        if bbox is not None:
            payload["bbox"] = _coerce_bbox(bbox).to_dict()
        if lang is not None:
            payload["lang"] = lang
        if limit is not None:
            payload["limit"] = limit
        if layers:
            payload["layers"] = list(layers)
        return self._call_places("geocode", payload)

    def reverse_search(
        self, location: Point, *, radius_meters: Optional[int] = None,
        lang: Optional[str] = None, limit: Optional[int] = None,
        layers: Sequence[str] = (),
    ) -> list[Place]:
        payload: dict[str, Any] = {"location": _coerce_point(location, "location").to_dict()}
        lang = normalize_lang_code(lang)
        layers = normalize_layers(layers)
        _validate_geocode_options(lang, limit, layers)
        _validate_integer_limit(radius_meters, 50_000, "radius_meters")
        if radius_meters is not None:
            payload["radius_meters"] = radius_meters
        if lang is not None:
            payload["lang"] = lang
        if limit is not None:
            payload["limit"] = limit
        if layers:
            payload["layers"] = list(layers)
        return self._call_places("reverse-search", payload)

    def _call_places(self, method: str, payload: dict[str, Any]) -> list[Place]:
        data = self._call(method, payload)
        if not isinstance(data, list):
            raise UnavailableError("invalid places response")
        return [self._parse_place(item) for item in data]

    def snap(
        self, location: Point, *, profile: Optional[str] = None,
        max_distance_meters: Optional[int] = None,
    ) -> SnapResult:
        payload: dict[str, Any] = {"location": _coerce_point(location, "location").to_dict()}
        profile = _coerce_profile(profile)
        if profile is not None:
            payload["profile"] = profile
        _validate_integer_limit(max_distance_meters, 1000, "max_distance_meters")
        if max_distance_meters is not None:
            payload["max_distance_meters"] = max_distance_meters
        data = self._call("snap", payload)
        if not isinstance(data, dict):
            raise UnavailableError("invalid snap response")
        snapped = _response_point(data.get("location"))
        meters = _response_int(data.get("distance_meters"), "distance_meters")
        way = _response_int(data.get("osm_way_id", 0), "osm_way_id")
        side = data.get("side_of_street", "")
        if not isinstance(side, str):
            raise UnavailableError("invalid snap response")
        return SnapResult(snapped, meters, way, side)

    def _probe(self, path: str) -> None:
        req = urllib.request.Request(
            f"{self._base_url}/{path}",
            method="GET",
            headers={"Accept": "application/json", "User-Agent": "kenya-maps-python/1"},
        )
        try:
            with self._opener.open(req, timeout=self._timeout) as resp:
                status = resp.status
        except urllib.error.HTTPError as exc:
            code = exc.code
            exc.close()
            raise UnavailableError(f"maps probe failed (HTTP {code})", status=code) from None
        except OSError:
            raise UnavailableError("maps transport failed") from None
        if status != 204:
            raise UnavailableError(f"maps probe failed (HTTP {status})", status=status)

    def _call(self, method: str, payload: dict[str, Any]) -> Any:
        body = json.dumps(payload).encode("utf-8")
        req = urllib.request.Request(
            f"{self._base_url}/v1/{method}",
            data=body,
            method="POST",
            headers={
                "Accept": "application/json",
                "Content-Type": "application/json",
                "Authorization": f"Bearer {self._token}",
                "User-Agent": "kenya-maps-python/1",
            },
        )
        status: int
        raw: bytes
        try:
            with self._opener.open(req, timeout=self._timeout) as resp:
                status = resp.status
                raw = self._read_bounded(resp, status)
        except urllib.error.HTTPError as exc:
            status = exc.code
            try:
                raw = self._read_bounded(exc, status)
            finally:
                exc.close()
        except OSError:
            raise UnavailableError("maps transport failed") from None

        if status == 200:
            try:
                parsed = json.loads(raw.decode("utf-8"))
            except (UnicodeDecodeError, json.JSONDecodeError):
                raise UnavailableError("invalid maps response payload", status=status) from None
            if parsed is None:
                raise UnavailableError("invalid maps response payload", status=status)
            return parsed
        if status in (400, 413, 415):
            raise InvalidInputError(f"invalid maps request (HTTP {status})", status=status)
        if status in (401, 403):
            raise UnauthorizedError(f"maps authorization failed (HTTP {status})", status=status)
        if status == 404:
            try:
                problem = json.loads(raw.decode("utf-8"))
                if isinstance(problem, dict) and problem.get("code") == "no_result":
                    raise NoResultError("no map result (HTTP 404)", status=404)
            except (UnicodeDecodeError, json.JSONDecodeError):
                pass
            raise UnavailableError("maps endpoint not found (HTTP 404)", status=404)
        if status == 429:
            raise BusyError("maps service busy (HTTP 429)", status=429)
        if status == 501:
            raise NotConfiguredError("maps capability is not configured (HTTP 501)", status=501)
        raise UnavailableError(f"maps service unavailable (HTTP {status})", status=status)

    @staticmethod
    def _read_bounded(stream: Any, status: int) -> bytes:
        header_len = stream.headers.get("Content-Length") if getattr(stream, "headers", None) else None
        if header_len is not None:
            try:
                if int(header_len) > MAX_RESPONSE_BYTES:
                    raise UnavailableError("maps response exceeds limits", status=status)
            except (ValueError, TypeError):
                pass
        raw = stream.read(MAX_RESPONSE_BYTES + 1)
        if len(raw) > MAX_RESPONSE_BYTES:
            raise UnavailableError("maps response exceeds limits", status=status)
        return raw

    @staticmethod
    def _parse_route(data: Any, *, allow_alternates: bool = True) -> Route:
        if not isinstance(data, dict) or not isinstance(data.get("legs"), list) or not data["legs"]:
            raise UnavailableError("invalid route response")
        legs = []
        for raw_leg in data["legs"]:
            if not isinstance(raw_leg, dict):
                raise UnavailableError("invalid route response")
            raw_maneuvers = raw_leg.get("maneuvers", [])
            if not isinstance(raw_maneuvers, list):
                raise UnavailableError("invalid route response")
            maneuvers = []
            for m in raw_maneuvers:
                if not isinstance(m, dict):
                    raise UnavailableError("invalid route response")
                begin = m.get("begin_shape_index")
                end = m.get("end_shape_index")
                if type(begin) is not int or type(end) is not int or begin < 0 or end < begin:
                    raise UnavailableError("invalid route response")
                maneuvers.append(
                    Maneuver(
                        distance_meters=_response_int(m.get("distance_meters"), "distance_meters"),
                        duration_seconds=_response_int(m.get("duration_seconds"), "duration_seconds"),
                        instruction=_response_str(m.get("instruction", ""), "instruction"),
                        begin_shape_index=begin,
                        end_shape_index=end,
                    )
                )
            shape = raw_leg.get("shape")
            if not isinstance(shape, str) or shape == "":
                raise UnavailableError("invalid route response")
            legs.append(
                Leg(
                    distance_meters=_response_int(raw_leg.get("distance_meters"), "distance_meters"),
                    duration_seconds=_response_int(raw_leg.get("duration_seconds"), "duration_seconds"),
                    shape=shape,
                    maneuvers=tuple(maneuvers),
                )
            )
        alternates = data.get("alternates", [])
        if not isinstance(alternates, list) or len(alternates) > MAX_ROUTE_ALTERNATES or (
            alternates and not allow_alternates
        ):
            raise UnavailableError("invalid route alternatives response")
        return Route(
            alternates=tuple(KenyaMapsClient._parse_route(item, allow_alternates=False) for item in alternates),
            distance_meters=_response_int(data.get("distance_meters"), "distance_meters"),
            duration_seconds=_response_int(data.get("duration_seconds"), "duration_seconds"),
            legs=tuple(legs),
        )

    @staticmethod
    def _parse_place(data: Any) -> Place:
        if not isinstance(data, dict):
            raise UnavailableError("invalid place response")
        distance = data.get("distance_meters")
        return Place(
            location=_response_point(data.get("location")),
            name=_response_str(data.get("name", ""), "name"),
            street=_response_str(data.get("street", ""), "street"),
            house_number=_response_str(data.get("house_number", ""), "house_number"),
            locality=_response_str(data.get("locality", ""), "locality"),
            county=_response_str(data.get("county", ""), "county"),
            region=_response_str(data.get("region", ""), "region"),
            postcode=_response_str(data.get("postcode", ""), "postcode"),
            country_code=_response_str(data.get("country_code", ""), "country_code"),
            osm_type=_response_str(data.get("osm_type", ""), "osm_type"),
            osm_id=_response_int(data.get("osm_id", 0), "osm_id"),
            osm_key=_response_str(data.get("osm_key", ""), "osm_key"),
            osm_value=_response_str(data.get("osm_value", ""), "osm_value"),
            distance_meters=_response_int(distance, "distance_meters") if distance is not None else None,
        )
