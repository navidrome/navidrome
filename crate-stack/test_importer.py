import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import importer


class ImportTests(unittest.TestCase):
    @patch("importer.subprocess.run")
    def test_no_overwrite_or_repeat_import(self, run):
        def tag(args, **kwargs):
            output = Path(args[args.index("-d") + 1]) / "song.flac"
            output.write_bytes(b"tagged")

        run.side_effect = tag
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            inbox = root / "inbox"
            library = root / "music"
            inbox.mkdir()
            library.mkdir()
            (inbox / "one.flac").write_bytes(b"source")
            (inbox / "two.flac").write_bytes(b"duplicate")
            with patch.multiple(importer, INBOX=inbox, STATE=root, LIBRARY=library), patch(
                "importer.time.time", return_value=9999999999
            ):
                importer.scan()
                target = library / "song.flac"
                self.assertEqual(target.read_bytes(), b"tagged")
                target.write_bytes(b"edited")
                (inbox / "three.flac").write_bytes(b"new")
                importer.scan()
                self.assertEqual(run.call_count, 3)
                self.assertEqual(target.read_bytes(), b"edited")
                self.assertEqual((inbox / "one.flac").read_bytes(), b"source")

    @patch("importer.urlopen")
    def test_cover_is_only_fetched_for_missing_art_with_release_id(self, fetch):
        from unittest.mock import Mock
        from uuid import uuid4

        track = Mock(images=[object()], mb_albumid=str(uuid4()))
        media = Mock()
        media.MediaFile.return_value = track
        with patch.dict("sys.modules", mediafile=media):
            importer.add_cover("song.flac")
            fetch.assert_not_called()
            track.images = []
            fetch.return_value.__enter__.return_value.read.return_value = b"\xff\xd8\xfftest"
            importer.add_cover("song.flac")
            self.assertIn(track.mb_albumid, fetch.call_args.args[0])
            self.assertEqual(track.art, b"\xff\xd8\xfftest")
            track.save.assert_called_once()

    def test_storage_counts_audio_bytes_separately(self):
        import json

        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            inbox = root / "inbox"
            library = root / "music"
            inbox.mkdir()
            library.mkdir()
            (inbox / "original.mp3").write_bytes(b"audio")
            (inbox / "image.jpg").write_bytes(b"cover")
            (library / "tagged.mp3").write_bytes(b"tagged")
            with patch.multiple(importer, INBOX=inbox, STATE=root, LIBRARY=library):
                importer.storage_report()
                storage = json.loads((root / "storage.json").read_text())
                self.assertEqual(storage["inbox"], 5)
                self.assertEqual(storage["library"], 6)
