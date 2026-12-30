import json
import os
import subprocess
import sys
import tempfile
import unittest

import support
import confluence_config
from confluence_sync import PASS, SCOPE, WATERMARK, scope_record
from fake_confluence import FakeConfluence

COMMAND = os.path.join(support.ASSETS, "confluence.py")


class CommandTests(unittest.TestCase):
    """confluence.py as the job runs it, with a fake ordosw and a fake Confluence."""

    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.root = directory.name
        self.state = os.path.join(self.root, "ordosw")
        self.workdir = os.path.join(self.root, "work")
        os.makedirs(self.state)
        os.makedirs(self.workdir)
        self.fake = support.rooms_space(FakeConfluence("datacenter", support.DATACENTER_CREDENTIALS))
        self.fake.__enter__()
        self.addCleanup(self.fake.__exit__)

    def environment(self, **settings):
        return support.environment(self.root, self.fake.url, **settings)

    def event(self, name):
        with open(os.path.join(self.state, "manifest.json"), "w", encoding="utf-8") as file:
            json.dump({"latest": "i-1", "events": [
                {"id": "i-1", "event": name, "source": {"kind": "manual"}, "values": [], "files": []}]}, file)

    def store(self, key, text):
        path = os.path.join(self.state, "objects", key)
        os.makedirs(os.path.dirname(path), exist_ok=True)
        with open(path, "w", encoding="utf-8") as file:
            file.write(text)

    def run_command(self, *args, step="sync", environment=None):
        env = {
            "PATH": support.FAKE_BIN + os.pathsep + os.environ.get("PATH", ""),
            "FAKE_ORDOSW": self.state,
            "ORDOS_STEP": step,
            **(self.environment() if environment is None else environment),
        }
        return subprocess.run([sys.executable, COMMAND, *args], cwd=self.workdir, env=env,
                              capture_output=True, text=True, timeout=60)

    def actions(self):
        path = os.path.join(self.state, "actions.txt")
        if not os.path.exists(path):
            return []
        with open(path, encoding="utf-8") as file:
            return file.read().split()

    def active_entries(self):
        path = os.path.join(self.state, "knowledge.json")
        if not os.path.exists(path):
            return []
        with open(path, encoding="utf-8") as file:
            entries = json.load(file)["entries"]
        return sorted(key for key, entry in entries.items() if entry["state"] == "active")

    def test_an_empty_url_ends_the_run_without_calling_confluence(self):
        result = self.run_command("run", environment=self.environment() | {"CONFLUENCE_URL": ""})
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("disabled", result.stdout)
        self.assertEqual(self.actions(), ["done"])
        self.assertEqual(self.fake.requests, [])

    def test_the_check_event_reports_the_scope(self):
        self.event("check")
        result = self.run_command("run", environment=self.environment(labels="spec", path="Specifications"))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("Confluence Data Center at " + self.fake.url, result.stdout)
        self.assertIn("Credentials accepted. Space ROOMS: Rooms", result.stdout)
        self.assertIn('Path "Specifications": page 101 "Specifications" and its descendants', result.stdout)
        self.assertIn('Query: space = "ROOMS" AND type = page AND label in ("spec") AND (id = 101 OR ancestor = 101)',
                      result.stdout)
        self.assertIn("Pages selected: 2", result.stdout)
        self.assertIn(f'Latest change: page 102 "API", version 7 of 2026-12-18T09:15:00Z <{self.fake.url}/display/ROOMS/API>',
                      result.stdout)
        self.assertIn("  export_view body of 36 characters; labels: api, spec; ancestors: Rooms Home / Specifications",
                      result.stdout)
        self.assertRegex(result.stdout, r"  Entries: confluence-102 \(\d+ bytes\)\n")
        self.assertEqual(self.actions(), ["done"])

    def test_a_check_selecting_no_page_reads_none(self):
        self.event("check")
        result = self.run_command("run", environment=self.environment(labels="glossary"))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("Pages selected: 0", result.stdout)
        self.assertNotIn("Latest change", result.stdout)
        self.assertEqual(self.actions(), ["done"])

    def test_a_failed_check_fails_the_job_without_an_action(self):
        self.event("check")
        result = self.run_command("run", environment=self.environment(credentials="wrong"))
        self.assertEqual(result.returncode, 1)
        self.assertIn("HTTP 401", result.stderr)
        self.assertEqual(self.actions(), [])

    def test_without_a_watermark_the_sync_step_asks_for_a_full_run(self):
        result = self.run_command("run")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("No watermark yet", result.stdout)
        self.assertEqual(self.actions(), ["full"])

    def test_the_full_event_asks_for_a_full_run(self):
        self.event("full")
        self.store(WATERMARK, "2026-12-01T10:00:00Z")
        self.assertEqual(self.run_command("run").returncode, 0)
        self.assertEqual(self.actions(), ["full"])

    def test_a_pending_full_pass_continues_first(self):
        self.store(WATERMARK, "2026-12-01T10:00:00Z")
        self.store(SCOPE, scope_record(confluence_config.load(self.environment())))
        self.store(PASS, "{}")
        result = self.run_command("run")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("A full synchronization is pending", result.stdout)
        self.assertEqual(self.actions(), ["full"])
        self.assertEqual(self.fake.requests, [])

    def test_a_changed_scope_asks_for_a_full_run(self):
        self.store(WATERMARK, "2026-12-01T10:00:00Z")
        self.store(SCOPE, scope_record(confluence_config.load(self.environment(labels="spec"))))
        result = self.run_command("run", environment=self.environment(labels="spec, adr"))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("The configuration or the entry format changed", result.stdout)
        self.assertEqual(self.actions(), ["full"])

    def test_an_unchanged_scope_continues_incrementally(self):
        self.store(WATERMARK, "2026-12-01T10:00:00Z\n")
        self.store(SCOPE, scope_record(confluence_config.load(self.environment())) + "\n")
        result = self.run_command("run")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("3 page(s) changed since 2026-12-01T09:45:00Z.", result.stdout)
        self.assertIn("Incremental synchronization: 7 page(s) selected, 3 published, 0 withdrawn, 0 failed.",
                      result.stdout)
        self.assertEqual(self.actions(), ["done"])
        self.assertEqual(len(self.active_entries()), 3)

    def test_the_full_step_synchronizes_in_full(self):
        result = self.run_command("run", step="full")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("Full synchronization: 7 page(s) selected, 7 published, 0 withdrawn, 0 failed.", result.stdout)
        self.assertEqual(self.actions(), ["done"])
        self.assertEqual(len(self.active_entries()), 7)

    def test_a_failed_synchronization_fails_the_job_without_an_action(self):
        result = self.run_command("run", step="full", environment=self.environment(credentials="wrong"))
        self.assertEqual(result.returncode, 1)
        self.assertIn("HTTP 401", result.stderr)
        self.assertEqual(self.actions(), [])

    def test_an_invalid_configuration_lists_its_problems(self):
        result = self.run_command("run", environment=self.environment(space="", labels="a b"))
        self.assertEqual(result.returncode, 2)
        self.assertIn("Invalid configuration:\n  - confluence-space is empty", result.stderr)
        self.assertIn("'a b' is not a label", result.stderr)
        self.assertEqual(self.actions(), [])

    def test_run_needs_a_known_step(self):
        result = self.run_command("run", step="")
        self.assertEqual(result.returncode, 2)
        self.assertIn("run expects the step sync or full", result.stderr)

    def test_check_runs_outside_ordos(self):
        environment = self.environment(path="Rooms Home/Decisions/API")
        result = self.run_command("check", environment=environment | {"FAKE_ORDOSW": "/nonexistent"})
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn('page 105 "API"', result.stdout)
        self.assertIn("Pages selected: 1", result.stdout)
        self.assertIn("labels: adr; ancestors: Rooms Home / Decisions", result.stdout)

    def test_preview_prints_the_entries_of_a_page(self):
        result = self.run_command("preview", "102", environment=self.environment() | {"FAKE_ORDOSW": "/nonexistent"})
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("--- confluence-102: API\n"
                      f"source: confluence 102, version 7, {self.fake.url}/display/ROOMS/API\n"
                      "refs: confluence-page 100, confluence-page 101, confluence-label api, confluence-label spec\n",
                      result.stdout)
        self.assertIn("# API\n\nROOMS › Specifications › API · version 7 of 2026-12-18T09:15:00Z · labels: api, spec\n\n"
                      "Rendered content of page 102.\n", result.stdout)
        self.assertEqual(self.actions(), [])

    def test_preview_refuses_a_page_of_another_space(self):
        result = self.run_command("preview", "300")
        self.assertEqual(result.returncode, 1)
        self.assertIn("page 300 does not belong to space ROOMS", result.stderr)

    def test_usage(self):
        for args in ((), ("preview",), ("check", "102"), ("run", "full")):
            with self.subTest(args=args):
                result = self.run_command(*args)
                self.assertEqual(result.returncode, 2)
                self.assertIn("Usage: confluence.py check | preview PAGE_ID | run", result.stderr)
        result = self.run_command("preview", "API")
        self.assertEqual(result.returncode, 2)
        self.assertIn("preview expects a page ID, not 'API'", result.stderr)


if __name__ == "__main__":
    unittest.main()
