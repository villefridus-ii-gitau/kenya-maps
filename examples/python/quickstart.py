import os

from kenya_maps import KENYA_BOUNDS, KenyaMapsClient, Point, load_token


def main() -> None:
    base_url = os.environ.get("KENYA_MAPS_URL", "http://127.0.0.1:8086")
    token = load_token(
        token=os.environ.get("KENYA_MAPS_TOKEN", ""),
        token_file=os.environ.get("KENYA_MAPS_TOKEN_FILE", ""),
    )
    client = KenyaMapsClient(base_url, token, timeout=2.0)

    route = client.route(
        [Point(-1.2921, 36.8219), Point(-1.2647, 36.8019)],
        profile="auto",
        include_directions=True,
    )
    print(f"Route: {route.distance_meters} m, {route.duration_seconds} s")

    places = client.search("Westlands", bbox=KENYA_BOUNDS, lang="en", limit=5)
    print("Places:", [place.name for place in places])


if __name__ == "__main__":
    main()
