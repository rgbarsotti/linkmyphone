import json
import pathlib
import sys
import tempfile
import unittest
from datetime import datetime

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parents[1]))
import status


class StatusTests(unittest.TestCase):
    def test_activating_counts_as_running(self):
        self.assertTrue(status.service_running("activating"))
        self.assertTrue(status.service_running("active"))
        self.assertFalse(status.service_running("failed"))
        self.assertFalse(status.service_running("inactive"))
    def test_journal_keeps_only_the_phone_name(self):
        journal = "\n".join([
            "target selected (dcg_client_id=segredo, name=Galaxy, os=Android)",
            "accessToken=nao-pode-sair",
            "<img src='https://example.invalid/tracker'>",
            "peer online (region=centralus, wake=sent)",
            "PLATFORM session ready",
        ])
        payload = status.status_payload(journal, True)
        encoded = json.dumps(payload)
        self.assertEqual(payload["phone"], "Galaxy")
        self.assertEqual(payload["session"], "ready")
        self.assertNotIn("accessToken", encoded)
        self.assertNotIn("example.invalid", encoded)
        self.assertNotIn("segredo", encoded)

    def test_name_stops_before_the_next_field(self):
        line = "target selected (name=Galaxy, accessToken=nao-pode-sair)"
        self.assertEqual(status._name_from_line(line), "Galaxy")
        self.assertEqual(status._name_from_line("name=token=abc, os=Android"), "")

    def test_stopped_service_is_down_even_if_the_log_says_ready(self):
        payload = status.status_payload("PLATFORM session ready", False)
        self.assertEqual(payload["session"], "down")
        self.assertFalse(payload["running"])

    def test_latest_recovering_wins(self):
        journal = "PLATFORM session ready\nsession recovering (reason=network)"
        self.assertEqual(status.phone_from_journal(journal)[1], "recovering")

    def test_ready_after_recovering_is_ready(self):
        journal = "\n".join([
            "PLATFORM session ready",
            "session recovering (reason=network)",
            "peer online",
            "PLATFORM session ready",
        ])
        self.assertEqual(status.phone_from_journal(journal)[1], "ready")

    def test_stale_ready_is_not_connected(self):
        now = datetime.fromisoformat("2026-11-27T18:32:00-03:00")
        old = "2026-11-27T18:28:00-03:00 host app[1]: PLATFORM session ready"
        payload = status.status_payload(old, True, now)
        self.assertEqual(payload["session"], "silent")

    def test_answer_inside_the_probe_gap_stays_ready(self):
        now = datetime.fromisoformat("2026-11-27T18:32:00-03:00")
        line = "2026-11-27T18:31:00-03:00 host app[1]: peer answered"
        self.assertEqual(status.status_payload(line, True, now)["session"], "ready")

    def test_fresh_answer_is_ready(self):
        now = datetime.fromisoformat("2026-11-27T18:32:00-03:00")
        line = "2026-11-27T18:31:40-03:00 host app[1]: peer answered"
        self.assertEqual(status.status_payload(line, True, now)["session"], "ready")

    def test_one_miss_keeps_a_fresh_ready(self):
        now = datetime.fromisoformat("2026-11-27T18:32:00-03:00")
        journal = "\n".join([
            "2026-11-27T18:31:20-03:00 host app[1]: peer answered",
            "2026-11-27T18:31:50-03:00 host app[1]: peer not answering",
            "Linux -> phone published clipboard (bytes=18)",
        ])
        self.assertEqual(status.status_payload(journal, True, now)["session"], "ready")

    def test_two_misses_mean_no_answer(self):
        now = datetime.fromisoformat("2026-11-27T18:32:00-03:00")
        journal = "\n".join([
            "2026-11-27T18:31:00-03:00 host app[1]: PLATFORM session ready",
            "2026-11-27T18:31:20-03:00 host app[1]: peer not answering",
            "2026-11-27T18:31:40-03:00 host app[1]: peer not answering",
        ])
        self.assertEqual(status.status_payload(journal, True, now)["session"], "silent")

    def test_one_wake_miss_keeps_ready(self):
        now = datetime.fromisoformat("2026-11-29T12:32:00-03:00")
        journal = "\n".join([
            "2026-11-29T12:31:00-03:00 host app[1]: PLATFORM session ready",
            "2026-11-29T12:31:40-03:00 host app[1]: session recovering (reason=phone not answering, retry_in=30s)",
        ])
        self.assertEqual(status.status_payload(journal, True, now)["session"], "ready")

    def test_wake_without_the_phone_is_no_answer(self):
        now = datetime.fromisoformat("2026-11-29T12:32:00-03:00")
        journal = "2026-11-29T12:28:33-03:00 host app[1]: session recovering (reason=phone not answering, retry_in=30s)"
        self.assertEqual(status.status_payload(journal, True, now)["session"], "silent")

    def test_recovering_after_silence_stays_recovering(self):
        now = datetime.fromisoformat("2026-11-27T18:32:00-03:00")
        journal = "\n".join([
            "2026-11-27T18:31:30-03:00 host app[1]: peer not answering",
            "2026-11-27T18:31:40-03:00 host app[1]: session recovering",
        ])
        self.assertEqual(status.status_payload(journal, True, now)["session"], "recovering")

    def test_running_without_a_recent_line_is_silent(self):
        now = datetime.fromisoformat("2026-11-27T18:32:00-03:00")
        payload = status.status_payload("target selected (name=Galaxy, os=Android)", True, now)
        self.assertEqual(payload["phone"], "Galaxy")
        self.assertEqual(payload["session"], "silent")

    def test_answer_after_silence_is_ready(self):
        now = datetime.fromisoformat("2026-11-27T18:32:00-03:00")
        journal = "\n".join([
            "2026-11-27T18:31:10-03:00 host app[1]: peer not answering",
            "2026-11-27T18:31:50-03:00 host app[1]: peer answered",
        ])
        self.assertEqual(status.status_payload(journal, True, now)["session"], "ready")

    def test_sms_switch_defaults_off_and_ignores_the_account_file(self):
        self.assertFalse(status.status_payload("PLATFORM session ready", True)["sms"])
        self.assertFalse(status.features_path().endswith("state.json"))
        with tempfile.TemporaryDirectory() as directory:
            path = pathlib.Path(directory) / "features.json"
            path.write_text(json.dumps({"features": [
                {"id": "linkmyphone.messages", "enabled": False},
            ]}), encoding="utf-8")
            self.assertFalse(status.sms_enabled(path))
            path.write_text(json.dumps({"features": [
                {"id": "linkmyphone.messages", "enabled": True},
            ]}), encoding="utf-8")
            self.assertTrue(status.sms_enabled(path))
            self.assertFalse(status.sms_enabled(pathlib.Path(directory) / "missing.json"))


if __name__ == "__main__":
    unittest.main()
