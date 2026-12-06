import http.server
import json
import os
import tempfile
import threading
import unittest
from unittest.mock import patch

from kenya_maps import (
    KENYA_BOUNDS,
    BusyError,
    InvalidInputError,
    KenyaMapsClient,
    NoResultError,
    Point,
    UnavailableError,
    decode_polyline6,
    haversine_meters,
    load_token,
    normalize_lang_code,
    normalize_layers,
    normalize_profile,
    validate_endpoint,
)

TOKEN = "python-sdk-test-token-0123456789abcdefghijklmnop"


class _StubHandler(http.server.BaseHTTPRequestHandler):
    mode = "ok"

    def log_message(self, fmt: str, *args: object) -> None:
        return

    def do_GET(self) -> None:
        if self.path in ("/healthz", "/readyz"):
            self.send_response(503 if self.mode == "down" else 204)
            self.end_headers()
            return
        self.send_response(404)
        self.end_headers()

    def do_POST(self) -> None:
        length = int(self.headers.get("Content-Length", "0"))
        _ = self.rfile.read(length)
        if self.headers.get("Authorization") != f"Bearer {TOKEN}":
            self._write_json(401, {"code": "unauthorized"})
            return
        if self.mode == "redirect":
            self.send_response(307)
            self.send_header("Location", "http://127.0.0.1:1/")
            self.end_headers()
            return
        if self.mode == "oversize":
            payload = b" " * ((2 << 20) + 64)
            self.send_response(200)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(payload)))
            self.end_headers()
            try:
                self.wfile.write(payload)
            except OSError:
                pass
            return
        if self.mode == "no_result":
            self._write_json(404, {"code": "no_result"})
            return
        if self.mode == "busy":
            self._write_json(429, {"code": "busy"})
            return
        if self.path == "/v1/route":
            self._write_json(
                200,
                {
                    "distance_meters": 2345,
                    "duration_seconds": 166,
                    "legs": [{"distance_meters": 2345, "duration_seconds": 166, "shape": "abc"}],
                },
            )
            return
        if self.path == "/v1/search":
            self._write_json(
                200,
                [{"location": {"lat": -1.2647, "lon": 36.8019}, "name": "Westlands", "country_code": "KE"}],
            )
            return
        self.send_response(404)
        self.end_headers()

    def _write_json(self, status: int, body: object) -> None:
        raw = json.dumps(body).encode("utf-8")
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)


class KenyaMapsPythonSDKTest(unittest.TestCase):
    def setUp(self) -> None:
        _StubHandler.mode = "ok"
        self.server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), _StubHandler)
        self.port = self.server.server_address[1]
        self.thread = threading.Thread(target=self.server.serve_forever, daemon=True)
        self.thread.start()
        self.base_url = f"http://127.0.0.1:{self.port}"

    def tearDown(self) -> None:
        self.server.shutdown()
        self.server.server_close()

    def test_endpoint_policy(self) -> None:
        self.assertEqual(validate_endpoint("https://maps.example.org/"), "https://maps.example.org")
        self.assertEqual(validate_endpoint("http://127.0.0.1:8086"), "http://127.0.0.1:8086")
        self.assertEqual(validate_endpoint("http://maps:8080", allow_private_http=True), "http://maps:8080")
        for bad in (
            "http://maps.example.org",
            "http://maps:8080",
            "https://user:pass@maps.example.org",
            "https://maps.example.org?q=1",
            "https://maps.example.org#frag",
            "https://maps.example.org/a/../b",
        ):
            with self.assertRaises(InvalidInputError):
                validate_endpoint(bad)
        with self.assertRaises(InvalidInputError):
            validate_endpoint("http://169.254.169.254", allow_private_http=True)
        with self.assertRaises(InvalidInputError):
            validate_endpoint("http://8.8.8.8:8080", allow_private_http=True)

    def test_load_token_and_geometry(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            path = os.path.join(tmp, "token")
            with open(path, "w", encoding="ascii") as handle:
                handle.write(TOKEN + "\r\n")
            self.assertEqual(load_token(token_file=path), TOKEN)
            with self.assertRaises(InvalidInputError):
                load_token(token=TOKEN, token_file=path)

        nairobi = Point(-1.2921, 36.8219)
        mombasa = Point(-4.0435, 39.6682)
        dist = haversine_meters(nairobi, mombasa)
        self.assertTrue(435_000 < dist < 445_000)

        def enc(v: int) -> str:
            u = (~(v << 1)) & 0xFFFFFFFF if v < 0 else (v << 1)
            out = []
            while u >= 0x20:
                out.append(chr((0x20 | (u & 0x1F)) + 63))
                u >>= 5
            out.append(chr(u + 63))
            return "".join(out)

        encoded = enc(-1292100) + enc(36821900) + enc(5700) + enc(-4700)
        pts = decode_polyline6(encoded)
        self.assertEqual(len(pts), 2)
        self.assertAlmostEqual(pts[0].lat, -1.2921, places=6)
        self.assertAlmostEqual(pts[1].lon, 36.8172, places=6)

    def test_client_round_trips_and_hardening(self) -> None:
        client = KenyaMapsClient(self.base_url, TOKEN, timeout=2.0)
        client.health()
        client.ready()

        route = client.route([Point(-1.2921, 36.8219), Point(-1.2647, 36.8019)], profile="auto")
        self.assertEqual(route.distance_meters, 2345)

        places = client.search("Westlands", bbox=KENYA_BOUNDS, lang="en", limit=5)
        self.assertEqual(len(places), 1)
        self.assertEqual(places[0].name, "Westlands")

        _StubHandler.mode = "redirect"
        with self.assertRaises(UnavailableError):
            client.route([Point(-1.29, 36.82), Point(-1.26, 36.80)])

        _StubHandler.mode = "oversize"
        with self.assertRaises(UnavailableError):
            client.route([Point(-1.29, 36.82), Point(-1.26, 36.80)])

        _StubHandler.mode = "no_result"
        with self.assertRaises(NoResultError):
            client.route([Point(-1.29, 36.82), Point(-1.26, 36.80)])

        _StubHandler.mode = "busy"
        with self.assertRaises(BusyError):
            client.route([Point(-1.29, 36.82), Point(-1.26, 36.80)])


    def test_ride_hailing_wire_contracts(self) -> None:
        client = KenyaMapsClient(self.base_url, TOKEN)
        point = Point(-1.28, 36.81)
        points = [point, Point(-1.31, 36.83)]
        known = {"location": point.to_dict(), "name": "Nairobi", "osm_key": "place"}
        route = {"distance_meters": 500, "duration_seconds": 80,
                 "legs": [{"distance_meters": 500, "duration_seconds": 80, "shape": "abc"}]}
        with patch.object(client, "_call", side_effect=[
            {**route, "alternates": [route]},
            [known],
            [{**known, "distance_meters": 0}],
            {"location": point.to_dict(), "distance_meters": 5, "osm_way_id": 42, "side_of_street": "left"},
        ]) as wire:
            self.assertEqual(client.route(points, alternates=1).alternates[0].duration_seconds, 80)
            self.assertEqual(client.geocode(country_code="KE", locality="Nairobi")[0].osm_key, "place")
            self.assertEqual(client.reverse_search(point, radius_meters=250, layers=["city"])[0].distance_meters, 0)
            self.assertEqual(client.snap(point, max_distance_meters=20).osm_way_id, 42)
            self.assertEqual([call.args for call in wire.call_args_list], [
                ("route", {"waypoints": [p.to_dict() for p in points], "alternates": 1}),
                ("geocode", {"country_code": "KE", "locality": "Nairobi"}),
                ("reverse-search", {"location": point.to_dict(), "layers": ["city"], "radius_meters": 250}),
                ("snap", {"location": point.to_dict(), "max_distance_meters": 20}),
            ])
            with self.assertRaises(InvalidInputError):
                client.route(points, depart_now=True, alternates=1)
            with self.assertRaises(InvalidInputError):
                client.geocode(country_code="KE")
            with self.assertRaises(InvalidInputError):
                client.reverse_search(point, layers=["city", "city"])
            with self.assertRaises(InvalidInputError):
                client.snap(point, max_distance_meters=1001)
            self.assertEqual(wire.call_count, 4)

    def test_wrong_types_raise_invalid_input_not_type_errors(self) -> None:
        point = Point(-1.28, 36.81)
        with self.assertRaises(InvalidInputError):
            KenyaMapsClient("https://x.example.org", None)  # type: ignore[arg-type]
        with self.assertRaises(InvalidInputError):
            KenyaMapsClient("https://x.example.org", TOKEN, timeout=True)  # type: ignore[arg-type]
        with self.assertRaises(InvalidInputError):
            KenyaMapsClient("https://x.example.org", TOKEN, timeout="2")  # type: ignore[arg-type]
        with self.assertRaises(InvalidInputError):
            KenyaMapsClient(b"https://x.example.org", TOKEN)  # type: ignore[arg-type]
        with self.assertRaises(InvalidInputError):
            KenyaMapsClient("https://x.example.org", TOKEN, allow_private_http="false")  # type: ignore[arg-type]
        with self.assertRaises(InvalidInputError):
            decode_polyline6(123)  # type: ignore[arg-type]
        self.assertEqual(validate_endpoint("http://localhost.:8086", allow_private_http=True), "http://localhost.:8086")

        client = KenyaMapsClient(self.base_url, TOKEN)
        with self.assertRaises(InvalidInputError):
            client.route(None)  # type: ignore[arg-type]
        with self.assertRaises(InvalidInputError):
            client.route("abc")  # type: ignore[arg-type]
        with self.assertRaises(InvalidInputError):
            client.route(point)  # type: ignore[arg-type]
        with self.assertRaises(InvalidInputError):
            client.route([point, point], profile=["auto"])  # type: ignore[arg-type]
        with self.assertRaises(InvalidInputError):
            client.route([point, point], include_directions="yes")  # type: ignore[arg-type]
        with self.assertRaises(InvalidInputError):
            client.search(None)  # type: ignore[arg-type]
        with self.assertRaises(InvalidInputError):
            client.search(123)  # type: ignore[arg-type]
        with self.assertRaises(InvalidInputError):
            client.search("ab", lang=123)  # type: ignore[arg-type]
        with self.assertRaises(InvalidInputError):
            client.geocode(locality="Nairobi", layers=None if False else "city")  # type: ignore[arg-type]

        # Mapping points are accepted as a convenience and validated.
        with patch.object(client, "_call", return_value={
            "distance_meters": 1, "duration_seconds": 2,
            "legs": [{"distance_meters": 1, "duration_seconds": 2, "shape": "x"}],
        }) as wire:
            client.route([{"lat": -1.28, "lon": 36.81}, {"lat": -1.31, "lon": 36.83}])  # type: ignore[list-item]
            self.assertEqual(wire.call_args.args[1], {
                "waypoints": [{"lat": -1.28, "lon": 36.81}, {"lat": -1.31, "lon": 36.83}],
            })
        # layers=None means "no layers", matching the other optional arguments.
        with patch.object(client, "_call", return_value=[]) as wire:
            self.assertEqual(client.geocode(locality="Nairobi", layers=None), [])  # type: ignore[arg-type]
            self.assertNotIn("layers", wire.call_args.args[1])

    def test_forgiving_spellings_are_normalized(self) -> None:
        self.assertEqual(normalize_profile(" Car "), "auto")
        self.assertEqual(normalize_profile("MOTORBIKE"), "motorcycle")
        self.assertEqual(normalize_profile("motor-scooter"), "motor_scooter")
        self.assertEqual(normalize_profile("walking"), "pedestrian")
        self.assertIsNone(normalize_profile(""))
        with self.assertRaises(InvalidInputError):
            normalize_profile("airplane")
        self.assertEqual(normalize_lang_code("EN"), "en")
        self.assertEqual(normalize_lang_code("en-US"), "en")
        self.assertEqual(normalize_lang_code("en_US"), "en")
        with self.assertRaises(InvalidInputError):
            normalize_lang_code("eng")
        self.assertEqual(normalize_layers([" City "]), ["city"])
        with self.assertRaises(InvalidInputError):
            normalize_layers(["City", "city"])

        client = KenyaMapsClient(self.base_url, TOKEN)
        point = Point(-1.28, 36.81)
        with patch.object(client, "_call", return_value=[]) as wire:
            client.search("Nairobi", lang="EN-us")
            self.assertEqual(wire.call_args.args[1], {"query": "Nairobi", "lang": "en"})
            client.geocode(locality="Nairobi", country_code=" ke ", lang="SW", layers=[" City "])
            self.assertEqual(wire.call_args.args[1], {
                "country_code": "KE", "locality": "Nairobi", "lang": "sw", "layers": ["city"],
            })
        valid_route = {"distance_meters": 1, "duration_seconds": 2,
                       "legs": [{"distance_meters": 1, "duration_seconds": 2, "shape": "x"}]}
        with patch.object(client, "_call", return_value=valid_route) as wire:
            client.route([point, point], profile="motorbike")
            self.assertEqual(wire.call_args.args[1]["profile"], "motorcycle")
        with self.assertRaises(InvalidInputError):
            client.route([point, point], profile="hovercraft")

    def test_malformed_responses_raise_unavailable(self) -> None:
        bad_routes = [
            {"legs": [{"shape": "x"}]},  # missing distance/duration keys
            {"distance_meters": "5", "duration_seconds": True,  # strings/bools are not ints
             "legs": [{"distance_meters": 1, "duration_seconds": 2, "shape": "x"}]},
            {"distance_meters": 1, "duration_seconds": 2, "legs": []},
            {"distance_meters": 1, "duration_seconds": 2,
             "legs": [{"distance_meters": 1, "duration_seconds": 2, "shape": 3}]},
        ]
        for bad in bad_routes:
            with self.assertRaises(UnavailableError):
                KenyaMapsClient._parse_route(bad)
        with self.assertRaises(UnavailableError):
            KenyaMapsClient._parse_place({"location": {"lat": float("nan"), "lon": 36}, "name": "x"})
        with self.assertRaises(UnavailableError):
            KenyaMapsClient._parse_place({"location": {"lat": "-1", "lon": 36}, "name": "x"})
        with self.assertRaises(UnavailableError):
            KenyaMapsClient._parse_place({"location": {"lat": -1, "lon": 36}, "name": ["x"]})


if __name__ == "__main__":
    unittest.main()
