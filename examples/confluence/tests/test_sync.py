import io
import json
import os
import tempfile
import unittest
from unittest import mock

import support
import confluence_entries
import confluence_sync
from confluence_api import ConfluenceError
from confluence_sync import PASS, SCOPE, WATERMARK, WITHDRAWN, Synchronization
from fake_confluence import FakeConfluence
from support import utc

ALL = ["confluence-100", "confluence-101", "confluence-102", "confluence-103", "confluence-104",
       "confluence-105", "confluence-200"]
FIRST_WATERMARK = "2026-12-22T10:05:00Z"


class SyncTestCase(support.ApiTestCase):
    """Synchronizations against a fake Confluence and a fake ordosw. Each
    test starts with an empty knowledge; new_run() forgets the run's objects."""

    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.root = directory.name
        environment = mock.patch.dict(os.environ, {"PATH": support.FAKE_BIN + os.pathsep + os.environ["PATH"]})
        environment.start()
        self.addCleanup(environment.stop)
        self.addCleanup(os.chdir, os.getcwd())
        self.instances = 0

    def fresh(self):
        """A new fake ordosw state, for a test body run once per edition."""
        self.instances += 1
        self.state = os.path.join(self.root, f"ordosw-{self.instances}")
        workdir = os.path.join(self.root, f"work-{self.instances}")
        os.makedirs(self.state)
        os.makedirs(workdir)
        os.environ["FAKE_ORDOSW"] = self.state
        os.chdir(workdir)

    def sync(self, fake, directory, step="full", lot_size=200, api=None, **settings):
        """Runs one job, in a working directory of its own; returns its action and its log."""
        os.chdir(tempfile.mkdtemp(dir=self.root))
        connected, config = self.connect(fake, directory, **settings)
        out = io.StringIO()
        synchronization = Synchronization(config, api or connected, step, out=out, lot_size=lot_size)
        before = len(self.actions())
        if step == "sync":
            synchronization.incremental()
        else:
            synchronization.full()
        actions = self.actions()
        self.assertEqual(len(actions), before + 1, out.getvalue())
        return actions[-1], out.getvalue()

    def first_pass(self, fake, directory, **settings):
        self.assertEqual(self.sync(fake, directory, **settings)[0], "done")
        self.new_run()

    def new_run(self):
        run = os.path.join(self.state, "objects", "run")
        if os.path.isdir(run):
            for name in os.listdir(os.path.join(run, "confluence")):
                os.remove(os.path.join(run, "confluence", name))

    def knowledge(self):
        path = os.path.join(self.state, "knowledge.json")
        if not os.path.exists(path):
            return {}
        with open(path, encoding="utf-8") as file:
            return json.load(file)["entries"]

    def active(self):
        return sorted(key for key, entry in self.knowledge().items() if entry["state"] == "active")

    def revisions(self):
        return {key: entry["revision"] for key, entry in self.knowledge().items()}

    def object(self, key):
        path = os.path.join(self.state, "objects", key)
        if not os.path.exists(path):
            return None
        with open(path, encoding="utf-8") as file:
            return file.read()

    def actions(self):
        path = os.path.join(self.state, "actions.txt")
        if not os.path.exists(path):
            return []
        with open(path, encoding="utf-8") as file:
            return file.read().split()

    def usage(self):
        with open(os.path.join(self.state, "usage.jsonl"), encoding="utf-8") as file:
            return [json.loads(line) for line in file]

    def element_entry(self):
        with open(os.path.join(self.state, "entries.json"), encoding="utf-8") as file:
            return json.load(file)[confluence_sync.ENTRY]

    def calls(self, *prefix):
        with open(os.path.join(self.state, "calls.jsonl"), encoding="utf-8") as file:
            return [call for call in map(json.loads, file) if call[:len(prefix)] == list(prefix)]


class PassTests(SyncTestCase):
    @support.each_edition()
    def test_a_first_pass_publishes_every_page(self, fake, directory):
        self.fresh()
        action, log = self.sync(fake, directory)
        self.assertEqual(action, "done")
        self.assertIn("Full pass: 7 page(s) selected, 7 to publish, 0 entries to check, every page republished.", log)
        self.assertEqual(self.active(), ALL)
        entry = self.knowledge()["confluence-102"]
        self.assertTrue(entry["content"].startswith(
            "# API\n\nROOMS › Specifications › API · version 7 of 2026-12-18T09:15:00Z · labels: api, spec\n\n"))
        self.assertEqual(entry["source"]["version"], "7")
        self.assertTrue(entry["source"]["url"].startswith(fake.url + "/"))
        self.assertEqual(self.object(WATERMARK), FIRST_WATERMARK)
        _, config = self.connect(fake, directory)
        self.assertEqual(self.object(SCOPE), confluence_sync.scope_record(config))
        self.assertIsNone(self.object(PASS))
        self.assertEqual(self.usage(), [{"counts": {"confluence-published": "7", "confluence-withdrawn": "0",
                                                    "confluence-errors": "0"}, "values": {"confluence-pages": "7"}}])
        element = self.element_entry()
        self.assertEqual((element["title"], element["section"], element["state"]),
                         ("Last synchronization", "confluence", "done"))
        self.assertIn("Full synchronization: 7 page(s) selected, 7 published, 0 withdrawn, 0 failed", element["detail"])
        self.assertEqual(self.object("run/confluence/lots-full.txt"), "1")

    @support.each_edition()
    def test_an_incremental_pass_publishes_the_pages_changed_since_the_watermark(self, fake, directory):
        self.fresh()
        self.first_pass(fake, directory)
        fake.pages["103"].version, fake.pages["103"].modified = 5, utc("2026-12-28T08:00:00")
        fake.add_page(106, "Glossary", parent=101, modified=utc("2026-12-28T09:00:00"))
        # Within the overlap before the watermark: the search index may have shown it late.
        fake.pages["101"].version, fake.pages["101"].modified = 3, utc("2026-12-22T09:55:00")
        # Before the overlap: the next full pass publishes it.
        fake.pages["100"].version, fake.pages["100"].modified = 4, utc("2026-12-22T09:45:00")
        action, log = self.sync(fake, directory, step="sync")
        self.assertEqual(action, "done")
        self.assertIn("4 page(s) changed since 2026-12-22T09:50:00Z.", log)
        self.assertEqual(self.revisions(), {"confluence-100": 1, "confluence-101": 2, "confluence-102": 1,
                                            "confluence-103": 2, "confluence-104": 1, "confluence-105": 1,
                                            "confluence-106": 1, "confluence-200": 1})
        self.assertEqual(self.object(WATERMARK), "2026-12-28T09:00:00Z")
        self.assertEqual(self.usage()[-1]["counts"]["confluence-published"], "3")
        self.assertEqual(self.usage()[-1]["values"]["confluence-pages"], "8")
        self.assertEqual(self.object("run/confluence/lots-sync.txt"), "1")

    def test_an_unchanged_space_publishes_nothing(self):
        self.fresh()
        with support.rooms_space(FakeConfluence("datacenter", support.DATACENTER_CREDENTIALS)) as fake, \
                tempfile.TemporaryDirectory() as directory:
            self.first_pass(fake, directory)
            revisions = self.revisions()
            action, log = self.sync(fake, directory, step="sync")
        self.assertEqual(action, "done")
        self.assertIn("1 page(s) changed since 2026-12-22T09:50:00Z.", log)
        self.assertEqual(self.revisions(), revisions)
        self.assertEqual(len(self.calls("knowledge", "put")), 7)
        self.assertEqual(self.object(WATERMARK), FIRST_WATERMARK)

    @support.each_edition()
    def test_a_deleted_page_is_withdrawn_by_the_full_pass(self, fake, directory):
        self.fresh()
        self.first_pass(fake, directory)
        del fake.pages["200"]
        self.assertEqual(self.sync(fake, directory, step="sync")[0], "done")
        self.assertIn("confluence-200", self.active())
        self.new_run()
        action, log = self.sync(fake, directory)
        self.assertEqual(action, "done")
        self.assertIn("Full pass: 6 page(s) selected, 0 to publish, 1 entry to check.", log)
        self.assertEqual(self.knowledge()["confluence-200"]["state"], "deleted")
        self.assertEqual(json.loads(self.object(WITHDRAWN)), {"confluence-200": self.knowledge()["confluence-200"]["id"]})
        self.assertEqual(self.usage()[-1]["counts"]["confluence-withdrawn"], "1")

    def test_a_label_filter_withdraws_entries_and_restores_them(self):
        self.fresh()
        with support.rooms_space(FakeConfluence("datacenter", support.DATACENTER_CREDENTIALS)) as fake, \
                tempfile.TemporaryDirectory() as directory:
            self.first_pass(fake, directory)
            action, log = self.sync(fake, directory, labels="spec")
            self.assertEqual(action, "done")
            self.assertIn("Full pass: 2 page(s) selected, 0 to publish, 5 entries to check.", log)
            self.assertEqual(self.active(), ["confluence-102", "confluence-103"])
            self.assertEqual(sorted(json.loads(self.object(WITHDRAWN))),
                             ["confluence-100", "confluence-101", "confluence-104", "confluence-105", "confluence-200"])
            self.new_run()
            action, log = self.sync(fake, directory)
        self.assertEqual(action, "done")
        self.assertIn("Full pass: 7 page(s) selected, 5 to publish, 0 entries to check.", log)
        self.assertEqual(self.active(), ALL)
        self.assertEqual(self.revisions()["confluence-100"], 3)
        self.assertEqual(self.revisions()["confluence-102"], 1)
        self.assertEqual(json.loads(self.object(WITHDRAWN)), {})
        self.assertEqual([report["counts"]["confluence-withdrawn"] for report in self.usage()], ["0", "5", "0"])

    def test_a_change_of_instance_republishes_every_page(self):
        self.fresh()
        with support.rooms_space(FakeConfluence("datacenter", support.DATACENTER_CREDENTIALS)) as first, \
                support.rooms_space(FakeConfluence("datacenter", support.DATACENTER_CREDENTIALS)) as second, \
                tempfile.TemporaryDirectory() as directory:
            self.first_pass(first, directory)
            del second.pages["200"]
            second.add_page(106, "Glossary", parent=101)
            action, log = self.sync(second, directory)
        self.assertEqual(action, "done")
        self.assertIn("Full pass: 7 page(s) selected, 7 to publish, 1 entry to check.", log)
        entries = self.knowledge()
        self.assertEqual(self.active(), sorted(set(ALL) - {"confluence-200"} | {"confluence-106"}))
        self.assertTrue(all(entries[key]["source"]["url"].startswith(second.url + "/") for key in self.active()))
        self.assertEqual(entries["confluence-200"]["state"], "deleted")
        self.assertEqual(self.usage()[-1]["counts"], {"confluence-published": "7", "confluence-withdrawn": "1",
                                                      "confluence-errors": "0"})

    def test_a_new_entry_format_republishes_every_page(self):
        self.fresh()
        with support.rooms_space(FakeConfluence("datacenter", support.DATACENTER_CREDENTIALS)) as fake, \
                tempfile.TemporaryDirectory() as directory:
            self.first_pass(fake, directory)
            with mock.patch.object(confluence_sync, "FORMAT", 2):
                action, log = self.sync(fake, directory)
        self.assertEqual(action, "done")
        self.assertIn("7 to publish", log)
        self.assertEqual(len(self.calls("knowledge", "put")), 14)
        self.assertEqual(json.loads(self.object(SCOPE))["format"], 2)
        self.assertEqual(self.usage()[-1]["counts"]["confluence-published"], "0")

    def test_entries_of_other_sources_and_keys_stay(self):
        self.fresh()
        others = {"entries": {
            "notes": {"key": "notes", "id": "k-1", "revision": 1, "state": "active", "title": "Notes",
                      "mediaType": "text/markdown", "source": {"name": "confluence", "id": "notes"}, "refs": [],
                      "content": "x"},
            "confluence-999": {"key": "confluence-999", "id": "k-2", "revision": 1, "state": "active", "title": "Guide",
                               "mediaType": "text/markdown", "source": {"name": "repository", "id": "999"},
                               "refs": [], "content": "x"}}, "next": 3}
        with open(os.path.join(self.state, "knowledge.json"), "w", encoding="utf-8") as file:
            json.dump(others, file)
        with support.rooms_space(FakeConfluence("datacenter", support.DATACENTER_CREDENTIALS)) as fake, \
                tempfile.TemporaryDirectory() as directory:
            self.first_pass(fake, directory)
        self.assertEqual(self.active(), sorted(ALL + ["confluence-999", "notes"]))


class LotTests(SyncTestCase):
    def setUp(self):
        super().setUp()
        self.fresh()
        self.fake = support.rooms_space(FakeConfluence("datacenter", support.DATACENTER_CREDENTIALS)).__enter__()
        self.addCleanup(self.fake.__exit__)
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.directory = directory.name

    def test_a_pass_continues_lot_by_lot(self):
        action, log = self.sync(self.fake, self.directory, lot_size=3)
        self.assertEqual((action, len(self.active())), ("more", 3))
        self.assertIn("4 remaining.", log)
        self.assertIsNone(self.object(WATERMARK))
        self.assertEqual(self.element_entry()["state"], "open")
        action, log = self.sync(self.fake, self.directory, lot_size=3)
        self.assertEqual((action, len(self.active())), ("more", 6))
        self.assertIn("The full pass continues: 4 page(s) remain.", log)
        action, _ = self.sync(self.fake, self.directory, lot_size=3)
        self.assertEqual((action, self.active()), ("done", ALL))
        self.assertIsNone(self.object(PASS))
        self.assertEqual(self.object(WATERMARK), FIRST_WATERMARK)
        self.assertEqual(self.object("run/confluence/lots-full.txt"), "3")
        self.assertEqual([r["counts"]["confluence-published"] for r in self.usage()], ["3", "3", "1"])

    def test_a_pass_over_several_jobs_records_its_scope(self):
        self.first_pass(self.fake, self.directory)
        action, log = self.sync(self.fake, self.directory, lot_size=3, labels="spec, adr")
        self.assertEqual(action, "more")
        self.assertIn("Full pass: 3 page(s) selected, 0 to publish, 4 entries to check.", log)
        self.assertEqual(self.sync(self.fake, self.directory, lot_size=3, labels="spec, adr")[0], "done")
        _, config = self.connect(self.fake, self.directory, labels="spec, adr")
        self.assertEqual(self.object(SCOPE), confluence_sync.scope_record(config))
        self.assertEqual(self.active(), ["confluence-102", "confluence-103", "confluence-105"])

    def test_pages_are_published_oldest_change_first(self):
        self.sync(self.fake, self.directory, lot_size=3)
        self.assertEqual(sorted(self.active()), ["confluence-100", "confluence-104", "confluence-200"])
        self.assertEqual(json.loads(self.object(PASS))["publish"], ["101", "103", "102", "105"])

    def test_a_run_ends_before_its_loop_limit_and_the_next_run_resumes(self):
        with mock.patch.dict(confluence_sync.MAX_LOTS, {"full": 2}):
            self.assertEqual(self.sync(self.fake, self.directory, lot_size=2)[0], "more")
            action, log = self.sync(self.fake, self.directory, lot_size=2)
            self.assertEqual(action, "done")
            self.assertIn("3 remaining, continued by the next run.", log)
            self.assertIsNotNone(self.object(PASS))
            self.new_run()
            self.assertEqual(self.sync(self.fake, self.directory, lot_size=2)[0], "more")
            self.assertEqual(self.sync(self.fake, self.directory, lot_size=2)[0], "done")
        self.assertEqual(self.active(), ALL)
        self.assertIsNone(self.object(PASS))

    def test_an_incremental_pass_works_in_lots(self):
        self.first_pass(self.fake, self.directory)
        for number, page_id in enumerate(("100", "101", "104", "200"), 1):
            self.fake.pages[page_id].version += 1
            self.fake.pages[page_id].modified = utc(f"2026-12-28T0{number}:00:00")
        action, _ = self.sync(self.fake, self.directory, step="sync", lot_size=3)
        self.assertEqual(action, "more")
        self.assertEqual(self.object(WATERMARK), "2026-12-28T03:00:00Z")
        action, _ = self.sync(self.fake, self.directory, step="sync", lot_size=3)
        self.assertEqual(action, "done")
        self.assertEqual(self.object(WATERMARK), "2026-12-28T04:00:00Z")
        self.assertEqual([r["counts"]["confluence-published"] for r in self.usage()], ["7", "3", "1"])

    def test_a_page_that_fails_is_counted_and_the_next_full_pass_retries_it(self):
        with open(os.path.join(self.state, "refused.txt"), "w", encoding="utf-8") as file:
            file.write("confluence-103\n")
        with mock.patch("sys.stderr", new_callable=io.StringIO) as errors:
            action, log = self.sync(self.fake, self.directory)
        self.assertEqual(action, "done")
        self.assertIn("Page 103 is not published: ordosw knowledge put: knowledge: injected failure", errors.getvalue())
        self.assertEqual(self.active(), sorted(set(ALL) - {"confluence-103"}))
        self.assertEqual(self.usage()[-1]["counts"]["confluence-errors"], "1")
        element = self.element_entry()
        self.assertEqual(element["state"], "failed")
        self.assertIn("1 failed; page 103: ordosw knowledge put: knowledge: injected failure", element["detail"])
        os.remove(os.path.join(self.state, "refused.txt"))
        self.new_run()
        action, log = self.sync(self.fake, self.directory)
        self.assertIn("Full pass: 7 page(s) selected, 1 to publish", log)
        self.assertEqual(self.active(), ALL)
        self.assertEqual(self.element_entry()["state"], "done")

    def test_a_confluence_failure_fails_the_job_and_keeps_the_progress(self):
        api, _ = self.connect(self.fake, self.directory)
        read = api.page_detail

        def failing(page_id):
            if page_id == "101":
                raise ConfluenceError("GET /rest/api/content/101: HTTP 503", 503)
            return read(page_id)

        with mock.patch.object(api, "page_detail", failing), \
                self.assertRaisesRegex(ConfluenceError, "HTTP 503"):
            self.sync(self.fake, self.directory, api=api)
        self.assertEqual(self.active(), ["confluence-100", "confluence-104", "confluence-200"])
        self.assertEqual(json.loads(self.object(PASS))["publish"], ["101", "103", "102", "105"])
        self.assertEqual(self.element_entry()["state"], "failed")
        self.assertIn("Full synchronization failed: GET /rest/api/content/101: HTTP 503", self.element_entry()["detail"])
        self.assertEqual(self.actions(), [])
        action, log = self.sync(self.fake, self.directory)
        self.assertEqual((action, self.active()), ("done", ALL))
        self.assertIn("The full pass continues: 4 page(s) remain.", log)

    def test_a_page_gone_since_the_listing_is_withdrawn(self):
        self.first_pass(self.fake, self.directory)
        self.fake.pages["103"].version = 5
        api, _ = self.connect(self.fake, self.directory)
        read = api.page_detail

        def vanished(page_id):
            if page_id == "103":
                raise ConfluenceError("page 103 does not exist or this account cannot read it", 404)
            return read(page_id)

        with mock.patch.object(api, "page_detail", vanished):
            self.assertEqual(self.sync(self.fake, self.directory, api=api)[0], "done")
        self.assertEqual(self.knowledge()["confluence-103"]["state"], "deleted")
        self.assertEqual(self.usage()[-1]["counts"]["confluence-withdrawn"], "1")
        self.assertEqual(self.usage()[-1]["counts"]["confluence-errors"], "0")

    def test_a_page_keeps_as_many_parts_as_it_needs(self):
        sections = "".join(f"<h1>Rule {n}</h1><p>{'room ' * 120}</p>" for n in range(5))
        self.fake.pages["102"].export_view = sections
        with mock.patch.object(confluence_entries, "MAX_BYTES", 1500):
            self.first_pass(self.fake, self.directory)
            parts = [key for key in self.active() if key.startswith("confluence-102")]
            self.assertEqual(parts, ["confluence-102", "confluence-102-2", "confluence-102-3"])
            self.fake.pages["102"].export_view = "<p>Short now.</p>"
            self.fake.pages["102"].version = 8
            self.assertEqual(self.sync(self.fake, self.directory)[0], "done")
            self.assertEqual([key for key in self.active() if key.startswith("confluence-102")], ["confluence-102"])
            self.assertEqual(self.knowledge()["confluence-102"]["title"], "API")
            self.new_run()
            self.fake.pages["102"].export_view = sections
            self.fake.pages["102"].version = 9
            self.assertEqual(self.sync(self.fake, self.directory)[0], "done")
        self.assertEqual([key for key in self.active() if key.startswith("confluence-102")], parts)
        self.assertEqual(self.knowledge()["confluence-102-2"]["revision"], 3)
        self.assertEqual(self.usage()[-1]["counts"]["confluence-withdrawn"], "0")


if __name__ == "__main__":
    unittest.main()
