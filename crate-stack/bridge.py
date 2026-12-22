"""Local Crate integrations. Only the Navidrome server decides who is an admin."""

import heapq
import json
import math
import os
import re
import secrets
import threading
import time
import uuid
from datetime import date, timedelta
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path, PureWindowsPath
from urllib.error import HTTPError
from urllib.parse import quote, urlencode
from urllib.request import Request, urlopen

NAV = os.getenv("NAV_URL", "http://crate-api:4533")
TYPES = {".mp3", ".flac", ".m4a", ".ogg", ".opus"}
offers = {}
offer_lock = threading.Lock()
download_lock = threading.Lock()
music_lock = threading.Lock()
next_query = 0


def request(url, headers=None, body=None, timeout=14, method=None):
    data = json.dumps(body).encode() if body is not None else None
    req = Request(url, data, {"Content-Type": "application/json", **(headers or {})}, method=method)
    with urlopen(req, timeout=timeout) as res:
        payload = res.read(16 * 1024 * 1024)
        return json.loads(payload) if payload else {}


def admin(token):
    if not token.startswith("Bearer "):
        return False
    try:
        result = request(NAV + "/api/library?_end=1", {"X-ND-Authorization": token})
        return isinstance(result, list)
    except HTTPError:
        return False


def catalogue(query, recent=False):
    if not recent:
        return recordings(query, query)
    today = date.today()
    start = today - timedelta(days=365)
    name = query.replace(chr(92), " ").replace('"', " ")
    search = f'artistname:"{name}" AND firstreleasedate:[{start} TO {today}]'
    rows = recordings(search, query)
    return sorted((row for row in rows if str(start) <= row["date"] <= str(today)
                   and normalized(query) in normalized(row["artist"])),
                  key=lambda row: row["date"], reverse=True)


def recordings(search, query):
    try:
        return musicbrainz(search)
    except HTTPError as error:
        if error.code < 500 and error.code not in (408, 429):
            raise
    except (OSError, ValueError):
        pass

    params = urlencode({"term": query, "entity": "song", "limit": 20})
    data = request("https://itunes.apple.com/search?" + params, timeout=7)
    return [
        dict(id=str(item["trackId"]), title=item["trackName"], artist=item["artistName"],
             album=item.get("collectionName"), year=item.get("releaseDate", "")[:4],
             date=item.get("releaseDate", "")[:10], source="itunes", art=item.get("artworkUrl100"))
        for item in data["results"]
    ]


def musicbrainz(query):
    global next_query
    params = urlencode({"query": query, "fmt": "json", "limit": 20})
    with music_lock:
        time.sleep(max(0, next_query - time.monotonic()))
        next_query = time.monotonic() + 1.1
    data = request("https://musicbrainz.org/ws/2/recording?" + params, {
        "User-Agent": "Crate/1.0 (https://github.com/PrswpkWirom/navidrome)"
    }, timeout=5)
    rows = []
    for item in data["recordings"]:
        artist = "".join(a["name"] + a.get("joinphrase", "") for a in item.get("artist-credit", []))
        release = next(iter(item.get("releases", [])), {})
        rows.append(dict(id=item["id"], title=item["title"], artist=artist,
                         album=release.get("title"), release=release.get("id"),
                         date=item.get("first-release-date", ""), year=item.get("first-release-date", "")[:4]))
    return rows


def slsk(path, body=None, method=None):
    return request("http://slskd:5030/api/v0/" + path,
                   {"X-API-Key": os.environ["SLSKD_API_KEY"]}, body, method=method)


def candidates(responses):
    for peer in responses:
        if peer.get("isLocked"):
            continue
        for file in peer.get("files", []):
            path = PureWindowsPath(file["filename"])
            if (file.get("isLocked") or path.suffix.lower() not in TYPES or
                    ".." in path.parts or not 0 < file["size"] <= 500_000_000):
                continue
            yield peer, file, path


def rank(candidate):
    peer, file, path = candidate
    return (path.suffix.lower() != ".flac", -(file.get("bitRate") or 0),
            not peer.get("hasFreeUploadSlot"), peer.get("queueLength") or 0,
            -(peer.get("uploadSpeed") or 0))


def results(search):
    responses = slsk(f"searches/{uuid.UUID(search)}/responses")
    best = heapq.nsmallest(60, candidates(responses), key=rank)
    now = time.monotonic()
    rows = []
    with offer_lock:
        for key in list(offers):
            if offers[key][0] < now:
                del offers[key]
        for peer, file, path in best:
            key = secrets.token_hex(16)
            if len(offers) >= 2000:
                offers.pop(next(iter(offers)))
            offers[key] = (now + 600, peer["username"], dict(filename=file["filename"], size=file["size"]))
            rows.append(dict(id=key, title=path.name, size=file["size"], peer=peer["username"],
                             format=path.suffix[1:].upper(), bitRate=file.get("bitRate"),
                             queue=peer.get("queueLength"), duration=file.get("length")))
    return rows


class LowSpace(Exception):
    pass


def storage():
    path = Path("/state/storage.json")
    if path.exists():
        return dict(json.loads(path.read_text()), reserve=int(os.getenv("RESERVE_MB", "512")) * 1024**2)


class Duplicate(Exception):
    pass


def normalized(text):
    return "".join(c for c in text.casefold() if c.isalnum())


def in_library(filename, token):
    stem = PureWindowsPath(filename).stem
    clean = re.sub(r"^\d{1,3}[.\s_-]+", "", stem)
    artist, _, title = clean.rpartition(" - ")
    title = title.strip() or stem
    params = urlencode({"title": title, "missing": "false", "_end": 100})
    songs = request(NAV + "/api/song?" + params, {"X-ND-Authorization": token})
    for song in songs:
        if normalized(stem) == normalized(PureWindowsPath(song["path"]).stem):
            return True
        if normalized(title) == normalized(song["title"]) and normalized(artist) in [
            normalized(a) for a in song["artist"].split(";") if a.strip()
        ]:
            return True
    return False


def enqueue(key, authorized, token):
    if authorized is not True:
        raise ValueError()
    with offer_lock:
        expires, user, file = offers.pop(key)
    if expires < time.monotonic() or user in (".", ".."):
        raise ValueError()
    name = PureWindowsPath(file["filename"]).name
    if in_library(name, token):
        raise Duplicate()
    with download_lock:
        for row in transfers():
            if (row["title"].casefold() == name.casefold() and row["size"] == file["size"]
                    and not re.search("fail|cancel|reject|abort|error|timedout", row["state"], re.I)):
                raise Duplicate()
        disk = storage()
        if disk and disk["free"] < disk["reserve"] + 2 * file["size"]:
            raise LowSpace()
        result = slsk("transfers/downloads/" + quote(user, safe=""), [file])
    if not result.get("enqueued") or result.get("failed"):
        raise OSError()
    return {"queued": True}


def transfers():
    rows = []
    for peer in slsk("transfers/downloads"):
        for folder in peer["directories"]:
            for file in folder["files"]:
                size = file.get("size") or 0
                remaining = size - (file.get("bytesTransferred") or 0)
                speed = file.get("averageSpeed") or 0
                active = "InProgress" in file["state"]
                rows.append(dict(title=PureWindowsPath(file["filename"]).name,
                                 size=size, speed=speed if active else 0,
                                 eta=math.ceil(remaining / speed) if active and speed > 0 and remaining > 0 else None,
                                 progress=file.get("percentComplete") or 0, state=file["state"]))
    return rows


def route(path, args, token=None):
    if path == "/crate/reconnect":
        server = slsk("server")
        if not server["isLoggedIn"] and not server.get("isTransitioning"):
            slsk("server", method="PUT")
        return {}
    if path == "/crate/status":
        state = Path("/state/imports.json")
        try:
            connected = slsk("server")["isLoggedIn"]
        except (OSError, ValueError, KeyError):
            connected = None
        return dict(connected=connected, storage=storage(),
                    imports=json.loads(state.read_text()) if state.exists() else [])
    if path in ("/crate/catalogue", "/crate/search"):
        query = args["query"].strip()
        if not 2 <= len(query) <= 150:
            raise ValueError()
        if path == "/crate/catalogue":
            return catalogue(query, args.get("recent") is True)
        return {"id": slsk("searches", {"searchText": query})["id"]}
    if path == "/crate/results":
        return results(args["id"])
    if path == "/crate/download":
        return enqueue(args["id"], args.get("authorized"), token)
    if path == "/crate/transfers":
        return transfers()
    if path == "/crate/radio":
        seed = args["id"]
        if not re.fullmatch(r"[\w-]{1,100}", seed):
            raise ValueError()
        params = urlencode({"item_id": seed, "n": 25, "eliminate_duplicates": "true"})
        tracks = request("http://muse:8000/api/similar_tracks?" + params,
                         {"Authorization": "Bearer " + os.environ["MUSE_TOKEN"]})
        return list(dict.fromkeys(t["item_id"] for t in tracks if t["item_id"] != seed))
    raise ValueError()


class Handler(BaseHTTPRequestHandler):
    def respond(self, code, data):
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.send_header("Cache-Control", "no-store")
        self.end_headers()
        self.wfile.write(json.dumps(data).encode())

    def do_POST(self):
        try:
            token = self.headers.get("X-ND-Authorization", "")
            if not admin(token):
                return self.respond(403, {})
            length = int(self.headers.get("Content-Length", "0"))
            if not 0 < length <= 2048:
                raise ValueError()
            args = json.loads(self.rfile.read(length))
            self.respond(200, route(self.path, args, token))
        except LowSpace:
            self.respond(507, {"message": "lowSpace"})
        except Duplicate:
            self.respond(409, {"message": "duplicate"})
        except (KeyError, ValueError, TypeError, AttributeError):
            self.respond(400, {})
        except OSError:
            self.respond(502, {})


if __name__ == "__main__":
    ThreadingHTTPServer(("0.0.0.0", 4833), Handler).serve_forever()
