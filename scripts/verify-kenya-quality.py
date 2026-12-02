#!/usr/bin/env python3
"""Make bounded, read-only probes against a deployed Kenya Maps release."""
import argparse
from collections import defaultdict
from concurrent.futures import ThreadPoolExecutor
import ipaddress
import json
import math
from pathlib import Path
import re
import sys
import time
from urllib.error import HTTPError
from urllib.parse import urlsplit
from urllib.request import HTTPRedirectHandler, ProxyHandler, Request, build_opener

MAX_BODY = 2 * 1024 * 1024
DEFAULT_FIXTURE = Path(__file__).resolve().parent / "fixtures/nairobi-smoke.json"


class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def base_url(value):
    """Only TLS and explicitly local HTTP; no auth or query in configuration."""
    url = urlsplit(value)
    local = url.hostname == "localhost"
    if url.hostname:
        try:
            local = local or ipaddress.ip_address(url.hostname).is_loopback
        except ValueError:
            pass
    if (
        not url.hostname or url.username is not None or url.password is not None
        or url.query or url.fragment or (url.scheme != "https" and not (url.scheme == "http" and local))
    ):
        raise ValueError("invalid base URL")
    _ = url.port  # Validate malformed ports before any requests.
    return value.rstrip("/")


def request(url, timeout, token=None, data=None, headers=None, cap=MAX_BODY):
    req = Request(url, headers=headers or {})
    if data is not None:
        req.data = json.dumps(data, allow_nan=False).encode()
        req.add_header("Content-Type", "application/json")
        req.add_header("Authorization", "Bearer " + token)
    opener = build_opener(ProxyHandler({}), NoRedirect())
    try:
        with opener.open(req, timeout=timeout) as response:
            raw = response.read(cap + 1)
            if len(raw) > cap:
                return response.status, response.headers, None
            return response.status, response.headers, raw
    except HTTPError as error:
        with error:
            return error.code, error.headers, None


def distance(a, b):
    x, y, x2, y2 = (math.radians(p[c]) for p in (a, b) for c in ("lat", "lon"))
    h = math.sin((x-x2)/2)**2 + math.cos(x)*math.cos(x2)*math.sin((y-y2)/2)**2
    return 12_742_000 * math.asin(math.sqrt(min(1, max(0, h))))


def point(value):
    return (
        isinstance(value, dict)
        and all(type(value.get(k)) in (int, float) and -lim <= value[k] <= lim
                for k, lim in (("lat", 90), ("lon", 180)))
    )


def polyline_ends(shape):
    coords, values, shift, acc = [0, 0], [], 0, 0
    first = last = None
    count = 0
    for char in shape:
        chunk = ord(char) - 63
        if not 0 <= chunk <= 63 or shift > 35:
            raise ValueError("invalid polyline")
        acc |= (chunk & 31) << shift
        if chunk & 32:
            shift += 5
            continue
        values.append(~(acc >> 1) if acc & 1 else acc >> 1)
        shift = acc = 0
        if len(values) == 2:
            coords = [x + delta for x, delta in zip(coords, values)]
            last = dict(lat=coords[0] / 1e6, lon=coords[1] / 1e6)
            if not point(last):
                raise ValueError("invalid polyline coordinate")
            first = first or last
            count += 1
            values.clear()
    if values or shift or count < 2:
        raise ValueError("truncated polyline")
    return first, last


def positive_trip(value):
    return isinstance(value, dict) and all(
        type(value.get(k)) is int and value[k] > 0
        for k in ("distance_meters", "duration_seconds")
    )


def endpoint_distances(trip, origin, destination):
    if not positive_trip(trip) or not isinstance(trip.get("legs"), list) or not trip["legs"]:
        raise ValueError("invalid trip")
    a, _ = polyline_ends(trip["legs"][0]["shape"])
    _, b = polyline_ends(trip["legs"][-1]["shape"])
    return round(distance(a, origin)), round(distance(b, destination))


def search_ranking(places, fixture):
    if not isinstance(places, list) or not all(isinstance(p, dict) for p in places):
        raise ValueError("invalid search results")
    expected = [v.casefold() for v in fixture["names"]]
    for rank, place in enumerate(places, 1):
        name, loc = place.get("name", ""), place.get("location")
        if (isinstance(name, str) and any(label in name.casefold() for label in expected)
                and point(loc) and distance(loc, fixture["point"]) <= fixture["radius_m"]):
            return rank
    return None


def cors(headers, origin):
    return headers.get("Access-Control-Allow-Origin") in ("*", origin)


def probes(api, assets, origin, data, extended):
    start, end, trace = data["origin"], data["destination"], data["trace"]
    threshold = data["endpoint_radius_m"]
    styles = assets + "/style.json"
    archive = assets + "/kenya.pmtiles"

    def route_check(trip, a, b):
        first, last = endpoint_distances(trip, a, b)
        return max(first, last) <= threshold, {
            "start_error_m": first, "end_error_m": last,
            "distance_meters": trip["distance_meters"], "duration_seconds": trip["duration_seconds"],
        }

    def search_check(rows, fixture):
        rank = search_ranking(rows, fixture)
        return rank is not None and rank <= 3, {"expected_place_rank": rank}

    def reverse_check(place):
        d = round(distance(data["reverse"], place["location"])) if point(place.get("location")) else None
        return d is not None and d <= data["reverse_radius_m"], {"offset_m": d}

    def matrix_check(value):
        rows = value.get("rows")
        ok = isinstance(rows, list) and len(rows) == 2 and all(
            isinstance(row, list) and len(row) == 1 and positive_trip(row[0]) for row in rows
        )
        return ok, {}

    def style_check(value):
        source = value["sources"]["kenya"]
        return (
            value["version"] == 8 and source["url"] == "pmtiles://" + archive
            and source["type"] == "vector" and isinstance(value.get("layers"), list)
            and bool(value["layers"]) and "openstreetmap.org/copyright" in source.get("attribution", "")
        ), {}

    out = [("readiness", api + "/readyz", 204, None, {}, None)]
    for item in data["search"]:
        out.append(("search:" + item["id"], api + "/v1/search", 200,
                    {"query":item["query"], "near":item["point"], "limit":3}, {},
                    lambda rows, fixture=item: search_check(rows, fixture)))
    out.extend([
        ("reverse", api + "/v1/reverse", 200, data["reverse"], {}, reverse_check),
        ("route", api + "/v1/route", 200, {"waypoints":[start, end], "profile":"auto"}, {},
         lambda trip: route_check(trip, start, end)),
        ("matrix", api + "/v1/matrix", 200, {"sources":[start, trace[-1]], "targets":[end]}, {}, matrix_check),
        ("match", api + "/v1/match", 200, {"trace":trace, "profile":"auto"}, {},
         lambda trip: route_check(trip, trace[0], trace[-1])),
        ("style", styles, 200, None, {"Origin":origin}, style_check),
        ("pmtiles", archive, 206, None, {"Range":"bytes=0-7", "Origin":origin}, None),
    ])
    if extended:
        snap_radius = min(1000, math.ceil(threshold))
        reverse_radius = math.ceil(data["reverse_radius_m"])

        def snap_check(value):
            loc = value.get("location")
            offset = distance(start, loc) if point(loc) else None
            reported = value.get("distance_meters")
            ok = (
                offset is not None and type(reported) is int and 0 <= reported <= snap_radius
                and offset <= snap_radius and abs(offset - reported) <= 1
            )
            return ok, {"offset_m":round(offset) if offset is not None else None}

        def reverse_search_check(rows):
            if not isinstance(rows, list) or not 1 <= len(rows) <= 3:
                return False, {"result_count":len(rows) if isinstance(rows, list) else None}
            offsets = []
            for result in rows:
                loc = result.get("location")
                if not point(loc):
                    return False, {"result_count":len(rows)}
                offset = distance(data["reverse"], loc)
                reported = result.get("distance_meters")
                if (offset > reverse_radius or type(reported) is not int
                        or not 0 <= reported <= reverse_radius or abs(offset - reported) > 1):
                    return False, {"result_count":len(rows), "failing_offset_m":round(offset)}
                offsets.append(offset)
            return True, {"result_count":len(rows), "max_offset_m":round(max(offsets))}

        def alternates_check(trip):
            primary_ok, metrics = route_check(trip, start, end)
            rows = trip.get("alternates", [])
            if not isinstance(rows, list) or len(rows) > 2:
                return False, metrics
            valid = all(route_check(route, start, end)[0] and "alternates" not in route for route in rows)
            return primary_ok and valid, dict(metrics, alternate_count=len(rows))

        out.extend([
            ("snap", api + "/v1/snap", 200,
             {"location":start, "profile":"auto", "max_distance_meters":snap_radius}, {}, snap_check),
            ("reverse-search", api + "/v1/reverse-search", 200,
             {"location":data["reverse"], "radius_meters":reverse_radius, "limit":3}, {}, reverse_search_check),
            ("route-alternates", api + "/v1/route", 200,
             {"waypoints":[start, end], "profile":"auto", "alternates":2}, {}, alternates_check),
        ])
    return out


def run_probe(spec, timeout, token):
    name, url, expected, payload, headers, verify = spec
    started = time.perf_counter()
    status, measured = None, {}
    try:
        status, response_headers, raw = request(url, timeout, token, payload, headers,
                                                cap=8 if name == "pmtiles" else MAX_BODY)
        if status != expected:
            reason = "unexpected_status"
        elif raw is None:
            reason = "body_too_large"
        elif name in ("style", "pmtiles") and not cors(response_headers, headers["Origin"]):
            reason = "cors"
        elif name == "pmtiles":
            content_range = re.fullmatch(r"bytes 0-7/(\d+)", response_headers.get("Content-Range", ""))
            exposed = {v.strip().lower() for v in
                       response_headers.get("Access-Control-Expose-Headers", "").split(",")}
            valid = (
                content_range and int(content_range[1]) >= 127 and len(raw) == 8
                and raw[:7] == b"PMTiles" and raw[7] == 3
                and ("content-range" in exposed or "*" in exposed)
            )
            reason = None if valid else "invalid_pmtiles_range"
        elif verify:
            passed, measured = verify(json.loads(raw))
            reason = None if passed else "acceptance_check"
        else:
            reason = None
    except (OSError, TimeoutError):
        reason = "transport"
    except (ValueError, TypeError, KeyError, IndexError, AttributeError, OverflowError):
        reason = "invalid_response"
    return {"probe":name, "status":status, "passed":reason is None, "reason":reason,
            "latency_ms":round((time.perf_counter()-started)*1000, 3), **measured}


def checked_fixture(path):
    fixture = json.loads(path.read_text(encoding="utf-8"))
    safe_id = lambda x: isinstance(x, str) and re.fullmatch(r"[a-z0-9][a-z0-9-]{0,63}", x)
    if not safe_id(fixture["id"]):
        raise ValueError("invalid fixture ID")
    items = fixture["search"]
    trace = fixture["trace"]
    if not (1 <= len(items) <= 25 and 2 <= len(trace) <= 256):
        raise ValueError("invalid fixture dimensions")
    valid_radius = lambda x: type(x) in (int, float) and 0 < x <= 10000
    if not all(point(v) for v in (fixture["origin"], fixture["destination"], fixture["reverse"], *trace)):
        raise ValueError("invalid fixture points")
    if not all(valid_radius(fixture[k]) for k in ("reverse_radius_m", "endpoint_radius_m")):
        raise ValueError("invalid fixture radius")
    seen = set()
    for item in items:
        if not (safe_id(item["id"]) and item["id"] not in seen and point(item["point"])
                and valid_radius(item["radius_m"]) and isinstance(item["query"], str)
                and 2 <= len(item["query"].encode()) <= 480 and isinstance(item["names"], list)
                and item["names"] and all(isinstance(n, str) and n.strip() for n in item["names"])):
            raise ValueError("invalid search fixture")
        seen.add(item["id"])
    return fixture


def percentile95(samples):
    return sorted(samples)[math.ceil(len(samples)*0.95)-1]


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--api", required=True, help="deployed gateway base URL")
    parser.add_argument("--assets", required=True, help="versioned basemap base URL used by style.json")
    parser.add_argument("--browser-origin", default="https://maps-probe.invalid")
    parser.add_argument("--token-file", required=True, type=Path, help="read a bearer token from a file")
    parser.add_argument("--fixture", default=DEFAULT_FIXTURE, type=Path)
    parser.add_argument("--extended", action="store_true", help="probe snap, bounded reverse-search and route alternates")
    parser.add_argument("--repeat", default=1, type=int, help="repetitions per probe, maximum 100")
    parser.add_argument("--workers", default=1, type=int, help="maximum concurrent probes, maximum 16")
    parser.add_argument("--timeout", default=3, type=float, help="per-request socket timeout, seconds")
    parser.add_argument("--max-p95-ms", type=float, help="optional pooled API-only p95 gate, at least 20 repetitions")
    args = parser.parse_args(argv)
    try:
        api, assets, origin = (base_url(x) for x in (args.api, args.assets, args.browser_origin))
        if urlsplit(origin).path:
            raise ValueError("expected origin without path")
        if (not 1 <= args.repeat <= 100 or not 1 <= args.workers <= 16 or not 0 < args.timeout <= 30
                or (args.max_p95_ms is not None
                    and (args.repeat < 20 or not math.isfinite(args.max_p95_ms) or args.max_p95_ms <= 0))):
            raise ValueError("invalid run limits")
        with args.token_file.open("rb") as token_file:
            token = token_file.read(1024).strip().decode("ascii")
        if not re.fullmatch(r"[!-~]{32,256}", token):
            raise ValueError("invalid token")
        fixture = checked_fixture(args.fixture)
        plan = probes(api, assets, origin, fixture, args.extended)
    except (OSError, ValueError, TypeError, KeyError, AttributeError):
        print('{"passed":false,"error":"invalid_configuration"}')
        return 2

    with ThreadPoolExecutor(max_workers=args.workers) as pool:
        result = list(pool.map(lambda spec: run_probe(spec, args.timeout, token), plan * args.repeat))
    samples = [row["latency_ms"] for row in result if row["probe"] not in ("readiness", "style", "pmtiles")]
    p95 = percentile95(samples)
    passed = all(item["passed"] for item in result) and (args.max_p95_ms is None or p95 <= args.max_p95_ms)
    grouped = defaultdict(list)
    for row in result:
        grouped[row["probe"]].append(row)
    breakdown = {name: {"p95_ms": percentile95([r["latency_ms"] for r in rows]),
                        "passed": sum(r["passed"] for r in rows), "samples": len(rows)}
                 for name, rows in grouped.items()}
    print(json.dumps({"report_version":1, "fixture":fixture["id"], "passed":passed, "api_p95_ms":p95,
                      "api_samples":len(samples), "repeat":args.repeat, "workers":args.workers,
                      "max_p95_ms":args.max_p95_ms, "extended":args.extended, "summary_by_probe":breakdown,
                      "results":result}, allow_nan=False))
    return 0 if passed else 1


if __name__ == "__main__":
    sys.exit(main())
