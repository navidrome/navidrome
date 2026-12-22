"""Import completed audio through Beets into a dedicated library directory."""
import hashlib
import json
import os
import shutil
import subprocess
import tempfile
import time
from pathlib import Path
from urllib.request import urlopen
from uuid import UUID

from bridge import TYPES

STATE = Path("/state")
LIBRARY = Path("/library")
INBOX = Path("/downloads")


def add_cover(audio):
    from mediafile import MediaFile

    track = MediaFile(audio)
    if track.images or not track.mb_albumid:
        return
    release = UUID(track.mb_albumid)
    with urlopen(f"https://coverartarchive.org/release/{release}/front-500", timeout=6) as response:
        data = response.read(3_000_001)
    if len(data) <= 3_000_000 and data.startswith((b"\xff\xd8\xff", b"\x89PNG\r\n\x1a\n")):
        track.art = data
        track.save()


def storage_report():
    def usage(folder):
        return sum(path.stat().st_size for path in folder.rglob("*")
                   if not path.is_symlink() and path.is_file() and path.suffix.lower() in TYPES)

    report = dict(inbox=usage(INBOX), library=usage(LIBRARY),
                  free=min(shutil.disk_usage(INBOX).free, shutil.disk_usage(LIBRARY).free))
    temp = STATE / "storage.tmp"
    temp.write_text(json.dumps(report))
    temp.replace(STATE / "storage.json")


def publish(source, key):
    with tempfile.TemporaryDirectory() as tmp:
        out = Path(tmp) / "out"
        out.mkdir()
        subprocess.run(["beet", "-c", "/srv/beets.yaml", "-l", tmp + "/db",
                        "-d", str(out), "import", "-qs", str(source)],
                       timeout=150, check=True)
        audio, = [p for p in out.rglob("*") if p.is_file() and p.suffix.lower() in TYPES]
        target = LIBRARY / audio.relative_to(out)
        target.parent.mkdir(parents=True, exist_ok=True)
        if target.exists():
            return "duplicate"
        # Publish in one step so Navidrome never scans a partial file.
        staged = LIBRARY / ("." + key + ".part")
        try:
            shutil.copyfile(audio, staged)
            try:
                add_cover(staged)
            except Exception:
                # A failed tag write must never publish a partially modified file.
                shutil.copyfile(audio, staged)
            os.link(staged, target)
        finally:
            staged.unlink(missing_ok=True)
        return "imported"


def scan():
    for path in INBOX.rglob("*"):
        if path.is_symlink() or not path.is_file() or path.suffix.lower() not in TYPES:
            continue
        stat = path.stat()
        if stat.st_size > 500_000_000 or time.time() - stat.st_mtime < 15:
            continue
        key = hashlib.sha256(f"{path}:{stat.st_mtime_ns}:{stat.st_size}".encode()).hexdigest()
        marker = STATE / key
        if marker.exists():
            continue
        try:
            result = publish(path, key)
        except (ValueError, subprocess.SubprocessError, OSError):
            result = "review"
        log = STATE / "imports.json"
        rows = json.loads(log.read_text()) if log.exists() else []
        rows.insert(0, {"title": path.name, "state": result})
        temp = STATE / "imports.tmp"
        temp.write_text(json.dumps(rows[:50]))
        temp.replace(log)
        marker.touch()


if __name__ == "__main__":
    next_report = 0
    while True:
        if time.monotonic() >= next_report:
            storage_report()
            next_report = time.monotonic() + 60
        scan()
        time.sleep(12)
