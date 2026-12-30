"""Synchronization of the selected Confluence pages with the project knowledge.

An incremental pass publishes the pages changed since the watermark. A full
pass lists every selected page, publishes those whose entry is missing,
older, or copied from another instance, and withdraws the entries of pages
the selection no longer holds. Both work in lots so that each job stays short:
the job ends with the action more while work remains, and the workflow runs
the step again.
"""
import datetime
import json
import sys

import confluence_api
import confluence_entries
import ordos_job
from confluence_api import format_time, parse_time

# The latest page change published, and the scope it applies to.
WATERMARK = "workflow/confluence/watermark.txt"
SCOPE = "workflow/confluence/scope.json"
# The full pass in progress: it resumes in the next run when a run stops early.
PASS = "workflow/confluence/pass.json"
# Keys and IDs of the entries the connector withdrew. ordosw lists only
# active entries; republishing a withdrawn one needs its ID.
WITHDRAWN = "workflow/confluence/withdrawn.json"
# Lots done by a step in the current run.
LOTS = "run/confluence/lots-{step}.txt"

# Version of the entry format: a change republishes every page.
FORMAT = 1
# Publications and withdrawals per job.
LOT_SIZE = 200
# Lots per step and run: the step's loopLimit in workflow.yaml plus one. The
# run ends with done at this count, since one more repetition would fail it.
MAX_LOTS = {"sync": 10, "full": 20}
# Changes this long before the watermark are listed again: Confluence's search
# index lags behind page changes.
OVERLAP = datetime.timedelta(minutes=15)
EPOCH = "1970-01-01T00:00:00Z"

ENTRY = "confluence-synchronization"
SECTION = "confluence"


def scope_record(config):
    """What a watermark applies to: the configured scope and the entry format."""
    scope = json.loads(config.scope())
    scope["format"] = FORMAT
    return json.dumps(scope, sort_keys=True, separators=(",", ":"))


class Catalog:
    """The connector's entries in the project knowledge: the active ones, as
    ordosw lists them, and the ones it withdrew, which only it remembers."""

    def __init__(self, base_url):
        self.base_url = base_url
        self.active = {}
        self.parts = {}
        self.withdrawn = json.loads(ordos_job.read_object(WITHDRAWN) or "{}")
        self._changed = False
        for item in ordos_job.knowledge_list(confluence_entries.SOURCE):
            parsed = confluence_entries.parse_source_id((item.get("source") or {}).get("id"))
            if parsed and item.get("key") == confluence_entries.key(*parsed):
                self._add(item["key"], item["id"], item["source"], *parsed)

    def pages(self):
        return set(self.parts)

    def current(self, page_id, version):
        """Whether the page's entry holds this version, copied from this instance."""
        item = self.active.get(confluence_entries.key(page_id))
        if item is None:
            return False
        source = item["source"]
        return source.get("version") == str(version) and (source.get("url") or "").startswith(self.base_url + "/")

    def put(self, entry):
        """Publishes an entry; returns whether its content changed."""
        known = self.active.get(entry.key)
        entry_id = known["id"] if known else self.withdrawn.get(entry.key)
        etag = ordos_job.knowledge_stat(entry_id)["etag"] if entry_id else ""
        result = ordos_job.knowledge_put(entry.key, entry.publication, etag)
        source = entry.publication["source"]
        self._add(entry.key, result["id"], source, *confluence_entries.parse_source_id(source["id"]))
        if self.withdrawn.pop(entry.key, None):
            self._changed = True
        return bool(result.get("changed"))

    def withdraw(self, page_id, first_part=1):
        """Withdraws the page's entries from that part on; returns how many."""
        withdrawn = 0
        for part, key in sorted(self.parts.get(page_id, {}).items()):
            if part < first_part:
                continue
            item = self.active[key]
            result = ordos_job.knowledge_delete(key, ordos_job.knowledge_stat(item["id"])["etag"])
            del self.active[key]
            del self.parts[page_id][part]
            self.withdrawn[key] = result.get("id") or item["id"]
            self._changed = True
            withdrawn += 1
        if not self.parts.get(page_id):
            self.parts.pop(page_id, None)
        return withdrawn

    def save(self):
        if self._changed:
            ordos_job.write_object(WITHDRAWN, json.dumps(self.withdrawn, sort_keys=True))
            self._changed = False

    def _add(self, key, entry_id, source, page_id, part):
        self.active[key] = {"id": entry_id, "source": source}
        self.parts.setdefault(page_id, {})[part] = key


class Synchronization:
    """One job of the confluence-knowledge workflow: one lot of a pass."""

    def __init__(self, config, api, step, out=None, lot_size=LOT_SIZE):
        self.config = config
        self.api = api
        self.step = step
        self.out = out or sys.stdout
        self.lot_size = lot_size
        self.published = self.withdrawn = 0
        self.failures = []
        self.space = None
        self.query = ""
        self.catalog = None

    def incremental(self):
        """Publishes the pages changed since the watermark, oldest first."""
        return self._guarded("Incremental", self._incremental)

    def full(self):
        """Starts or continues a full pass."""
        return self._guarded("Full", self._full)

    def _guarded(self, mode, work):
        try:
            self._prepare()
            selected, remaining = work()
        except (confluence_api.ConfluenceError, ordos_job.OrdoswError) as error:
            self._report_failure(mode, error)
            raise
        return self._finish(mode, selected, remaining)

    def _prepare(self):
        self.space = self.api.space(self.config.space)
        root = None
        if self.config.path:
            root = self.api.resolve_path(self.space, self.config.page_id, self.config.titles)
        self.query = confluence_api.scope_cql(self.space.key, self.config.labels, root.id if root else "")
        self.catalog = Catalog(self.config.url)

    def _incremental(self):
        # Read in this job, so that writing it back replaces this version.
        watermark = (ordos_job.read_object(WATERMARK) or "").strip() or EPOCH
        since = parse_time(watermark) - OVERLAP
        changed = []
        for summary in self.api.list_pages(self.query):
            if summary.modified < since:
                break
            changed.append(summary)
        changed.sort(key=lambda page: (page.modified, int(page.id)))
        self._say(f"{len(changed)} page(s) changed since {format_time(since)}.")
        newest, attempts, remaining = parse_time(watermark), 0, 0
        try:
            for position, summary in enumerate(changed):
                if attempts == self.lot_size:
                    remaining = len(changed) - position
                    break
                if not self.catalog.current(summary.id, summary.version):
                    self._publish(summary.id)
                    attempts += 1
                newest = max(newest, summary.modified)
        finally:
            self.catalog.save()
            if newest > parse_time(watermark):
                ordos_job.write_object(WATERMARK, format_time(newest))
        return self.api.count(self.query), remaining

    def _full(self):
        record = scope_record(self.config)
        stored = ordos_job.read_object(PASS)
        progress = json.loads(stored) if stored else None
        if not progress or progress.get("scope") != record:
            progress = self._start(record)
        else:
            self._say(f"The full pass continues: {len(progress['check']) + len(progress['publish'])} page(s) remain.")
        budget = self.lot_size
        try:
            # Entries whose page the listing missed: withdrawn unless still selected.
            while budget and progress["check"]:
                page_id = progress["check"][0]
                if self.api.in_scope(page_id, self.query):
                    self._publish(page_id)
                elif self.catalog.withdraw(page_id):
                    self.withdrawn += 1
                progress["check"].pop(0)
                budget -= 1
            while budget and progress["publish"]:
                self._publish(progress["publish"][0])
                progress["publish"].pop(0)
                budget -= 1
        finally:
            self.catalog.save()
            remaining = len(progress["check"]) + len(progress["publish"])
            if remaining:
                ordos_job.write_object(PASS, json.dumps(progress, separators=(",", ":")))
        if not remaining:
            current = (ordos_job.read_object(WATERMARK) or "").strip()
            watermark = max(progress["watermark"], current) if current else progress["watermark"]
            ordos_job.write_object(WATERMARK, watermark)
            # The pass may have started in an earlier job: its scope replaces
            # the recorded one whatever its version.
            ordos_job.write_object(SCOPE, record, replace=True)
            if stored is not None:
                ordos_job.delete_object(PASS)
        return progress["selected"], remaining

    def _start(self, record):
        """Lists the selection and plans a full pass."""
        listed = {}
        for summary in self.api.list_pages(self.query):
            listed[summary.id] = summary
        recorded = ordos_job.read_object(SCOPE)
        try:
            republish = not recorded or json.loads(recorded).get("format") != FORMAT
        except ValueError:
            republish = True
        pages = sorted(listed.values(), key=lambda page: (page.modified, int(page.id)))
        publish = [page.id for page in pages if republish or not self.catalog.current(page.id, page.version)]
        check = sorted(self.catalog.pages() - set(listed), key=int)
        newest = format_time(pages[-1].modified) if pages else EPOCH
        self._say(f"Full pass: {len(listed)} page(s) selected, {len(publish)} to publish, "
                  f"{len(check)} entr{'y' if len(check) == 1 else 'ies'} to check"
                  + (", every page republished." if republish else "."))
        return {"scope": record, "selected": len(listed), "watermark": newest, "check": check, "publish": publish}

    def _publish(self, page_id):
        """Publishes a page. A failure to convert or publish it is counted and
        reported; the next full pass retries it."""
        try:
            page = self.api.page_detail(page_id)
        except confluence_api.ConfluenceError as error:
            if error.status != 404:
                raise
            # The page went away since the listing.
            if self.catalog.withdraw(page_id):
                self.withdrawn += 1
            return
        try:
            entries = confluence_entries.entries(page, self.space, self.config.url)
            changed = False
            for entry in entries:
                changed = self.catalog.put(entry) or changed
            self.catalog.withdraw(page_id, first_part=len(entries) + 1)
        except ordos_job.OrdoswError as error:
            self._fail(page_id, str(error))
            return
        except Exception as error:  # A page the conversion cannot handle must not stop the others.
            self._fail(page_id, f"conversion failed: {type(error).__name__}: {error}")
            return
        if changed:
            self.published += 1

    def _fail(self, page_id, message):
        self.failures.append((page_id, message))
        print(f"Page {page_id} is not published: {message}", file=sys.stderr)

    def _finish(self, mode, selected, remaining):
        key = LOTS.format(step=self.step)
        lots = int((ordos_job.read_object(key) or "0").strip() or "0") + 1
        ordos_job.write_object(key, str(lots))
        more = bool(remaining) and lots < MAX_LOTS[self.step]
        summary = (f"{mode} synchronization: {selected} page(s) selected, {self.published} published, "
                   f"{self.withdrawn} withdrawn, {len(self.failures)} failed")
        if remaining:
            summary += f", {remaining} remaining" + ("" if more else ", continued by the next run")
        self._say(summary + ".")
        ordos_job.report_usage({"confluence-published": self.published, "confluence-withdrawn": self.withdrawn,
                                "confluence-errors": len(self.failures)}, {"confluence-pages": selected})
        detail = summary
        if self.failures:
            page_id, message = self.failures[0]
            detail += f"; page {page_id}: {message}"
        state = "failed" if self.failures else "open" if remaining else "done"
        self._entry(state, detail)
        ordos_job.action("more" if more else "done")
        return 0

    def _report_failure(self, mode, error):
        """Records the failure on the element before the job fails; a failure
        to record it must not hide the original error."""
        try:
            self._entry("failed", f"{mode} synchronization failed: {error}")
        except ordos_job.OrdoswError as recording:
            print(f"The failure could not be recorded on the element: {recording}", file=sys.stderr)

    def _entry(self, state, detail):
        fields = {"title": "Last synchronization", "section": SECTION, "state": state,
                  "detail": _shorten(f"{format_time(_now())} · {detail}", 500)}
        if self.space is not None and self.space.url:
            fields["link"] = self.space.url
        ordos_job.put_entry(ENTRY, **fields)

    def _say(self, text):
        print(text, file=self.out)


def _now():
    return datetime.datetime.now(datetime.timezone.utc)


def _shorten(text, limit):
    text = " ".join(text.split())
    return text if len(text) <= limit else text[:limit - 1] + "…"
