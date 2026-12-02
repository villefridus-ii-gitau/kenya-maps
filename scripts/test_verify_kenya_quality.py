"""Black-box tests for the release probe, using only a loopback HTTP server."""
import json
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
import subprocess
import sys
import tempfile
import threading
import unittest

ROOT = Path(__file__).resolve().parent
FIXTURE = json.loads((ROOT / "fixtures/nairobi-smoke.json").read_text())
TOKEN = "test-only-bearer-never-print-this-value"


def shape(*points):
    out = []
    previous = [0, 0]
    for point in points:
        for i, key in enumerate(("lat", "lon")):
            coordinate = round(point[key] * 1_000_000)
            delta = coordinate - previous[i]
            previous[i] = coordinate
            item = ~(delta << 1) if delta < 0 else delta << 1
            while item >= 32:
                out.append(chr((item & 31 | 32) + 63))
                item >>= 5
            out.append(chr(item + 63))
    return "".join(out)


class Handler(BaseHTTPRequestHandler):
    def log_message(self, *_args):
        pass

    def send(self, status, body=b"", headers=None):
        if not isinstance(body, bytes):
            body = json.dumps(body).encode()
        self.send_response(status)
        self.send_header("Content-Length", str(len(body)))
        for k, v in (headers or {}).items():
            self.send_header(k, v)
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        if self.headers.get("Authorization"):
            return self.send(403)
        if self.path == "/gateway/readyz":
            return self.send(204)
        cors = {"Access-Control-Allow-Origin": "*"}
        if self.path == "/maps/style.json":
            return self.send(200, {
                "version":8, "layers":[{}], "sources":{"kenya":{
                    "url":f"pmtiles://{self.server.base}/maps/kenya.pmtiles",
                    "attribution":"https://www.openstreetmap.org/copyright", "type":"vector",
                }},
            }, cors)
        if self.path == "/maps/kenya.pmtiles":
            if self.headers.get("Range") != "bytes=0-7":
                return self.send(400)
            cors["Content-Range"] = "bytes 0-7/1024"
            cors["Access-Control-Expose-Headers"] = "Accept-Ranges, content-range"
            return self.send(206, b"PMTiles\x02" if self.server.mode == "range" else b"PMTiles\x03", cors)
        return self.send(404)

    def do_POST(self):
        if self.headers.get("Authorization") != "Bearer " + TOKEN:
            return self.send(401)
        value = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        trip = {"distance_meters":200, "duration_seconds":30}
        endpoint = self.path.removeprefix("/gateway/v1/")
        if self.path == "/collect":
            self.server.redirect_followed = True
            return self.send(502)
        if self.server.mode == "redirect":
            return self.send(307, headers={"Location": self.server.base + "/collect"})
        if endpoint in ("match", "route"):
            points = value["trace"] if endpoint == "match" else value["waypoints"]
            route = dict(trip, legs=[{"shape":shape(points[0], points[-1])}])
            if value.get("alternates") and self.server.mode == "bad-alternates":
                route["alternates"] = [dict(trip, legs=[{"shape":shape(
                    {"lat":0,"lon":0}, {"lat":1,"lon":1})}])]
            return self.send(200, route)
        if endpoint == "snap":
            return self.send(200, {"location":value["location"], "distance_meters":0})
        if endpoint == "reverse-search":
            loc = value["location"]
            if self.server.mode == "too-far":
                loc = {"lat":0, "lon":0}
            return self.send(200, [{"location":loc, "distance_meters":0}])
        if endpoint == "matrix":
            return self.send(200, {"rows":[[trip],[trip]]})
        if endpoint == "reverse":
            return self.send(200, {"location":value})
        if endpoint == "search":
            item = next(x for x in FIXTURE["search"] if x["query"] == value["query"])
            name = "Unrelated result" if self.server.mode == "search" else item["names"][0]
            return self.send(200, [{"name":name, "location":item["point"]}])
        return self.send(404)


class QualityCheckTest(unittest.TestCase):
    def setUp(self):
        self.server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        self.server.base = "http://127.0.0.1:" + str(self.server.server_port)
        self.server.mode = "good"
        self.server.redirect_followed = False
        self.thread = threading.Thread(target=self.server.serve_forever, kwargs={"poll_interval":0.05}, daemon=True)
        self.thread.start()
        self.dir = tempfile.TemporaryDirectory()
        self.token_path = Path(self.dir.name) / "token"
        self.token_path.write_text(TOKEN)

    def tearDown(self):
        self.server.shutdown()
        self.server.server_close()
        self.thread.join()
        self.dir.cleanup()

    def invoke(self, *extra):
        process = subprocess.run(
            [sys.executable, str(ROOT / "verify-kenya-quality.py"),
             "--api", self.server.base + "/gateway", "--assets", self.server.base + "/maps",
             "--token-file", str(self.token_path), *extra],
            capture_output=True, text=True, timeout=10, check=False,
        )
        self.assertNotIn(TOKEN, process.stdout + process.stderr)
        self.assertNotIn(self.server.base, process.stdout + process.stderr)
        self.assertEqual(process.stderr, "")
        return process.returncode, json.loads(process.stdout)

    def test_pass(self):
        code, result = self.invoke("--repeat", "2", "--workers", "3")
        self.assertEqual(code, 0)
        self.assertTrue(result["passed"])
        self.assertEqual(result["api_samples"], 12)
        self.assertEqual(len(result["results"]), 18)
        self.assertEqual(result["summary_by_probe"]["route"]["passed"], 2)

    def test_extended_allows_no_valid_alternates(self):
        code, result = self.invoke("--extended")
        self.assertEqual(code, 0)
        self.assertTrue(result["extended"])
        rows = {r["probe"]:r for r in result["results"]}
        self.assertEqual(rows["route-alternates"]["alternate_count"], 0)
        self.assertTrue(rows["snap"]["passed"])
        self.assertTrue(rows["reverse-search"]["passed"])

    def test_extended_rejects_far_reverse_result(self):
        self.server.mode = "too-far"
        code, result = self.invoke("--extended")
        self.assertEqual(code, 1)
        self.assertFalse(result["summary_by_probe"]["reverse-search"]["passed"])

    def test_extended_rejects_bad_alternate_geometry(self):
        self.server.mode = "bad-alternates"
        code, result = self.invoke("--extended")
        self.assertEqual(code, 1)
        self.assertFalse(result["summary_by_probe"]["route-alternates"]["passed"])

    def test_bad_pmtiles_version(self):
        self.server.mode = "range"
        code, result = self.invoke()
        self.assertEqual(code, 1)
        self.assertIn("invalid_pmtiles_range", [x["reason"] for x in result["results"]])

    def test_search_needs_semantics_not_just_http_200(self):
        self.server.mode = "search"
        code, result = self.invoke()
        self.assertEqual(code, 1)
        self.assertIn("acceptance_check", [x["reason"] for x in result["results"]])

    def test_refuses_redirects(self):
        self.server.mode = "redirect"
        code, result = self.invoke()
        self.assertEqual(code, 1)
        self.assertIn(307, [x["status"] for x in result["results"]])
        self.assertFalse(self.server.redirect_followed)

    def test_latency_gate_requires_multiple_samples(self):
        code, result = self.invoke("--repeat", "2", "--max-p95-ms", "250")
        self.assertEqual(code, 2)
        self.assertEqual(result["error"], "invalid_configuration")

    def test_refuses_nonlocal_http(self):
        code, result = self.invoke("--api", "http://example.org")
        self.assertEqual(code, 2)
        self.assertEqual(result["error"], "invalid_configuration")


if __name__ == "__main__":
    unittest.main()
