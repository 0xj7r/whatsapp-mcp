import os
import sqlite3
import tempfile
import unittest

from whatsapp import list_calls


SCHEMA = """
CREATE TABLE calls (
    call_id TEXT PRIMARY KEY,
    caller_jid TEXT,
    caller_name TEXT,
    chat_jid TEXT,
    is_group BOOLEAN,
    media_type TEXT,
    status TEXT,
    started_at TIMESTAMP,
    ended_at TIMESTAMP
);
"""


class ListCallsTests(unittest.TestCase):
    def setUp(self):
        self._tmpdir = tempfile.TemporaryDirectory()
        self.db_path = os.path.join(self._tmpdir.name, "messages.db")
        conn = sqlite3.connect(self.db_path)
        conn.executescript(SCHEMA)
        rows = [
            (
                "call-answered",
                "15551111111@s.whatsapp.net",
                "Alex",
                "15551111111@s.whatsapp.net",
                0,
                "audio",
                "ended",
                "2026-03-31T12:00:00+00:00",
                "2026-03-31T12:01:30+00:00",
            ),
            (
                "call-missed",
                "15552222222@s.whatsapp.net",
                "Sam",
                "15552222222@s.whatsapp.net",
                0,
                "video",
                "missed",
                "2026-03-31T13:00:00+00:00",
                "2026-03-31T13:00:20+00:00",
            ),
            (
                "call-open",
                "15553333333@s.whatsapp.net",
                None,
                "120363@g.us",
                1,
                "audio",
                "in_progress",
                "2026-03-31T14:00:00+00:00",
                None,
            ),
        ]
        conn.executemany(
            """INSERT INTO calls
               (call_id, caller_jid, caller_name, chat_jid, is_group,
                media_type, status, started_at, ended_at)
               VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)""",
            rows,
        )
        conn.commit()
        conn.close()

    def tearDown(self):
        self._tmpdir.cleanup()

    def test_list_calls_default_order_and_limit(self):
        calls = list_calls(limit=2, db_path=self.db_path)
        self.assertEqual(len(calls), 2)
        self.assertEqual(calls[0]["call_id"], "call-open")
        self.assertEqual(calls[1]["call_id"], "call-missed")
        self.assertTrue(calls[0]["is_group"])
        self.assertEqual(calls[0]["status"], "in_progress")

    def test_list_calls_status_filter(self):
        calls = list_calls(status="missed", db_path=self.db_path)
        self.assertEqual(len(calls), 1)
        self.assertEqual(calls[0]["caller_name"], "Sam")
        self.assertEqual(calls[0]["media_type"], "video")

    def test_list_calls_rejects_invalid_status(self):
        with self.assertRaises(ValueError):
            list_calls(status="ringing", db_path=self.db_path)

    def test_list_calls_missing_db(self):
        with self.assertRaises(FileNotFoundError):
            list_calls(db_path=os.path.join(self._tmpdir.name, "missing.db"))


if __name__ == "__main__":
    unittest.main()
