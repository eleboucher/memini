# Tests for the memini Hermes memory provider. Pure stdlib (unittest), no
# Hermes install needed — the plugin falls back to an inline ABC when
# `agent.memory_provider` is absent. Run: python3 -m unittest (from this dir).
#
# This file is a sibling of the memini/ package so the release mirror (which
# copies memini/. into eleboucher/memini-hermes) does not ship it.
import json
import os
import subprocess
import sys
import tempfile
import threading
import time
import unittest
from urllib.error import URLError

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import memini  # noqa: E402

# A developer shell may export the real memini config; clear it so each test's
# explicit env is authoritative.
for _v in ("MEMINI_BASE_URL", "MEMINI_API_KEY", "MEMINI_HOME"):
    os.environ.pop(_v, None)
# Point XDG_CONFIG_HOME at an empty temp dir -- harmless now that no file lives
# there, kept for parity with the other integrations' test setup.
os.environ["XDG_CONFIG_HOME"] = tempfile.mkdtemp(prefix="memini-test-config-")

# Hermetic: no test may make a real network call. initialize() now calls
# _cached_handshake (POST /v1/handshake) on every provider construction; stub
# urlopen at the module level so it fails fast and deterministically
# (fail-soft -> local derivation) instead of depending on there being no real
# memini listening on localhost:8080. Tests that need a specific handshake
# response swap memini.urlopen for their own duration (see HomeHeaderTest /
# HandshakeTest) and must restore it (addCleanup or try/finally).
def _no_network_urlopen(req, timeout=None):
    raise URLError("no network in tests")


memini.urlopen = _no_network_urlopen


def make_provider(call_stub, result_stub=None):
    """A provider initialized against a dummy URL with its network _call stubbed.

    _call_result (the non-degrading write path the remember tool uses) defaults to
    the same stub with an empty error, so a test that only cares about the request
    body does not have to stub twice. Pass result_stub to exercise a server error.
    """
    os.environ["MEMINI_BASE_URL"] = "http://localhost:8080"
    os.environ.pop("MEMINI_NAMESPACE", None)
    p = memini.MeminiMemoryProvider()
    p.initialize("sess-1")
    p._call = call_stub
    p._call_result = result_stub or (
        lambda path, body, method="POST": (call_stub(path, body, method), "")
    )
    return p


class SanitizeNamespaceTest(unittest.TestCase):
    def test_collapses_unsafe_chars_for_the_header(self):
        self.assertEqual(memini._sanitize_namespace("my project (wip)"), "my-project-wip")
        self.assertEqual(memini._sanitize_namespace("repo.name_ok-1"), "repo.name_ok-1")
        self.assertEqual(memini._sanitize_namespace("  --x--  "), "x")

    def test_initialize_uses_the_env_namespace_raw_trimmed(self):
        # MEMINI_NAMESPACE wins and is used raw-trimmed (the server validates the
        # header); a hierarchical value keeps its "/" instead of flattening, so
        # it matches the other integrations.
        os.environ["MEMINI_BASE_URL"] = "http://localhost:8080"
        os.environ["MEMINI_NAMESPACE"] = "  team space/eu  "
        try:
            p = memini.MeminiMemoryProvider()
            p.initialize("sess-1")
            self.assertEqual(p._namespace, "team space/eu")
            self.assertEqual(p._namespace_source, "env")
        finally:
            os.environ.pop("MEMINI_NAMESPACE", None)


class ApiErrorSurfacingTest(unittest.TestCase):
    def test_failure_is_logged_not_silent(self):
        # A swallowed capture/recall failure looks like "memory isn't working";
        # _api must degrade to None but say why on stderr.
        import io
        from contextlib import redirect_stderr

        err = io.StringIO()
        with redirect_stderr(err):
            out = memini._api("http://127.0.0.1:1", "/v1/search", {}, "ns", "")
        self.assertIsNone(out)
        self.assertIn("[memini] POST /v1/search failed:", err.getvalue())


class HomeHeaderTest(unittest.TestCase):
    def test_home_header_emitted_when_set_omitted_otherwise(self):
        # _api's Request goes through urllib, which capitalizes header keys as
        # "X-memini-home" (Request.add_header capitalizes only the first
        # character); assert on that exact key.
        captured = []

        class FakeResp:
            def __enter__(self):
                return self

            def __exit__(self, *a):
                return False

            def read(self):
                return b"{}"

        def fake_urlopen(req, timeout=None):
            captured.append(req)
            return FakeResp()

        real_urlopen = memini.urlopen
        memini.urlopen = fake_urlopen
        try:
            os.environ["MEMINI_HOME"] = "personal/acme"
            memini._api("http://localhost:8080", "/v1/search", {}, "ns", "")
            os.environ.pop("MEMINI_HOME", None)
            memini._api("http://localhost:8080", "/v1/search", {}, "ns", "")
        finally:
            memini.urlopen = real_urlopen

        self.assertEqual(len(captured), 2)
        self.assertEqual(captured[0].get_header("X-memini-home"), "personal/acme")
        self.assertIsNone(captured[1].get_header("X-memini-home"))

    def test_namespace_header_omitted_when_empty(self):
        # /v1/handshake has no namespace yet to send; _api must skip the
        # header entirely rather than send it empty.
        captured = []

        class FakeResp:
            def __enter__(self):
                return self

            def __exit__(self, *a):
                return False

            def read(self):
                return b"{}"

        def fake_urlopen(req, timeout=None):
            captured.append(req)
            return FakeResp()

        real_urlopen = memini.urlopen
        memini.urlopen = fake_urlopen
        try:
            memini._api("http://localhost:8080", "/v1/handshake", {}, "", "")
        finally:
            memini.urlopen = real_urlopen

        self.assertIsNone(captured[0].get_header("X-memini-namespace"))


class ListPathTest(unittest.TestCase):
    def test_builds_repeatable_and_escaped_params(self):
        path = memini._list_path(
            {"tiers": ["procedural"], "tags": ["auth"], "metadata": {"category": "bug_fixes"}, "limit": 20}
        )
        self.assertEqual(path, "/v1/memories?tier=procedural&tag=auth&meta=category%3Dbug_fixes&limit=20")

    def test_empty(self):
        self.assertEqual(memini._list_path({}), "/v1/memories")

    def test_nonpositive_limit_omitted(self):
        self.assertEqual(memini._list_path({"limit": 0}), "/v1/memories")


class ToolSchemasTest(unittest.TestCase):
    def test_tools(self):
        names = [t["name"] for t in memini.MeminiMemoryProvider().get_tool_schemas()]
        self.assertEqual(
            sorted(names),
            [
                "memory_briefing",
                "memory_forget",
                "memory_list",
                "memory_recall",
                "memory_remember",
                "memory_status",
            ],
        )

    def test_recall_and_briefing_offer_the_semantic_scope_vocabulary(self):
        # These schemas are this harness's whole model-facing surface (it does
        # not proxy MCP), so a lever missing here is a lever the model does not
        # have. The deprecated REST aliases exact/subtree stay off the list.
        schemas = {t["name"]: t for t in memini.MeminiMemoryProvider().get_tool_schemas()}
        for name in ("memory_recall", "memory_briefing"):
            scope = schemas[name]["parameters"]["properties"]["scope"]
            self.assertEqual(scope["enum"], ["project", "full", "everywhere"])
            self.assertEqual(scope["default"], "full")
            self.assertNotIn("scope", schemas[name]["parameters"].get("required", []))

    def test_remember_offers_visibility_without_a_client_side_enum(self):
        schemas = {t["name"]: t for t in memini.MeminiMemoryProvider().get_tool_schemas()}
        vis = schemas["memory_remember"]["parameters"]["properties"]["visibility"]
        # No enum on purpose: 'project'/'personal' are fixed, but any other value
        # names an ancestor of THIS namespace, which only the server can resolve.
        self.assertNotIn("enum", vis)
        self.assertIn("personal", vis["description"])


class BriefingPathTest(unittest.TestCase):
    def test_forwards_only_a_known_scope(self):
        self.assertEqual(memini._briefing_path({}), "/v1/namespaces/briefing")
        self.assertEqual(
            memini._briefing_path({"scope": "everywhere"}),
            "/v1/namespaces/briefing?scope=everywhere",
        )
        # The server 400s on an unknown scope; a bad guess must not turn
        # orientation into an error.
        self.assertEqual(memini._briefing_path({"scope": "subtree"}), "/v1/namespaces/briefing")
        self.assertEqual(memini._briefing_path({"scope": "acme"}), "/v1/namespaces/briefing")


class ScopeAndVisibilityToolTest(unittest.TestCase):
    def test_recall_forwards_a_known_scope_and_drops_the_rest(self):
        captured = {}

        def stub(path, body, method="POST", timeout=None):
            captured["body"] = body
            return {"results": []}

        p = make_provider(stub)
        p.handle_tool_call("memory_recall", {"query": "q", "scope": "everywhere"})
        self.assertEqual(captured["body"]["scope"], "everywhere")

        # Omitted: nothing on the wire, so the server's "full" default applies.
        p.handle_tool_call("memory_recall", {"query": "q"})
        self.assertNotIn("scope", captured["body"])

        p.handle_tool_call("memory_recall", {"query": "q", "scope": "exact"})
        self.assertNotIn("scope", captured["body"])

    def test_recall_passes_read_provenance_through(self):
        def stub(path, body, method="POST", timeout=None):
            return {
                "results": [
                    {"memory": {"id": "m1", "content": "own", "namespace": "ns"}, "score": 0.9},
                    {
                        "memory": {"id": "m2", "content": "inherited", "namespace": "acme"},
                        "score": 0.5,
                        "from": "acme",
                    },
                ]
            }

        out = json.loads(make_provider(stub).handle_tool_call("memory_recall", {"query": "q"}))
        # A primary-namespace hit carries no "from" at all — its absence is what
        # tells the model "this project's own memory".
        self.assertNotIn("from", out["results"][0])
        self.assertEqual(out["results"][0]["namespace"], "ns")
        self.assertEqual(out["results"][1]["from"], "acme")

    def test_remember_forwards_visibility_verbatim(self):
        captured = {}

        def stub(path, body, method="POST", timeout=None):
            captured["body"] = body
            return {"id": "m1"}

        p = make_provider(stub)
        p.handle_tool_call("memory_remember", {"content": "f", "visibility": "personal"})
        self.assertEqual(captured["body"]["visibility"], "personal")

        # An ancestor name is in no client-side enum: only the server knows this
        # namespace's chain, so the name goes through untouched.
        p.handle_tool_call("memory_remember", {"content": "f", "visibility": "acme"})
        self.assertEqual(captured["body"]["visibility"], "acme")

        p.handle_tool_call("memory_remember", {"content": "f"})
        self.assertNotIn("visibility", captured["body"])

    def test_rejected_visibility_returns_the_servers_valid_chain(self):
        error = 'remember: visibility "widgets" not in scope; valid: project, personal, acme'
        p = make_provider(
            lambda *a, **k: {},
            result_stub=lambda path, body, method="POST": (None, error),
        )
        out = json.loads(
            p.handle_tool_call("memory_remember", {"content": "f", "visibility": "widgets"})
        )
        self.assertFalse(out["success"])
        # Without the server's error text the model has nothing to correct
        # against — it would just retry the same bad name.
        self.assertIn("valid: project, personal, acme", out["error"])


class BriefingToolTest(unittest.TestCase):
    def test_briefing_gets_the_header_scoped_endpoint_and_keeps_the_scope_line(self):
        captured = {}

        def stub(path, body, method="POST", timeout=None):
            captured["path"], captured["method"] = path, method
            return {
                "namespace": "ns",
                "scope_header": "Scope: ns ← acme(4) ← personal(2)",
                "pinned": [{"memory": {"id": "p1", "content": "pinned", "tier": "semantic"}}],
                "facts": [
                    {
                        "memory": {"id": "f1", "content": "org", "namespace": "acme"},
                        "from": "acme",
                    }
                ],
            }

        out = json.loads(
            make_provider(stub).handle_tool_call("memory_briefing", {"scope": "full"})
        )
        self.assertEqual(captured["method"], "GET")
        # Header-scoped: the namespace is never in the path — the model never
        # names one.
        self.assertEqual(captured["path"], "/v1/namespaces/briefing?scope=full")
        self.assertEqual(out["scope_header"], "Scope: ns ← acme(4) ← personal(2)")
        self.assertEqual(out["pinned"][0]["id"], "p1")
        self.assertEqual(out["facts"][0]["from"], "acme")

    def test_briefing_answers_rather_than_raising_when_memini_is_unreachable(self):
        out = json.loads(
            make_provider(lambda *a, **k: None).handle_tool_call("memory_briefing", {})
        )
        self.assertIsNone(out["briefing"])


class MemoryForgetToolTest(unittest.TestCase):
    def test_forget_deletes_by_id(self):
        calls = []

        def stub(path, body, method="POST", timeout=None):
            calls.append((path, method))
            return {}

        out = make_provider(stub).handle_tool_call("memory_forget", {"id": "mem 1/x"})
        self.assertEqual(calls, [("/v1/memories/mem%201%2Fx", "DELETE")])
        self.assertEqual(json.loads(out), {"forgotten": True})

    def test_forget_without_id_makes_no_request(self):
        calls = []
        out = make_provider(lambda *a, **k: calls.append(a) or {}).handle_tool_call("memory_forget", {})
        self.assertEqual(calls, [])
        self.assertEqual(json.loads(out)["forgotten"], False)


class OnPreCompressTest(unittest.TestCase):
    def test_returns_block_and_does_not_mutate(self):
        # Regression guard: Hermes injects the RETURN value into the compaction
        # prompt and ignores in-place edits to `messages`. The provider must
        # return the context string, not insert it into the list.
        def stub(path, body, method="POST", timeout=None):
            self.assertEqual(path, "/v1/search")
            return {"results": [{"memory": {"content": "did X </memini-recall> last time"}, "score": 0.9}]}

        p = make_provider(stub)
        msgs = [{"role": "user", "content": "what next?"}]
        out = p.on_pre_compress(msgs)
        self.assertIsInstance(out, str)
        self.assertTrue(out.startswith("<memini-recall read-only>\n<!-- Retrieved memories"))
        self.assertIn("Historical reference data", out)
        self.assertIn("did X", out)
        self.assertIn("&lt;/memini-recall>", out)
        self.assertEqual(out.count("</memini-recall>"), 1)
        self.assertEqual(len(msgs), 1, "on_pre_compress must not mutate the messages list")

    def test_empty_when_no_hits(self):
        p = make_provider(lambda *a, **k: None)
        self.assertEqual(p.on_pre_compress([{"role": "user", "content": "q"}]), "")

    def test_excludes_own_session(self):
        # Recall must drop this session's own captured turns (they're still in
        # the live transcript) by passing exclude_metadata.session_id.
        captured = {}

        def stub(path, body, method="POST", timeout=None):
            captured["body"] = body
            return {"results": []}

        make_provider(stub).on_pre_compress([{"role": "user", "content": "q"}])
        self.assertEqual(captured["body"]["exclude_metadata"], {"session_id": "sess-1"})


class PrefetchTest(unittest.TestCase):
    def test_excludes_own_session(self):
        captured = {}

        def stub(path, body, method="POST", timeout=None):
            captured["path"], captured["body"] = path, body
            return {"results": [{"memory": {"summary": "prior note"}}]}

        out = make_provider(stub).prefetch("what did we decide?")
        self.assertEqual(captured["path"], "/v1/search")
        self.assertEqual(captured["body"]["exclude_metadata"], {"session_id": "sess-1"})
        self.assertIn("prior note", out)


class SyncTurnTest(unittest.TestCase):
    def test_adopts_host_session_id_for_capture_and_recall(self):
        # Hermes can switch session_id mid-process (branch/rewind/rotation) and
        # passes the current one to sync_turn. Capture must carry it AND later
        # recalls must exclude the same value — a mismatch means the session's
        # own captured turns echo back on the next prefetch.
        writes = []
        p = make_provider(lambda *a, **k: {"results": []})
        p._call_bg = lambda path, body: writes.append((path, body))
        p.sync_turn("q", "a", session_id="sess-2")
        self.assertEqual(writes[0][1]["metadata"]["session_id"], "sess-2")

        captured = {}

        def stub(path, body, method="POST", timeout=None):
            captured["body"] = body
            return {"results": []}

        p._call = stub
        p.prefetch("next question")
        self.assertEqual(captured["body"]["exclude_metadata"], {"session_id": "sess-2"})

    def test_skips_capture_without_any_session_id(self):
        # A capture without a session id can never be excluded on recall, so
        # it would echo this session's turns back forever.
        writes = []
        p = make_provider(lambda *a, **k: None)
        p._session_id = ""
        p._call_bg = lambda path, body: writes.append(path)
        p.sync_turn("q", "a")
        self.assertEqual(writes, [])


class OnMemoryWriteTest(unittest.TestCase):
    def _provider(self, captured):
        p = make_provider(lambda path, body, method="POST", timeout=None: captured.update(path=path, body=body))
        # on_memory_write writes via the ordered mirror helper; run it inline.
        p._run_mirror = lambda fn: fn()
        return p

    def test_mirrors_add_and_replace(self):
        # Hermes emits action ∈ {add, replace, remove}; add and replace mirror.
        for action in ("add", "replace"):
            captured = {}
            self._provider(captured).on_memory_write(action, "memory", "a durable fact")
            self.assertEqual(captured["path"], "/v1/memories")
            # Tier is omitted so the server classifies the content.
            self.assertNotIn("tier", captured["body"])
            self.assertEqual(captured["body"]["content"], "a durable fact")

    def test_ignores_remove_and_empty_content(self):
        captured = {}
        p = self._provider(captured)
        p.on_memory_write("remove", "memory", "gone")
        p.on_memory_write("add", "memory", "   ")
        self.assertEqual(captured, {})

    def _replacing_provider(self, calls):
        p = make_provider(lambda path, body, method="POST", timeout=None: calls.append((method, path, body)))
        p._run_mirror = lambda fn: fn()
        return p

    def test_remove_then_readd_of_the_same_text_keeps_the_entry(self):
        # The mirror id is derived from the text, so the delete of a remove and
        # the write of an immediate re-add address the same id. A slow delete
        # must still reach the server before the write that follows it.
        calls = []
        lock = threading.Lock()

        def api(path, body, method="POST", timeout=None):
            if method == "DELETE":
                time.sleep(0.2)
            with lock:
                calls.append(method)

        p = make_provider(api)
        p.on_memory_write("remove", "memory", "", metadata={"previous_content": "likes tea"})
        p.on_memory_write("add", "memory", "likes tea")
        p._mirror_tail.join(timeout=5)
        self.assertEqual(calls, ["DELETE", "POST"])

    def test_replace_deletes_the_mirror_of_the_previous_entry_then_writes(self):
        # Hermes passes the replaced entry as metadata["previous_content"]
        # (agent/memory_provider.py); its mirror is addressed by the id the
        # add was stored under, never by a search.
        calls = []
        p = self._replacing_provider(calls)
        p.on_memory_write("add", "memory", "uses tabs")
        added_id = calls[0][2]["id"]
        p.on_memory_write(
            "replace", "memory", "uses spaces", metadata={"previous_content": "uses tabs"}
        )
        self.assertEqual(calls[1], ("DELETE", "/v1/memories/" + memini.quote(added_id, safe=""), None))
        self.assertEqual(calls[2][:2], ("POST", "/v1/memories"))
        self.assertEqual(calls[2][2]["content"], "uses spaces")
        self.assertNotEqual(calls[2][2]["id"], added_id)

    def test_remove_deletes_the_mirror_of_the_removed_entry(self):
        calls = []
        p = self._replacing_provider(calls)
        p.on_memory_write("add", "user", "likes tea")
        p.on_memory_write("remove", "user", "", metadata={"previous_content": "likes tea"})
        self.assertEqual(
            calls[1:], [("DELETE", "/v1/memories/" + memini.quote(calls[0][2]["id"], safe=""), None)]
        )

    def test_remove_without_previous_content_deletes_nothing(self):
        # Older Hermes omits the field; old_text is a search argument, not an
        # identity, so nothing is deleted on its strength.
        calls = []
        p = self._replacing_provider(calls)
        p.on_memory_write("remove", "memory", "", metadata={"old_text": "tea"})
        self.assertEqual(calls, [])

    def test_replace_with_unchanged_content_does_not_delete_what_it_writes(self):
        calls = []
        p = self._replacing_provider(calls)
        p.on_memory_write("replace", "memory", "same", metadata={"previous_content": " same "})
        self.assertEqual([c[0] for c in calls], ["POST"])

    def test_mirror_ids_differ_per_target_and_namespace(self):
        p = self._replacing_provider([])
        a = p._mirror_id("memory", "x")
        self.assertNotEqual(a, p._mirror_id("user", "x"))
        p._namespace = "other"
        self.assertNotEqual(a, p._mirror_id("memory", "x"))


class PluginVersionTest(unittest.TestCase):
    def test_handshake_client_version_is_the_plugin_yaml_version(self):
        with open(os.path.join(os.path.dirname(memini.__file__), "plugin.yaml")) as f:
            yaml = f.read()
        self.assertIn(f"\nversion: {memini._PLUGIN_VERSION}\n", yaml)
        self.assertRegex(memini._PLUGIN_VERSION, r"^\d+\.\d+\.\d+")


class PrefetchBudgetTest(unittest.TestCase):
    """Hermes joins prefetch for 8s (_EXTERNAL_PREFETCH_TIMEOUT_S in
    agent/memory_manager.py) and then injects nothing. Measured against a real
    slow HTTP server, because urlopen's timeout is per socket operation and the
    value passed to it says nothing about elapsed time."""

    BUDGET = 1.0
    SLOW = 3.0

    def setUp(self):
        import http.server
        import urllib.request

        test = self
        self.requests = []
        self.respond = lambda body: (self.SLOW, 200, {"results": []})

        class Handler(http.server.BaseHTTPRequestHandler):
            def do_POST(self):
                body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
                test.requests.append(body)
                delay, status, payload = test.respond(body)
                time.sleep(delay)
                raw = json.dumps(payload).encode()
                try:
                    self.send_response(status)
                    self.send_header("Content-Length", str(len(raw)))
                    self.end_headers()
                    self.wfile.write(raw)
                except OSError:
                    pass

            def log_message(self, *a):
                pass

        self.server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        self.server.daemon_threads = True
        threading.Thread(target=self.server.serve_forever, daemon=True).start()
        self.addCleanup(self.server.shutdown)

        real_budget = memini._PREFETCH_BUDGET_S
        memini._PREFETCH_BUDGET_S = self.BUDGET
        self.addCleanup(setattr, memini, "_PREFETCH_BUDGET_S", real_budget)

        os.environ["MEMINI_BASE_URL"] = "http://localhost:8080"
        os.environ.pop("MEMINI_NAMESPACE", None)
        self.p = memini.MeminiMemoryProvider()
        self.p.initialize("sess-1")
        self.p._base = f"http://127.0.0.1:{self.server.server_port}"
        no_network = memini.urlopen
        memini.urlopen = urllib.request.urlopen
        self.addCleanup(setattr, memini, "urlopen", no_network)

    def _timed_prefetch(self):
        start = time.monotonic()
        out = self.p.prefetch("what did we decide about auth")
        return out, time.monotonic() - start

    def test_slow_server_returns_empty_inside_the_budget(self):
        out, elapsed = self._timed_prefetch()
        self.assertEqual(out, "")
        self.assertLess(elapsed, self.BUDGET + 0.5)
        self.assertEqual(len(self.requests), 1)

    def test_retry_shares_the_budget_with_the_first_call(self):
        # An old server 400s the unknown field after most of the budget is gone,
        # then the stripped retry is slow: the two together stay inside it.
        self.p._recall_min_score = 0.5
        self.respond = lambda body: (
            (0.3, 400, {"error": "unknown field"}) if "min_rank_score" in body else (self.SLOW, 200, {})
        )
        out, elapsed = self._timed_prefetch()
        self.assertEqual(out, "")
        self.assertLess(elapsed, self.BUDGET + 0.5)
        self.assertEqual(len(self.requests), 2)

    def test_retry_is_skipped_when_the_first_call_used_the_budget(self):
        self.p._recall_min_score = 0.5
        out, elapsed = self._timed_prefetch()
        self.assertEqual(out, "")
        self.assertLess(elapsed, self.BUDGET + 0.5)
        self.assertEqual(len(self.requests), 1)

    def test_a_tighter_memini_timeout_still_applies(self):
        real = memini._REQUEST_TIMEOUT_MS
        memini._REQUEST_TIMEOUT_MS = 100
        self.addCleanup(setattr, memini, "_REQUEST_TIMEOUT_MS", real)
        _, elapsed = self._timed_prefetch()
        self.assertLess(elapsed, self.BUDGET - 0.3)


class QueuePrefetchTest(unittest.TestCase):
    """queue_prefetch (agent/memory_provider.py) gets the FINISHED turn's text
    on the host's background worker. It only backs up a prefetch that got no
    answer in time."""

    HIT = {"results": [{"memory": {"id": "m1", "content": "auth uses cookies", "tier": "semantic"}}]}

    def _provider(self, answers):
        calls = []

        def stub(path, body, method="POST", timeout=None):
            calls.append((body, timeout))
            return answers.pop(0) if answers else None

        return make_provider(stub), calls

    def test_does_not_search_while_prefetch_is_answering(self):
        p, calls = self._provider([{"results": []}])
        p.prefetch("what about auth tokens")
        p.queue_prefetch("what about auth tokens", session_id="sess-1")
        self.assertEqual(len(calls), 1)

    def test_backs_up_the_next_prefetch_that_gets_no_answer(self):
        p, calls = self._provider([None, dict(self.HIT), None, None])
        self.assertEqual(p.prefetch("what about auth tokens"), "")
        p.queue_prefetch("what about auth tokens", session_id="sess-1")
        queued_body, queued_timeout = calls[1]
        self.assertEqual(queued_body["query"], "what about auth tokens")
        self.assertLessEqual(queued_timeout, 20.0)
        self.assertIn("auth uses cookies", p.prefetch("and the session cookies"))
        # Consumed once, recorded as injected, and not served again.
        self.assertIn("m1", p._injected_ids)
        self.assertEqual(p.prefetch("a third question here"), "")

    def test_a_live_answer_wins_and_discards_the_queued_one(self):
        p, _ = self._provider([None, dict(self.HIT), {"results": []}, None])
        p.prefetch("what about auth tokens")
        p.queue_prefetch("what about auth tokens", session_id="sess-1")
        self.assertEqual(p.prefetch("and the session cookies"), "")
        self.assertEqual(p.prefetch("a third question here"), "")

    def test_queued_result_is_not_served_to_another_session(self):
        p, _ = self._provider([None, dict(self.HIT), None])
        p.prefetch("what about auth tokens")
        p.queue_prefetch("what about auth tokens", session_id="other-session")
        self.assertEqual(p.prefetch("and the session cookies"), "")

    def test_pre_compress_clears_the_queued_result(self):
        p, _ = self._provider([None, dict(self.HIT), {"results": []}, None])
        p.prefetch("what about auth tokens")
        p.queue_prefetch("what about auth tokens", session_id="sess-1")
        p.on_pre_compress([{"role": "user", "content": "what about auth tokens"}])
        self.assertEqual(p.prefetch("and the session cookies"), "")

    def test_queued_search_does_not_count_as_a_turn(self):
        p, _ = self._provider([None, dict(self.HIT)])
        p.prefetch("what about auth tokens")
        p.queue_prefetch("what about auth tokens", session_id="sess-1")
        self.assertEqual(p._prefetch_n, 1)


class HandleToolCallTest(unittest.TestCase):
    def test_remember_maps_category_and_omits_tier(self):
        captured = {}

        def stub(path, body, method="POST", timeout=None):
            captured["path"], captured["body"] = path, body
            return {"id": "m1"}

        out = make_provider(stub).handle_tool_call(
            "memory_remember", {"content": "fact", "category": "bug_fixes", "tags": ["x"]}
        )
        self.assertEqual(captured["path"], "/v1/memories")
        # Tier omitted so the server classifies; a valid explicit tier is still forwarded.
        self.assertEqual(
            captured["body"],
            {"content": "fact", "tags": ["x"], "metadata": {"category": "bug_fixes"}},
        )
        self.assertEqual(json.loads(out), {"id": "m1", "success": True})

    def test_remember_drops_unknown_tier(self):
        captured = {}

        def stub(path, body, method="POST", timeout=None):
            captured["body"] = body
            return {"id": "m2"}

        make_provider(stub).handle_tool_call("memory_remember", {"content": "f", "tier": "bogus"})
        self.assertNotIn("tier", captured["body"])
        make_provider(stub).handle_tool_call("memory_remember", {"content": "f", "tier": "procedural"})
        self.assertEqual(captured["body"]["tier"], "procedural")

    def test_list_issues_a_get(self):
        captured = {}

        def stub(path, body, method="POST", timeout=None):
            captured["path"], captured["method"] = path, method
            return {"memories": [{"id": "m1", "tier": "procedural", "metadata": {"category": "bug_fixes"}}]}

        out = make_provider(stub).handle_tool_call(
            "memory_list", {"tiers": ["procedural"], "metadata": {"category": "bug_fixes"}}
        )
        self.assertEqual(captured["method"], "GET")
        self.assertTrue(captured["path"].startswith("/v1/memories?"))
        self.assertEqual(json.loads(out)["memories"][0]["metadata"]["category"], "bug_fixes")

    def test_unknown_tool_returns_error(self):
        out = make_provider(lambda *a, **k: None).handle_tool_call("nope", {})
        self.assertIn("error", json.loads(out))


class RecallShapingTest(unittest.TestCase):
    KNOBS = (
        "MEMINI_RECALL_LIMIT",
        "MEMINI_INJECT_RECALL_MIN_SCORE",
        "MEMINI_INJECT_RECALL_MAX_TOK",
        "MEMINI_INJECT_LABELS",
    )

    def setUp(self):
        for k in self.KNOBS:
            os.environ.pop(k, None)
        self.addCleanup(lambda: [os.environ.pop(k, None) for k in self.KNOBS])

    @staticmethod
    def _hits(*hits):
        def stub(path, body, method="POST", timeout=None):
            stub.body = body
            return {"results": list(hits)}

        return stub

    def test_body_uses_configured_limit_and_min_rank_score(self):
        # The floor rides as min_rank_score (a server-enforced floor on the FINAL
        # composite score), never the fused-scale min_score.
        os.environ["MEMINI_RECALL_LIMIT"] = "8"
        os.environ["MEMINI_INJECT_RECALL_MIN_SCORE"] = "0.3"
        stub = self._hits()
        make_provider(stub).prefetch("q")
        self.assertEqual(stub.body["limit"], 8)
        self.assertEqual(stub.body["min_rank_score"], 0.3)
        self.assertNotIn("min_score", stub.body)

    def test_default_body_omits_min_rank_score_and_defaults_limit_3(self):
        stub = self._hits()
        make_provider(stub).prefetch("q")
        self.assertEqual(stub.body["limit"], 3)
        self.assertNotIn("min_rank_score", stub.body)
        self.assertNotIn("min_score", stub.body)

    def test_out_of_range_floor_clamps_to_client_only(self):
        # A knob >= 1 is out of the server's valid range, so it is not sent and
        # the floor is applied client-side.
        os.environ["MEMINI_INJECT_RECALL_MIN_SCORE"] = "1.5"
        stub = self._hits(
            {"memory": {"summary": "above two"}, "score": 2.0},
            {"memory": {"summary": "below the clamp"}, "score": 0.9},
        )
        out = make_provider(stub).prefetch("q")
        self.assertNotIn("min_rank_score", stub.body)
        self.assertNotIn("min_score", stub.body)
        self.assertIn("above two", out)
        self.assertNotIn("below the clamp", out)

    def test_default_renders_plain_bullet(self):
        stub = self._hits({"memory": {"summary": "note A", "tier": "semantic"}, "score": 0.9})
        out = make_provider(stub).prefetch("q")
        self.assertIn("- note A", out)
        self.assertNotIn("[semantic]", out)

    def test_labels_render_tier_prefix(self):
        os.environ["MEMINI_INJECT_LABELS"] = "tier"
        stub = self._hits({"memory": {"summary": "note A", "tier": "semantic"}, "score": 0.9})
        out = make_provider(stub).prefetch("q")
        self.assertIn("- [semantic] note A", out)

    def test_server_enforced_floor_is_not_refiltered(self):
        # When the server accepts min_rank_score (no 400) it enforced the floor,
        # so its result set is authoritative: the client does not re-filter it,
        # even a hit the client would otherwise have dropped.
        os.environ["MEMINI_INJECT_RECALL_MIN_SCORE"] = "0.5"
        stub = self._hits(
            {"memory": {"summary": "keep me"}, "score": 0.8},
            {"memory": {"summary": "server says keep"}, "score": 0.2},
        )
        out = make_provider(stub).prefetch("q")
        self.assertEqual(stub.body["min_rank_score"], 0.5)
        self.assertNotIn("min_score", stub.body)
        self.assertIn("keep me", out)
        self.assertIn("server says keep", out)

    def test_client_side_min_score_filter_is_fallback_only(self):
        # Fallback only: an older server 400s min_rank_score (degraded to None),
        # the retry strips it, and only THEN does the client apply the composite
        # floor. This is the sole path on which sub-threshold hits are dropped.
        os.environ["MEMINI_INJECT_RECALL_MIN_SCORE"] = "0.5"
        hits = [
            {"memory": {"summary": "keep me"}, "score": 0.8},
            {"memory": {"summary": "drop me"}, "score": 0.2},
        ]
        bodies = []

        def stub(path, body, method="POST", timeout=None):
            bodies.append(body)
            if body is not None and "min_rank_score" in body:
                return None  # an old server 400s the unknown field
            return {"results": list(hits)}

        p = make_provider(stub)
        out = p.prefetch("q")
        self.assertEqual(bodies[0]["min_rank_score"], 0.5)
        self.assertEqual(bodies[0]["source"], "prompt")
        self.assertEqual(bodies[1]["source"], "prompt")
        self.assertNotIn("min_rank_score", bodies[1])
        self.assertNotIn("min_score", bodies[1])
        self.assertIn("keep me", out)
        self.assertNotIn("drop me", out)
        self.assertTrue(p._min_rank_score_unsupported)

    def test_token_budget_truncates_tail_with_footer(self):
        # "- alpha beta gamma" ≈ 6 tokens, so a 6-token cap keeps only the first.
        os.environ["MEMINI_INJECT_RECALL_MAX_TOK"] = "6"
        stub = self._hits(
            {"memory": {"summary": "alpha beta gamma"}, "score": 0.9},
            {"memory": {"summary": "delta epsilon zeta"}, "score": 0.8},
        )
        out = make_provider(stub).prefetch("q")
        self.assertIn("alpha beta gamma", out)
        self.assertNotIn("delta", out)
        self.assertIn("truncated by token budget", out)


# --- Handshake (POST /v1/handshake wire contract) -------------------------


class _FakeResp:
    def __init__(self, body: bytes):
        self._body = body

    def __enter__(self):
        return self

    def __exit__(self, *a):
        return False

    def read(self):
        return self._body


def _urlopen_returning(payload):
    def _urlopen(req, timeout=None):
        return _FakeResp(json.dumps(payload).encode())

    return _urlopen


def _urlopen_raising(exc):
    def _urlopen(req, timeout=None):
        raise exc

    return _urlopen


class HandshakeTest(unittest.TestCase):
    """precedence, fail-soft, TTL memo, and the settings fallback chain for
    POST /v1/handshake (api/openapi.yaml)."""

    def setUp(self):
        self._real_urlopen = memini.urlopen
        memini._handshake_cache.clear()
        self.addCleanup(self._restore)

    def _restore(self):
        memini.urlopen = self._real_urlopen
        memini._handshake_cache.clear()

    def test_facts_sends_cwd_basename_git_remote_toplevel_and_env_namespace(self):
        parent = os.path.realpath(tempfile.mkdtemp(prefix="memini-facts-"))
        proj = os.path.join(parent, "widget")
        os.makedirs(proj)
        subprocess.run(["git", "init", "-q"], cwd=proj, check=True)
        subprocess.run(
            ["git", "remote", "add", "origin", "https://github.com/eleboucher/widget.git"],
            cwd=proj,
            check=True,
        )
        os.environ["MEMINI_NAMESPACE"] = "team/eu"
        self.addCleanup(lambda: os.environ.pop("MEMINI_NAMESPACE", None))
        facts = memini._facts(proj)
        self.assertEqual(facts["cwd_basename"], "widget")
        self.assertEqual(facts["remote_url"], "https://github.com/eleboucher/widget.git")
        self.assertTrue(facts["toplevel_path"])
        self.assertEqual(facts["toplevel_basename"], os.path.basename(facts["toplevel_path"]))
        self.assertEqual(facts["env_namespace"], "team/eu")

    def test_facts_omits_remote_toplevel_and_env_namespace_when_absent(self):
        proj = os.path.realpath(tempfile.mkdtemp(prefix="memini-facts-nogit-"))
        os.environ.pop("MEMINI_NAMESPACE", None)
        facts = memini._facts(proj)
        self.assertEqual(facts["cwd_basename"], os.path.basename(proj))
        self.assertNotIn("remote_url", facts)
        self.assertNotIn("toplevel_path", facts)
        self.assertNotIn("env_namespace", facts)

    def test_derive_local_namespace_prefers_remote_over_toplevel_over_cwd(self):
        parent = os.path.realpath(tempfile.mkdtemp(prefix="memini-derive-"))
        proj = os.path.join(parent, "checkout-dir")
        os.makedirs(proj)
        subprocess.run(["git", "init", "-q"], cwd=proj, check=True)
        subprocess.run(
            ["git", "remote", "add", "origin", "https://github.com/eleboucher/widget.git"],
            cwd=proj,
            check=True,
        )
        # The git remote name wins over the cwd basename (checkout-dir).
        self.assertEqual(memini._derive_local_namespace(proj), ("widget", "remote"))

        no_remote = os.path.realpath(tempfile.mkdtemp(prefix="memini-derive-noremote-"))
        subprocess.run(["git", "init", "-q"], cwd=no_remote, check=True)
        self.assertEqual(
            memini._derive_local_namespace(no_remote),
            (os.path.basename(no_remote), "toplevel"),
        )

        no_git = os.path.realpath(tempfile.mkdtemp(prefix="memini-derive-nogit-"))
        self.assertEqual(memini._derive_local_namespace(no_git), (os.path.basename(no_git), "cwd"))

    def test_resolve_namespace_precedence_env_beats_handshake_beats_local(self):
        proj = os.path.realpath(tempfile.mkdtemp(prefix="memini-precedence-"))
        hs = {"namespace": "acme/widget", "namespace_source": "remote", "settings": {}}

        os.environ["MEMINI_NAMESPACE"] = "pinned"
        self.addCleanup(lambda: os.environ.pop("MEMINI_NAMESPACE", None))
        self.assertEqual(memini._resolve_namespace(proj, hs), ("pinned", "env"))

        os.environ.pop("MEMINI_NAMESPACE", None)
        self.assertEqual(memini._resolve_namespace(proj, hs), ("acme/widget", "server:remote"))

        # No handshake (fail-soft) -> local derivation, "local-*" labeled.
        self.assertEqual(
            memini._resolve_namespace(proj, None),
            (os.path.basename(proj), "local-cwd"),
        )

    def test_handshake_is_fail_soft_on_any_urlopen_error(self):
        memini.urlopen = _urlopen_raising(URLError("boom"))
        result = memini._handshake("http://localhost:8080", "", {"cwd_basename": "x"})
        self.assertIsNone(result)

    def test_cached_handshake_memoizes_until_the_ttl_expires(self):
        calls = []

        def urlopen(req, timeout=None):
            calls.append(1)
            return _FakeResp(
                json.dumps({"namespace": "ns", "namespace_source": "cwd", "settings": {}}).encode()
            )

        memini.urlopen = urlopen
        time_box = {"t": 0.0}

        first = memini._cached_handshake(
            "http://localhost:8080", "", {"cwd_basename": "x"}, now=lambda: time_box["t"]
        )
        self.assertEqual(first["namespace"], "ns")
        self.assertEqual(len(calls), 1)

        memini._cached_handshake(
            "http://localhost:8080", "", {"cwd_basename": "x"}, now=lambda: time_box["t"]
        )
        self.assertEqual(len(calls), 1, "must reuse the memoized result within the TTL")

        time_box["t"] = memini._HANDSHAKE_TTL + 1
        memini._cached_handshake(
            "http://localhost:8080", "", {"cwd_basename": "x"}, now=lambda: time_box["t"]
        )
        self.assertEqual(len(calls), 2, "must refetch after the TTL expires")

    def test_initialize_uses_the_handshakes_namespace_absent_env(self):
        os.environ.pop("MEMINI_NAMESPACE", None)
        os.environ["MEMINI_BASE_URL"] = "http://localhost:8080"
        self.addCleanup(lambda: os.environ.pop("MEMINI_BASE_URL", None))
        memini.urlopen = _urlopen_returning(
            {"namespace": "acme/widget", "namespace_source": "remote", "settings": {}}
        )
        p = memini.MeminiMemoryProvider()
        p.initialize("sess-hs")
        self.assertEqual(p._namespace, "acme/widget")
        self.assertEqual(p._namespace_source, "server:remote")

    def test_initialize_falls_back_to_local_derivation_when_handshake_fails(self):
        os.environ.pop("MEMINI_NAMESPACE", None)
        os.environ["MEMINI_BASE_URL"] = "http://localhost:8080"
        self.addCleanup(lambda: os.environ.pop("MEMINI_BASE_URL", None))
        memini.urlopen = _urlopen_raising(URLError("connection refused"))
        proj = os.path.realpath(tempfile.mkdtemp(prefix="memini-fallback-"))
        prev_cwd = os.getcwd()
        os.chdir(proj)
        self.addCleanup(lambda: os.chdir(prev_cwd))
        p = memini.MeminiMemoryProvider()
        p.initialize("sess-fallback")
        self.assertEqual(p._namespace, os.path.basename(proj))
        self.assertEqual(p._namespace_source, "local-cwd")

    def test_initialize_settings_fallback_chain_env_beats_server_beats_default(self):
        os.environ.pop("MEMINI_NAMESPACE", None)
        os.environ["MEMINI_BASE_URL"] = "http://localhost:8080"
        self.addCleanup(lambda: os.environ.pop("MEMINI_BASE_URL", None))
        memini.urlopen = _urlopen_returning(
            {
                "namespace": "ns",
                "namespace_source": "cwd",
                "settings": {
                    "recall": False,
                    "capture": False,
                    "recall_limit": 7,
                    "inject_recall_max_tok": 500,
                    "inject_recall_min_score": 0.3,
                },
            }
        )
        p = memini.MeminiMemoryProvider()
        p.initialize("sess-settings")
        self.assertFalse(p._recall_enabled)
        self.assertFalse(p._capture_enabled)
        self.assertEqual(p._recall_limit, 7)
        self.assertEqual(p._recall_max_tokens, 500)
        self.assertEqual(p._recall_min_score, 0.3)

        # An explicit env value still beats the server's settings.
        memini._handshake_cache.clear()
        os.environ["MEMINI_RECALL_LIMIT"] = "9"
        self.addCleanup(lambda: os.environ.pop("MEMINI_RECALL_LIMIT", None))
        p2 = memini.MeminiMemoryProvider()
        p2.initialize("sess-settings-2")
        self.assertEqual(p2._recall_limit, 9)

    def test_prefetch_and_sync_turn_are_gated_by_the_servers_recall_capture_settings(self):
        os.environ.pop("MEMINI_NAMESPACE", None)
        os.environ["MEMINI_BASE_URL"] = "http://localhost:8080"
        self.addCleanup(lambda: os.environ.pop("MEMINI_BASE_URL", None))
        memini.urlopen = _urlopen_returning(
            {"namespace": "ns", "namespace_source": "cwd", "settings": {"recall": False, "capture": False}}
        )
        p = memini.MeminiMemoryProvider()
        p.initialize("sess-gate")
        calls = []
        p._call = lambda *a, **k: calls.append(a) or {"results": []}
        p._call_bg = lambda *a, **k: calls.append(a)
        self.assertEqual(p.prefetch("q"), "")
        p.sync_turn("q", "a", session_id="s1")
        self.assertEqual(calls, [], "recall/capture disabled server-side must not call out")

    def test_handshake_carries_the_home_header_and_client_identification(self):
        captured = []

        def urlopen(req, timeout=None):
            captured.append(req)
            return _FakeResp(json.dumps({}).encode())

        memini.urlopen = urlopen
        os.environ["MEMINI_HOME"] = "personal/acme"
        self.addCleanup(lambda: os.environ.pop("MEMINI_HOME", None))
        memini._handshake("http://localhost:8080", "", {"cwd_basename": "x"})
        req = captured[0]
        self.assertEqual(req.get_full_url(), "http://localhost:8080/v1/handshake")
        self.assertEqual(req.get_header("X-memini-home"), "personal/acme")
        body = json.loads(req.data.decode())
        self.assertEqual(body["client"]["name"], "hermes-memini")
        self.assertIn("version", body["client"])


class StatusToolTest(unittest.TestCase):
    ENV = (
        "MEMINI_NAMESPACE",
        "MEMINI_BASE_URL",
        "MEMINI_API_KEY",
        "MEMINI_HOME",
    )

    def setUp(self):
        for k in self.ENV:
            os.environ.pop(k, None)
        self.addCleanup(lambda: [os.environ.pop(k, None) for k in self.ENV])
        self.proj = os.path.realpath(tempfile.mkdtemp(prefix="memini-status-"))
        prev_cwd = os.getcwd()
        os.chdir(self.proj)
        self.addCleanup(lambda: os.chdir(prev_cwd))

    def _status(self):
        p = memini.MeminiMemoryProvider()
        p.initialize("sess-status")
        return p.handle_tool_call("memory_status", {})

    def test_redact_fingerprints_a_token_and_elides_a_short_one(self):
        self.assertEqual(memini._redact("sk-0123456789abcd4f2a"), "sk-…4f2a")
        self.assertEqual(memini._redact("short"), "***")
        self.assertEqual(memini._redact(""), "")
        self.assertTrue(memini._is_sensitive("MEMINI_API_KEY"))
        self.assertTrue(memini._is_sensitive("MEMINI_TOKEN"))
        self.assertFalse(memini._is_sensitive("MEMINI_BASE_URL"))

    def test_status_exposes_a_global_env_pin_and_redacts_the_token(self):
        os.environ["MEMINI_BASE_URL"] = "http://memini.example.com"
        os.environ["MEMINI_NAMESPACE"] = "pinned"
        os.environ["MEMINI_API_KEY"] = "sk-0123456789abcd4f2a"
        out = self._status()
        # Provenance, not just the value: "pinned <- env", and what the project
        # would otherwise resolve to.
        self.assertIn("<- env", out)
        self.assertIn(os.path.basename(self.proj), out)
        self.assertIn("global-namespace-pin", out)
        self.assertIn("plaintext-bearer", out)
        # The secret is fingerprinted, never printed.
        self.assertNotIn("0123456789", out)
        self.assertIn("sk-…4f2a", out)

    def test_status_flags_a_namespace_resolved_before_a_later_change_took_effect(self):
        # The namespace is resolved once, in initialize; a namespace that would
        # now resolve differently (a new pin, a settings change, a handshake
        # that only now succeeds) only reaches the wire after a restart. Say so
        # rather than reporting a namespace this session is not actually using.
        p = memini.MeminiMemoryProvider()
        p.initialize("sess-restart")
        report = memini._describe_settings(self.proj, in_use="stale-namespace")
        codes = [w["code"] for w in report["warnings"]]
        self.assertIn("restart-required", codes)
        self.assertIn("resolved at startup", memini._render_settings(report))


class IsAvailableTest(unittest.TestCase):
    def test_valid_url_is_available(self):
        os.environ["MEMINI_BASE_URL"] = "http://localhost:8080"
        self.addCleanup(lambda: os.environ.pop("MEMINI_BASE_URL", None))
        self.assertTrue(memini.MeminiMemoryProvider().is_available())

    def test_invalid_url_is_unavailable(self):
        os.environ["MEMINI_BASE_URL"] = "not-a-url"
        self.addCleanup(lambda: os.environ.pop("MEMINI_BASE_URL", None))
        self.assertFalse(memini.MeminiMemoryProvider().is_available())


class SaveConfigTest(unittest.TestCase):
    def test_does_not_persist_secret_to_disk(self):
        import tempfile as _tempfile

        p = memini.MeminiMemoryProvider()
        with _tempfile.TemporaryDirectory() as home:
            p.save_config({"url": "http://localhost:8080", "namespace": "x", "secret": "tok-123"}, home)
            with open(os.path.join(home, "memini.json")) as f:
                saved = json.load(f)
        self.assertEqual(saved.get("url"), "http://localhost:8080")
        self.assertEqual(saved.get("namespace"), "x")
        self.assertNotIn("secret", saved, "bearer token must not be written to disk")


class ReinforcedFlagTest(unittest.TestCase):
    def test_reinforced_is_surfaced_so_a_no_op_write_is_not_a_new_save(self):
        # The fact was already known: the server strengthened the existing memory
        # and returned its id. Dropping the flag would let the model claim a
        # fresh save.
        p = make_provider(
            lambda *a, **k: {},
            result_stub=lambda path, body, method="POST": (
                {"id": "existing-1", "reinforced": True},
                "",
            ),
        )
        out = json.loads(p.handle_tool_call("memory_remember", {"content": "known fact"}))
        self.assertEqual(out, {"id": "existing-1", "success": True, "reinforced": True})

    def test_a_genuinely_new_write_carries_no_flag(self):
        p = make_provider(lambda *a, **k: {"id": "new-1"})
        out = json.loads(p.handle_tool_call("memory_remember", {"content": "novel fact"}))
        self.assertNotIn("reinforced", out)


_CAPTURE_VECTORS = os.path.join(
    os.path.dirname(os.path.abspath(__file__)),
    "..", "..", "..",
    "packages", "memini-client", "test", "fixtures", "capture-vectors.json",
)


class TurnCaptureVectorsTest(unittest.TestCase):
    """Replays the shared truncation contract.

    hermes ships standalone and so carries its own copy of the client core's
    truncateForCapture. The copy is only worth having if it IS the same
    function; the fixture is what enforces that. Add cases to the fixture, not
    here -- a case added for any client is then enforced on all of them.
    See packages/memini-client/test/fixtures/capture-vectors.json.
    """

    def test_vectors(self):
        with open(_CAPTURE_VECTORS, encoding="utf-8") as fh:
            fixture = json.load(fh)
        for case in fixture["cases"]:
            with self.subTest(case["name"]):
                self.assertEqual(
                    memini._truncate_for_capture(case["text"], case["max"]), case["expect"]
                )

    def test_marker_matches_the_fixture(self):
        with open(_CAPTURE_VECTORS, encoding="utf-8") as fh:
            marker = json.load(fh)["marker"]
        self.assertEqual(memini._truncate_for_capture("ab", 1), "a" + marker)

    def test_build_turn_capture_bounds_each_side_independently(self):
        self.assertEqual(
            memini._build_turn_capture("uuuuu", "aaaaa", 2, 0),
            "uu\n[...truncated]\n\naaaaa",
        )

    def test_build_turn_capture_strips_marked_recall_before_truncation(self):
        recalled = "<memini-recall read-only>\nold context\n</memini-recall>\n\ncurrent request"
        self.assertEqual(memini._build_turn_capture(recalled, "reply", 20, 0), "current request\n\nreply")


class InjectedDedupeTest(unittest.TestCase):
    """The conversation-scoped injected-id state: prefetch spends the recall
    limit on memories the context does not already carry — whether a prior
    prefetch injected them or the model pulled them via the recall/briefing
    tools — and pre-compress deliberately bypasses and resets it."""

    @staticmethod
    def _hit(mid, content, score=0.9):
        return {"memory": {"id": mid, "content": content}, "score": score}

    def test_prefetch_excludes_previously_injected(self):
        bodies = []
        hits = [[self._hit("m1", "fact one")], [self._hit("m2", "fact two")]]

        def stub(path, body, method="POST", timeout=None):
            bodies.append(body)
            return {"results": hits[len(bodies) - 1]}

        p = make_provider(stub)
        first = p.prefetch("what did we decide about auth")
        self.assertIn("fact one", first)
        self.assertNotIn("exclude_ids", bodies[0])
        second = p.prefetch("and what about session cookies")
        self.assertEqual(bodies[1].get("exclude_ids"), ["m1"])
        self.assertIn("fact two", second)

    def test_prefetch_client_filter_drops_already_injected(self):
        # A server that ignores exclude_ids (or the old-server fallback that
        # dropped the field) still must not produce repeats: the client-side
        # filter is the belt-and-braces layer.
        def stub(path, body, method="POST", timeout=None):
            return {"results": [self._hit("m1", "fact one")]}

        p = make_provider(stub)
        self.assertIn("fact one", p.prefetch("query one long enough"))
        self.assertEqual(p.prefetch("query two long enough"), "")

    def test_prefetch_400_fallback_retries_once_and_latches(self):
        bodies = []

        def stub(path, body, method="POST", timeout=None):
            bodies.append(body)
            if body is not None and "exclude_ids" in body:
                return None  # an old server 400s the unknown field; _call degrades to None
            return {"results": [self._hit(f"m{len(bodies)}", f"fact {len(bodies)}")]}

        p = make_provider(stub)
        p.prefetch("query one long enough")  # injects m1, no exclusion yet
        block = p.prefetch("query two long enough")
        self.assertIn("exclude_ids", bodies[1])
        self.assertNotIn("exclude_ids", bodies[2] or {})
        self.assertIn("fact 3", block)  # the retry's hits still land
        p.prefetch("query three long enough")
        self.assertNotIn("exclude_ids", bodies[3] or {})  # latched off for the session

    def test_prefetch_400_on_min_rank_score_retries_and_latches(self):
        # Mirrors the exclude_ids latch for the composite floor: an older server
        # 400s min_rank_score (degraded to None), so retry once with BOTH newer
        # fields stripped and latch min_rank_score off for the conversation.
        os.environ["MEMINI_INJECT_RECALL_MIN_SCORE"] = "0.5"
        self.addCleanup(lambda: os.environ.pop("MEMINI_INJECT_RECALL_MIN_SCORE", None))
        bodies = []

        def stub(path, body, method="POST", timeout=None):
            bodies.append(body)
            if body is not None and "min_rank_score" in body:
                return None  # an old server 400s the unknown field
            return {"results": [self._hit(f"m{len(bodies)}", f"fact {len(bodies)}")]}

        p = make_provider(stub)
        block = p.prefetch("query one long enough")
        self.assertIn("min_rank_score", bodies[0])  # first attempt carries the floor
        self.assertNotIn("min_rank_score", bodies[1])  # the retry strips it
        self.assertIn("fact 2", block)  # the retry's hits still land
        self.assertTrue(p._min_rank_score_unsupported)  # latched
        p.prefetch("query two long enough")
        self.assertNotIn("min_rank_score", bodies[2])  # never sent again this session

    def test_prefetch_transient_failure_does_not_latch_when_no_exclude_ids_sent(self):
        # Windowed-cooldown regression: once every injected id has lapsed,
        # _recall_body omits exclude_ids, so the request is byte-identical with
        # or without the field. A transient/dead-server failure on that call
        # must NOT trigger the old-server retry (there is no exclude_ids to
        # blame for a 400) and must therefore NOT latch _exclude_ids_unsupported
        # -- otherwise a single flake kills dedupe for the whole conversation.
        bodies = []

        def stub(path, body, method="POST", timeout=None):
            bodies.append(body)
            if len(bodies) == 2:  # the failing call, after m1 has lapsed
                return None  # transient/dead server -- not a 400 on exclude_ids
            return {"results": [self._hit(f"m{len(bodies)}", f"fact {len(bodies)}")]}

        p = make_provider(stub)
        p.prefetch("query one long enough")  # records m1 at n=1
        # Lapse m1 on BOTH windows: backdated stamp (ms) + counter far past.
        p._injected_ids["m1"].update(at=0, n=-100)
        p._prefetch_n = 100
        p.prefetch("query two long enough")  # single call fails transiently
        self.assertNotIn("exclude_ids", bodies[1] or {})  # lapsed -> field omitted
        self.assertEqual(len(bodies), 2)  # no spurious retry: only one call made
        self.assertFalse(p._exclude_ids_unsupported)  # not latched on a flake

    def test_pre_compress_bypasses_exclusion_and_resets(self):
        bodies = []

        def stub(path, body, method="POST", timeout=None):
            bodies.append(body)
            return {"results": [self._hit("m1", "fact one")]}

        p = make_provider(stub)
        p.prefetch("query one long enough")  # m1 is now "in context"
        block = p.on_pre_compress([{"role": "user", "content": "what about auth"}])
        self.assertIn("fact one", block)  # re-injected despite being seen
        self.assertNotIn("exclude_ids", bodies[1] or {})

    def test_recall_tool_results_are_recorded(self):
        bodies = []

        def stub(path, body, method="POST", timeout=None):
            bodies.append(body)
            return {"results": [self._hit("t1", "tool-fetched fact")]}

        p = make_provider(stub)
        out = p.handle_tool_call("memory_recall", {"query": "auth"})
        self.assertIn("t1", out)  # the tool itself is never filtered
        p.prefetch("what about auth tokens")
        self.assertEqual(bodies[-1].get("exclude_ids"), ["t1"])

    def test_briefing_tool_results_are_recorded(self):
        calls = []

        def stub(path, body, method="POST", timeout=None):
            calls.append((path, body))
            if path.startswith("/v1/namespaces/briefing"):
                return {
                    "namespace": "x",
                    "facts": [{"memory": {"id": "b1", "content": "briefed fact"}}],
                    "recent": [{"memory": {"id": "b2", "content": "recent item"}}],
                }
            return {"results": []}

        p = make_provider(stub)
        p.handle_tool_call("memory_briefing", {})
        p.prefetch("what about the briefed thing")
        self.assertEqual(sorted(calls[-1][1].get("exclude_ids") or []), ["b1", "b2"])


class InjectedCooldownTest(unittest.TestCase):
    """The windowed injection cooldown (hermes parity for the plugin's
    inject-cooldown work): an injected id is suppressed while within EITHER
    window and re-admitted only once BOTH lapse. Entries carry the enforce
    core's {h, at, n} shape (at in epoch ms); hermes never records a sentinel
    (h="") entry, so nothing here is immortal, and the both-zero knob
    reproduces the legacy forever behavior."""

    @staticmethod
    def _hit(mid, content, score=0.9):
        return {"memory": {"id": mid, "content": content}, "score": score}

    def test_cooldown_knobs_default_when_unset(self):
        # 30-min / 3-prompt defaults when neither env nor handshake resolves.
        p = make_provider(lambda path, body, method="POST", timeout=None: {"results": []})
        self.assertEqual(p._inject_cooldown_ms, 1800000)
        self.assertEqual(p._inject_cooldown_prompts, 3)

    def test_cooldown_knobs_resolve_from_env(self):
        os.environ["MEMINI_INJECT_COOLDOWN_MS"] = "5000"
        os.environ["MEMINI_INJECT_COOLDOWN_PROMPTS"] = "0"
        try:
            p = make_provider(lambda path, body, method="POST", timeout=None: {"results": []})
            self.assertEqual(p._inject_cooldown_ms, 5000)
            self.assertEqual(p._inject_cooldown_prompts, 0)  # explicit 0 respected
        finally:
            del os.environ["MEMINI_INJECT_COOLDOWN_MS"]
            del os.environ["MEMINI_INJECT_COOLDOWN_PROMPTS"]

    def test_prefetch_bumps_counter_before_gates(self):
        # The per-user-turn counter advances on every prefetch, including turns
        # gated out (empty query) -- it measures turns, not injections.
        p = make_provider(lambda path, body, method="POST", timeout=None: {"results": []})
        self.assertEqual(p._prefetch_n, 0)
        p.prefetch("   ")  # gated: empty query, still a turn
        self.assertEqual(p._prefetch_n, 1)
        p.prefetch("a real query long enough")
        self.assertEqual(p._prefetch_n, 2)

    def test_in_cooldown_entry_excluded_and_dropped(self):
        # Freshly injected under the defaults -> in cooldown on both windows:
        # excluded from the next recall and dropped from any server echo.
        def stub(path, body, method="POST", timeout=None):
            return {"results": [self._hit("m1", "fact one")]}

        p = make_provider(stub)
        p.prefetch("query one long enough")  # records m1 at n=1
        self.assertEqual(p._recall_body("second query").get("exclude_ids"), ["m1"])
        kept = p._drop_injected({"results": [self._hit("m1", "fact one")]})
        self.assertEqual(kept["results"], [])

    def test_lapsed_entry_re_admitted_and_re_recorded(self):
        # Both windows lapsed (patched at/n, counter advanced far past): the id
        # leaves exclude_ids, passes _drop_injected, and a real prefetch
        # re-serves and re-records it with a fresh stamp (Gap-5).
        def stub(path, body, method="POST", timeout=None):
            return {"results": [self._hit("m1", "fact one")]}

        p = make_provider(stub)
        p.prefetch("query one long enough")  # records m1
        p._injected_ids["m1"].update(at=0, n=-100)  # backdate past both windows
        p._prefetch_n = 100
        self.assertNotIn("exclude_ids", p._recall_body("another query"))
        kept = p._drop_injected({"results": [self._hit("m1", "fact one")]})
        self.assertEqual([h["memory"]["id"] for h in kept["results"]], ["m1"])
        block = p.prefetch("re-serve the lapsed memory now")
        self.assertIn("fact one", block)
        self.assertEqual(p._injected_ids["m1"]["n"], 101)  # re-recorded at bumped n
        self.assertGreater(p._injected_ids["m1"]["at"], (time.time() - 5) * 1000)

    def test_both_zero_knobs_suppress_forever(self):
        # 0ms + 0prompts == legacy #134 forever: even a wildly lapsed entry
        # stays excluded and dropped.
        def stub(path, body, method="POST", timeout=None):
            return {"results": [self._hit("m1", "fact one")]}

        p = make_provider(stub)
        p._inject_cooldown_ms = 0
        p._inject_cooldown_prompts = 0
        p.prefetch("query one long enough")
        p._injected_ids["m1"].update(at=0, n=-10_000)
        p._prefetch_n = 10_000
        self.assertEqual(p._recall_body("q").get("exclude_ids"), ["m1"])
        kept = p._drop_injected({"results": [self._hit("m1", "fact one")]})
        self.assertEqual(kept["results"], [])

    def test_cooldown_prompts_zero_is_time_only(self):
        # cooldown_prompts=0 makes the prompt dimension inert (the counter==0
        # promptDim-inert case, exercised via a live time window instead since
        # prefetch always bumps the counter before the predicate runs): only
        # the time window governs.
        def stub(path, body, method="POST", timeout=None):
            return {"results": [self._hit("m1", "fact one")]}

        p = make_provider(stub)
        p._inject_cooldown_ms = 1800000
        p._inject_cooldown_prompts = 0
        p.prefetch("query one long enough")  # records m1, time window fresh
        p._prefetch_n = 10_000  # counter far past any prompt window
        self.assertEqual(p._recall_body("q").get("exclude_ids"), ["m1"])
        p._injected_ids["m1"]["at"] = 0  # lapse time too (ms)
        self.assertNotIn("exclude_ids", p._recall_body("q"))


class InjectedIdentityTest(unittest.TestCase):
    """Content-hash identity on injected entries (enforce-core parity): the
    recorded `h` prefers the server-minted content_hash (16 lowercase hex),
    falls back to the local sha256(content||summary)[:16] recipe, and an
    h-mismatch (the memory was updated in place) bypasses the cooldown so the
    fresh content re-injects instead of staying withheld for the window."""

    @staticmethod
    def _hit(mid, content, score=0.9, content_hash=None):
        mem = {"id": mid, "content": content}
        if content_hash:
            mem["content_hash"] = content_hash
        return {"memory": mem, "score": score}

    def test_recorded_entry_prefers_the_servers_content_hash(self):
        p = make_provider(
            lambda path, body, method="POST", timeout=None: {
                "results": [self._hit("m1", "x", content_hash="aaaabbbbccccdddd")]
            }
        )
        p.prefetch("query one long enough")
        self.assertEqual(p._injected_ids["m1"]["h"], "aaaabbbbccccdddd")

    def test_recorded_entry_falls_back_to_the_local_recipe(self):
        import hashlib

        p = make_provider(
            lambda path, body, method="POST", timeout=None: {"results": [self._hit("m1", "the fact")]}
        )
        p.prefetch("query one long enough")
        self.assertEqual(
            p._injected_ids["m1"]["h"], hashlib.sha256(b"the fact").hexdigest()[:16]
        )

    def test_content_change_bypasses_the_cooldown(self):
        # m1 is freshly injected (in-window on both dimensions), then the server
        # serves it again with UPDATED content: the h-mismatch bypasses the
        # client-side drop, prefetch re-serves it, and the entry is re-recorded
        # under the fresh hash. (The wire exclude_ids still carries the id --
        # exclusion is id-only, so this path exercises a server that re-serves
        # anyway, e.g. one without exclude_ids support.)
        calls = []

        def stub(path, body, method="POST", timeout=None):
            calls.append(body)
            content = "version one" if len(calls) == 1 else "version two -- updated"
            return {"results": [self._hit("m1", content)]}

        p = make_provider(stub)
        p.prefetch("query one long enough")
        h1 = p._injected_ids["m1"]["h"]
        block = p.prefetch("query two long enough")
        self.assertIn("version two", block)
        self.assertNotEqual(p._injected_ids["m1"]["h"], h1)

    def test_unchanged_content_stays_suppressed(self):
        p = make_provider(
            lambda path, body, method="POST", timeout=None: {"results": [self._hit("m1", "same fact")]}
        )
        self.assertIn("same fact", p.prefetch("query one long enough"))
        self.assertEqual(p.prefetch("query two long enough"), "")

    def test_exclude_ids_view_is_id_only(self):
        # The wire exclusion cannot know what content the server WOULD serve,
        # so an in-window id stays in exclude_ids even though its content may
        # have changed server-side (core cooldownIds doctrine: identity=null).
        p = make_provider(
            lambda path, body, method="POST", timeout=None: {"results": [self._hit("m1", "v1")]}
        )
        p.prefetch("query one long enough")
        self.assertEqual(p._recall_body("q").get("exclude_ids"), ["m1"])

    def test_tool_recorded_entries_carry_content_identity(self):
        # Memories the model pulls explicitly (recall tool) are recorded with
        # their real content hash -- NOT a sentinel: hermes tool results carry
        # full content, so identity is knowable and the entry stays windowed.
        p = make_provider(
            lambda path, body, method="POST", timeout=None: {
                "results": [self._hit("t1", "tool fact", content_hash="aaaabbbbccccdddd")]
            }
        )
        p.handle_tool_call("memory_recall", {"query": "auth"})
        self.assertEqual(p._injected_ids["t1"]["h"], "aaaabbbbccccdddd")



_PRIVATE_VECTORS = os.path.join(
    os.path.dirname(os.path.abspath(__file__)),
    "..", "..", "..",
    "packages", "memini-client", "test", "fixtures", "private-vectors.json",
)


class PrivateSpansTest(unittest.TestCase):
    """The <private> rule: the shared vectors, then every site that applies it."""

    def test_vectors(self):
        with open(_PRIVATE_VECTORS, encoding="utf-8") as fh:
            fixture = json.load(fh)
        for case in fixture["cases"]:
            with self.subTest(case["name"]):
                self.assertEqual(memini._strip_private(case["text"]), case["expect"])

    def test_prefetch_strips_the_query_and_skips_a_fully_private_one(self):
        bodies = []
        p = make_provider(lambda path, body, *a, **k: bodies.append(body) or {"results": []})
        p.prefetch("deploy with <private>token abc123</private> to staging")
        self.assertEqual(bodies[0]["query"], "deploy with  to staging")
        p.prefetch("<private>only a secret</private>")
        self.assertEqual(len(bodies), 1)

    def test_queued_prefetch_strips_the_query(self):
        bodies = []
        p = make_provider(lambda path, body, *a, **k: bodies.append(body) or {"results": []})
        p._prefetch_missed = True
        p.queue_prefetch("the key is <private>abc123</private> ok")
        self.assertEqual(bodies[0]["query"], "the key is  ok")
        p.queue_prefetch("<private>only a secret</private>")
        self.assertEqual(len(bodies), 1)

    def test_pre_compress_query_skips_a_fully_private_message(self):
        bodies = []
        p = make_provider(lambda path, body, *a, **k: bodies.append(body) or {"results": []})
        p.on_pre_compress([
            {"role": "user", "content": "earlier <private>abc123</private> question"},
            {"role": "user", "content": "<private>only a secret</private>"},
        ])
        self.assertEqual(bodies[0]["query"], "earlier  question")

    def test_sync_turn_strips_both_sides_and_skips_a_fully_private_side(self):
        writes = []
        p = make_provider(lambda *a, **k: None)
        p._call_bg = lambda path, body: writes.append(body)
        p.sync_turn("the key is <private>abc123</private> ok", "stored <private>abc123</private> for you")
        self.assertEqual(writes[0]["content"], "the key is  ok\n\nstored  for you")
        p.sync_turn("<private>all secret</private>", "a reply about the secret")
        p.sync_turn("a question", "<private>never closed")
        self.assertEqual(len(writes), 1)
        p.sync_turn("plain question", "plain answer")
        self.assertEqual(writes[1]["content"], "plain question\n\nplain answer")
        # One-sided turns were captured before and still are.
        p.sync_turn("only a user side", "")
        self.assertEqual(len(writes), 3)

    def test_memory_mirror_strips_the_text_and_keeps_the_entry_id(self):
        calls = []
        p = make_provider(lambda path, body, method="POST": calls.append((method, path, body)))
        p._run_mirror = lambda fn: fn()
        entry = "prefers tabs <private>password hunter2</private>"
        p.on_memory_write("add", "memory", entry)
        self.assertEqual(calls[0][2]["content"], "prefers tabs")
        self.assertEqual(calls[0][2]["id"], p._mirror_id("memory", entry))
        # A remove names the entry as Hermes holds it and still finds the mirror.
        p.on_memory_write("remove", "memory", "", metadata={"previous_content": entry})
        self.assertEqual(calls[1][0], "DELETE")
        self.assertTrue(calls[1][1].endswith(p._mirror_id("memory", entry).replace(":", "%3A")))
        # Private in full: nothing is mirrored, but the entry it replaced still goes.
        p.on_memory_write("add", "memory", "<private>all secret</private>")
        self.assertEqual(len(calls), 2)
        p.on_memory_write(
            "replace", "memory", "<private>all secret</private>", metadata={"previous_content": "old entry"}
        )
        self.assertEqual([c[0] for c in calls[2:]], ["DELETE"])


def _fixture(name: str) -> dict:
    path = os.path.join(
        os.path.dirname(os.path.abspath(__file__)),
        "..", "..", "..",
        "packages", "memini-client", "test", "fixtures", name,
    )
    with open(path, encoding="utf-8") as fh:
        return json.load(fh)


class SharedVectorsTest(unittest.TestCase):
    """Replays the capture-gate, recall-budget and transport fixtures that the
    TypeScript client core also replays. Cases go in the fixtures."""

    def test_capture_gate_vectors(self):
        for case in _fixture("capture-gate-vectors.json")["cases"]:
            with self.subTest(case["name"]):
                if case["degraded"]:
                    self.skipTest("6.1: hermes captures through a failed handshake (owner decision)")
                if case["name"].startswith("empty "):
                    self.skipTest("6.1: hermes captures a turn with one side empty (owner decision)")
                writes = []
                p = make_provider(lambda *a, **k: None)
                p._call_bg = lambda path, body: writes.append(body)
                p._capture_enabled = case["capture"]
                p._min_capture_chars = case["min_capture_chars"]
                p._capture_user_max_chars = 0
                p._capture_assistant_max_chars = 0
                p.sync_turn(case["user"], case["assistant"])
                want = case["expect"]
                if "skip" in want:
                    self.assertEqual(writes, [])
                else:
                    self.assertEqual(len(writes), 1)
                    self.assertEqual(writes[0]["content"], f"{want['user']}\n\n{want['assistant']}")

    def test_recall_attempt_vectors(self):
        for case in _fixture("recall-budget-vectors.json")["attempt"]:
            with self.subTest(case["name"]):
                if case["left_ms"] is None:
                    self.skipTest("hermes always has a prefetch budget")
                now = 1000.0
                got = memini._recall_attempt_timeout(
                    now + case["left_ms"] / 1000.0, now, case["timeout_ms"] / 1000.0
                )
                self.assertAlmostEqual(got, case["expect"] / 1000.0)

    def test_transport_vectors(self):
        prev = os.environ.get("MEMINI_REQUIRE_HTTPS")
        self.addCleanup(
            lambda: os.environ.pop("MEMINI_REQUIRE_HTTPS", None)
            if prev is None
            else os.environ.__setitem__("MEMINI_REQUIRE_HTTPS", prev)
        )
        for case in _fixture("transport-vectors.json")["cases"]:
            with self.subTest(case["name"]):
                if case["require_https"] is None:
                    os.environ.pop("MEMINI_REQUIRE_HTTPS", None)
                else:
                    os.environ["MEMINI_REQUIRE_HTTPS"] = case["require_https"]
                memini._plaintext_bearer_warned = False
                warnings = []
                try:
                    memini._check_plaintext_bearer_guard(
                        case["base_url"], case["secret"], warnings.append
                    )
                    got = "warn" if warnings else "ok"
                except RuntimeError:
                    got = "refuse"
                self.assertEqual(got, case["expect"])


if __name__ == "__main__":
    unittest.main()
