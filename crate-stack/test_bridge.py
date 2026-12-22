import unittest
from unittest.mock import patch
from uuid import uuid4

import bridge


class BridgeTests(unittest.TestCase):
    @patch("bridge.request")
    def test_no_credentials_cannot_access_admin_services(self, request):
        self.assertFalse(bridge.admin(""))
        request.assert_not_called()

    @patch("bridge.request")
    def test_busy_catalogue_uses_labelled_fallback(self, request):
        busy = bridge.HTTPError("", 503, "busy", {}, None)
        self.addCleanup(busy.close)
        request.side_effect = [
            busy,
            {"results": [{"trackId": 123, "trackName": "Perfect", "artistName": "Ed Sheeran"}]},
        ]
        row, = bridge.catalogue("ed sheeran")
        self.assertEqual(row["source"], "itunes")
        self.assertEqual(row["title"], "Perfect")
        self.assertIn("term=ed+sheeran", request.call_args.args[0])

    @patch("bridge.request")
    def test_successful_empty_search_stays_on_musicbrainz(self, request):
        request.return_value = {"recordings": []}
        self.assertEqual(bridge.catalogue("no matches"), [])
        request.assert_called_once()

    @patch("bridge.slsk")
    def test_reconnect_restarts_offline_watchdog(self, slsk):
        slsk.return_value = {"isLoggedIn": False}
        bridge.route("/crate/reconnect", {})
        slsk.assert_called_with("server", method="PUT")

    @patch("bridge.slsk")
    def test_reconnect_preserves_active_session(self, slsk):
        slsk.return_value = {"isLoggedIn": True}
        bridge.route("/crate/reconnect", {})
        slsk.assert_called_once_with("server")

    @patch("bridge.slsk")
    def test_only_confirmed_audio_offers_can_be_enqueued_once(self, slsk):
        file = {"filename": r"artist\album\song.flac", "size": 2500}
        slsk.return_value = [{"username": "a b", "files": [
            file, {"filename": "script.exe", "size": 100},
            {"filename": "../song.mp3", "size": 500},
            {"filename": "large.mp3", "size": 600_000_000},
        ]}]
        row, = bridge.results(str(uuid4()))
        self.assertEqual(row["title"], "song.flac")
        slsk.reset_mock()
        with self.assertRaises(ValueError):
            bridge.enqueue(row["id"], False, "token")
        slsk.assert_not_called()
        slsk.side_effect = [[], {"enqueued": [file], "failed": []}]
        with patch("bridge.request", return_value=[]):
            bridge.enqueue(row["id"], True, "token")
        with self.assertRaises(KeyError):
            bridge.enqueue(row["id"], True, "token")
        slsk.assert_called_with("transfers/downloads/a%20b", [file])

    @patch.dict("os.environ", MUSE_TOKEN="test")
    @patch("bridge.request")
    def test_radio_preserves_similarity_order_and_excludes_seed(self, request):
        request.return_value = [{"item_id": i} for i in ("a", "c", "b", "c")]
        self.assertEqual(bridge.route("/crate/radio", {"id": "a"}), ["c", "b"])

    @patch("bridge.slsk")
    def test_ranks_across_peers_before_truncation_and_skips_locked_files(self, slsk):
        slsk.return_value = [
            {"username": "busy", "files": [{"filename": f"{i}.mp3", "size": 1024, "bitRate": 256}
                                            for i in range(65)]},
            {"username": "ready", "files": [{"filename": "best.mp3", "size": 2000, "bitRate": 320},
                                            {"filename": "private.flac", "size": 2048, "isLocked": True},
                                            {"filename": "song.flac", "size": 3000}]}
        ]
        rows = bridge.results(str(uuid4()))
        self.assertEqual(len(rows), 60)
        self.assertEqual([r["title"] for r in rows[:3]], ["song.flac", "best.mp3", "0.mp3"])

    @patch("bridge.request")
    @patch("bridge.slsk")
    def test_same_recording_in_another_format_is_not_queued(self, slsk, request):
        slsk.return_value = [{"username": "peer", "files": [{"filename": "01 Artist - Song.flac", "size": 12}]}]
        row, = bridge.results(str(uuid4()))
        request.return_value = [{"path": "Album/song.mp3", "title": "Song", "artist": "Artist"}]
        with self.assertRaises(bridge.Duplicate):
            bridge.enqueue(row["id"], True, "token")
        self.assertEqual(slsk.call_count, 1)

    @patch("bridge.request", return_value=[])
    @patch("bridge.slsk")
    def test_active_transfer_blocks_second_peer_and_has_eta(self, slsk, request):
        file = {"filename": "song.flac", "size": 1000}
        slsk.return_value = [{"username": "peer", "files": [file]}]
        row, = bridge.results(str(uuid4()))
        slsk.return_value = [{"directories": [{"files": [dict(file, state="InProgress", bytesTransferred=350,
                                                               averageSpeed=100)]}]}]
        self.assertEqual(bridge.transfers()[0]["eta"], 7)
        with self.assertRaises(bridge.Duplicate):
            bridge.enqueue(row["id"], True, "token")
        slsk.assert_called_with("transfers/downloads")

    @patch("bridge.storage", return_value={"free": 300, "reserve": 200})
    @patch("bridge.request", return_value=[])
    @patch("bridge.slsk")
    def test_reserves_space_for_both_copies(self, slsk, request, storage):
        slsk.return_value = [{"username": "a", "files": [{"filename": "song.mp3", "size": 75}]}]
        row, = bridge.results(str(uuid4()))
        slsk.return_value = []
        with self.assertRaises(bridge.LowSpace):
            bridge.enqueue(row["id"], True, "token")
        slsk.assert_called_with("transfers/downloads")

    @patch("bridge.musicbrainz")
    def test_recent_recordings_filter_by_artist_and_date(self, musicbrainz):
        today = bridge.date.today()
        musicbrainz.return_value = [
            {"artist": "Orchestra", "date": str(today - bridge.timedelta(days=40))},
            {"artist": "Orchestra", "date": str(today)},
            {"artist": "Orchestra", "date": "1970-05-12"},
            {"artist": "Someone else", "date": str(today)},
        ]
        rows = bridge.route("/crate/catalogue", {"query": "Orchestra", "recent": True})
        self.assertEqual([row["date"] for row in rows], [str(today), str(today - bridge.timedelta(days=40))])
        self.assertIn('artistname:"Orchestra" AND firstreleasedate:', musicbrainz.call_args.args[0])
