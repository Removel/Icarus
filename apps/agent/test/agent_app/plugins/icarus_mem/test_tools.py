import asyncio
import json
import logging
from uuid import UUID

import httpx
import pytest

from agent_app.contracts.memory import (
    MemoryChannelBinding,
    MemoryEvidence,
    MemoryForkSession,
)
from agent_app.plugins.icarus_mem.client import IcarusMemClient
from agent_app.plugins.icarus_mem.config import PluginConfig
from agent_app.plugins.icarus_mem.plugin import IcarusMemPlugin
from icarus.core.identity import SessionIdentity
from icarus.core.models.messages import Message, TextPart


CHANNEL, RULE, DOC, LINK = (str(UUID(int=i)) for i in range(1, 5))
RULE_REF, DOC_REF = f"rule:{RULE}", f"knowledge:{DOC}"
EMBEDDING_ERROR = {"code": 900002, "error": {"stage": "embedding"}}


def row(kind, value, channel=CHANNEL):
    return {
        "memory": {"id": value, "kind": kind, "status": "active"},
        "detail": {"memory_id": value, "content": "private"},
        "links": [{"category": "membership", "status": "active", "from_kind": "memory",
                   "from_ref": value, "to_kind": "channel", "to_ref": channel}],
    }


@pytest.fixture
def memory(tmp_path):
    requests, replies = [], []

    def respond(request):
        requests.append(request)
        reply = replies.pop(0)
        if isinstance(reply, Exception):
            raise reply
        return httpx.Response(503 if "code" in reply else 200,
                              json=reply if "code" in reply else {"code": 0, "data": reply})

    async def resolve(identity):
        return MemoryChannelBinding(UUID(CHANNEL))

    http = httpx.AsyncClient(base_url="http://memory.test", transport=httpx.MockTransport(respond))
    plugin = IcarusMemPlugin("icarus-mem", identity=SessionIdentity.create(tmp_path), client=IcarusMemClient(http),
                             resolve_binding=resolve, config=PluginConfig(), logger=logging.getLogger())
    plugin.inputs["task"] = [("user", "use C21")]
    tools = {tool.definition.name: tool for tool in plugin.build_tools()}

    def call(name, **kwargs):
        return asyncio.run(tools[name].ainvoke(kwargs, task_id="task"))

    yield plugin, call, requests, replies
    asyncio.run(plugin.stop())


def test_keyword_retry_keeps_search_filters_and_does_not_retry_empty_results(memory):
    plugin, call, requests, replies = memory
    replies.extend([EMBEDDING_ERROR, {"items": []}])
    result = call("memory_recall", query=" C21 ", kinds=["rule"], top_k=2)
    assert result.output == {"keyword_only": True, "items": []}
    assert [json.loads(r.content) for r in requests] == [
        {"channel_id": CHANNEL, "query": " C21 ", "kinds": ["rule"], "top_k": 2, "mode": mode}
        for mode in ("hybrid", "keyword")
    ]
    replies.append({"items": []})
    assert call("memory_recall", query="C21").output == {"keyword_only": False, "items": []}

    async def unbound(identity):
        return None

    plugin.resolve_binding = unbound
    assert call("memory_recall", query="C21").error == "session_unbound"
    assert len(requests) == 3


def test_keyword_failure_ends_the_tool_call(memory):
    _, call, requests, replies = memory
    replies.extend([EMBEDDING_ERROR, httpx.ConnectError("offline")])
    assert call("memory_recall", query="B17").error == "memory_unavailable"
    assert [json.loads(r.content)["mode"] for r in requests] == ["hybrid", "keyword"]


def test_memory_read_and_knowledge_read_reject_other_kind_refs(memory):
    _, call, requests, replies = memory
    assert call("memory_read", ref=DOC_REF).error == "invalid_memory_arguments"
    assert call("memory_read", ref=DOC_REF, include_history=True).error == "invalid_memory_arguments"
    assert call("knowledge_read", ref=RULE_REF).error == "invalid_memory_arguments"
    assert requests == []


def test_reads_do_not_require_channel_membership_and_mark_truncation(memory):
    _, call, requests, replies = memory
    replies.append({"items": [row("rule", RULE, DOC)]})
    result = call("memory_read", ref=RULE_REF)
    assert result.success and result.output["ref"] == RULE_REF
    replies.extend([{"items": [row("knowledge", DOC, RULE)]}, {"memory_id": DOC, "content": "x" * 30000}])
    result = call("knowledge_read", ref=DOC_REF)
    assert result.output["truncated"] and len(result.output["content"]) < 30000
    assert requests[-1].url.path == f"/api/app/knowledge/{DOC}/content"


def test_evolution_checks_source_and_old_rule_then_reports_partial_commit(memory):
    _, call, requests, replies = memory
    args = {"records": [{"key": "new", "kind": "rule", "content": "use C21"}],
            "links": [{"start": RULE_REF, "end": "new", "category": "evolution", "description": "changed"}]}
    assert call("memory_remember", evidence="invented", **args).error == "evidence_unverified"
    assert requests == []
    replies.extend([{"items": [row("rule", RULE)]}, {"code": 900005, "error": {
        "stage": "sync_graph", "pg_outcome": "committed", "graph_outcome": "unknown",
    }}])
    result = call("memory_remember", evidence="use C21", **args)
    assert result.output["pg_outcome"] == "committed" and result.output["graph_outcome"] == "unknown"
    assert len(requests) == 2
    edge, = json.loads(requests[-1].content)["links"]
    assert edge["from"] == {"memory_id": RULE} and edge["to"] == {"ref": "new"}


def test_archive_checks_the_quote_and_current_state(memory):
    _, call, requests, replies = memory
    assert call("memory_archive", action="archive", ref=RULE_REF, evidence="archive B17").error == "evidence_unverified"
    assert not requests
    replies.extend([{"items": [row("rule", RULE)]}, {"memory": {"id": RULE, "kind": "rule", "status": "archived"}}])
    assert call("memory_archive", action="archive", ref=RULE_REF, evidence="C21").success
    assert requests[-1].method == "PATCH" and json.loads(requests[-1].content) == {"status": "archived"}


def test_a_call_stops_when_the_channel_changes_before_the_second_request(memory):
    plugin, call, requests, replies = memory
    bindings = [MemoryChannelBinding(UUID(CHANNEL)), MemoryChannelBinding(UUID(int=2))]

    async def resolve(identity):
        return bindings.pop(0) if bindings else MemoryChannelBinding(UUID(int=2))

    plugin.resolve_binding = resolve
    replies.append({"items": [row("knowledge", DOC)]})
    assert call("knowledge_read", ref=DOC_REF).error == "channel_changed"
    assert len(requests) == 1


def test_upload_checks_file_and_does_not_replay_after_lost_receipt(memory, tmp_path):
    _, call, requests, replies = memory
    args = {"evidence": "C21", "title": "build", "description": "steps"}
    assert not call("knowledge_record", file_ref="../private.md", **args).success
    (tmp_path / "build.md").write_text("upload content", encoding="utf-8")
    replies.append(httpx.ReadTimeout("timeout"))
    result = call("knowledge_record", file_ref="build.md", **args)
    assert result.output["pg_outcome"] == "unknown" and len(requests) == 1
    assert b"upload content" in requests[0].content and CHANNEL.encode() in requests[0].content


def test_relation_edit_verifies_both_endpoints_and_category(memory):
    _, call, requests, replies = memory
    args = {"start": RULE_REF, "end": DOC_REF, "category": "related", "link_ref": f"link:{LINK}",
            "description": "build", "evidence": "C21"}
    first = row("rule", RULE)
    edge = {"id": LINK, "from_kind": "memory", "from_ref": RULE, "to_kind": "memory", "to_ref": DOC,
            "category": "evolution", "status": "active"}
    first["links"].append(edge)
    replies.append({"items": [first, row("knowledge", DOC)]})
    assert call("rela_update", **args).error == "link_mismatch"
    edge["category"] = "related"
    replies.extend([{"items": [first, row("knowledge", DOC)]}, {"link": edge}])
    assert call("rela_update", **args).success
    assert requests[-1].url.path == f"/api/app/links/{LINK}"
    assert set(json.loads(requests[-1].content)) == {"description", "source", "source_ref"}


def test_search_and_read_keep_delivered_ids_in_metadata_only(memory):
    _, call, _, replies = memory
    replies.extend([
        {"items": [row("rule", RULE), row("rule", DOC)]},
        {"items": [row("rule", RULE)]},
    ])
    search = call("memory_recall", query="C21")
    assert search.metadata["delivered_memory_ids"] == [RULE, DOC]
    assert "channel" not in json.dumps(search.output)
    read = call("memory_read", ref=RULE_REF)
    assert read.metadata["delivered_memory_ids"] == [RULE]


def test_memory_read_history_returns_trimmed_nodes_links_and_active_deliveries(memory):
    _, call, requests, replies = memory
    other = str(UUID(int=8))
    replies.append({
        "root_id": RULE, "truncated": False,
        "nodes": [
            {"memory": {"id": RULE, "kind": "rule", "source": "user_stated", "updated_at": "t0"},
             "detail": {"memory_id": RULE, "content": "C21"}, "depth": 0},
            {"memory": {"id": other, "kind": "rule", "status": "archived"},
             "detail": {"memory_id": other, "content": "B17", "condition": "old"}, "depth": 1},
        ],
        "edges": [{"id": LINK, "from_ref": RULE, "to_ref": other, "description": "changed"}],
    })
    result = call("memory_read", ref=RULE_REF, include_history=True)
    assert result.success
    assert json.loads(requests[-1].content) == {"memory_id": RULE}
    assert [item["ref"] for item in result.output["items"]] == [RULE_REF, f"rule:{other}"]
    assert "depth" not in result.output["items"][0] and "status" not in result.output["items"][0]
    assert result.output["links"] == [{
        "from": RULE_REF, "to": f"rule:{other}", "description": "changed",
    }]
    assert result.metadata["delivered_memory_ids"] == [RULE]


def test_rela_read_uses_memory_anchor_and_drops_channel_neighbors(memory):
    _, call, requests, replies = memory
    other = str(UUID(int=8))
    replies.append({
        "anchor_kind": "memory", "anchor_id": RULE, "truncated": True,
        "neighbors": [
            {"kind": "memory", "memory": {"id": other, "kind": "rule"},
             "detail": {"memory_id": other, "content": "B17"}, "depth": 1},
            {"kind": "channel", "channel": {"id": CHANNEL}, "depth": 1},
        ],
        "edges": [{"id": LINK, "from_kind": "memory", "from_ref": RULE,
                   "to_kind": "memory", "to_ref": other, "category": "evolution",
                   "description": "changed"}],
    })
    result = call("rela_read", ref=RULE_REF)
    assert result.success
    assert json.loads(requests[-1].content) == {
        "anchor_kind": "memory", "anchor_id": RULE,
        "categories": ["related", "identity", "attribute", "evolution"],
    }
    assert result.output["truncated"] is True
    assert result.output["anchor_ref"] == RULE_REF
    assert [item["ref"] for item in result.output["items"]] == [f"rule:{other}"]
    assert result.output["links"] == [{
        "from": RULE_REF, "to": f"rule:{other}", "category": "evolution", "description": "changed",
    }]
    assert result.metadata["delivered_memory_ids"] == [other]


def _fork_session(*messages: Message) -> MemoryForkSession:
    return MemoryForkSession(evidence=MemoryEvidence(
        task_id="original-task", channel_id=UUID(CHANNEL),
        inputs=(("event-1", "use C21"),), messages=messages,
    ))


def test_fork_write_uses_only_original_tool_evidence(memory):
    plugin, _, requests, replies = memory
    original = Message("tool", [TextPart('{"success":true,"output":"build passed"}')], tool_call_id="build")
    lookup = Message("tool", [TextPart('{"success":true,"output":"fork lookup"}')], tool_call_id="search")
    tools = {tool.definition.name: tool for tool in plugin.fork_tools(_fork_session(original))}
    save = tools["memory_remember"]
    args = {"evidence": "fork lookup", "records": [{"key": "e", "kind": "event", "content": "build passed"}]}
    assert asyncio.run(save.ainvoke(args, task_messages=(lookup,))).error == "evidence_unverified"

    args["evidence"] = "build passed"
    replies.append({"events": [{"ref": "e", "memory_id": RULE}]})
    assert asyncio.run(save.ainvoke(args, task_messages=(lookup,))).success
    request, = requests
    body = json.loads(request.content)
    assert body["source_ref"] == "agent:original-task:tool:build"
    assert body["events"][0]["source"] == "observed"


def test_fork_write_timeout_blocks_a_different_write(memory, monkeypatch):
    plugin, _, _, _ = memory
    tools = {tool.definition.name: tool for tool in plugin.fork_tools(_fork_session())}
    save = tools["memory_remember"]
    attempts = []

    async def write(method, path, body):
        attempts.append(body)
        await asyncio.sleep(0)  # Let the tool deadline interrupt the pending write.
        return {}

    monkeypatch.setattr(plugin.client, "write", write)
    args = {"evidence": "use C21", "records": [{"key": "r", "kind": "rule", "content": "use C21"}]}
    result = asyncio.run(save.ainvoke(args, timeout_seconds=0))
    assert result.output["pg_outcome"] == "unknown"
    args["records"] = [{"key": "e", "kind": "event", "content": "use C21"}]
    assert asyncio.run(save.ainvoke(args)).error == "write_closed"
    assert len(attempts) == 1


def test_fork_validation_failure_allows_an_independent_write(memory):
    plugin, _, requests, replies = memory
    tool = next(t for t in plugin.fork_tools(_fork_session()) if t.definition.name == "memory_remember")
    replies.extend([
        {"code": 100001, "error": {"stage": "validate", "outcome": "not_applied"}},
        {"rules": [{"ref": "r", "memory_id": RULE}]},
    ])
    bad = {"evidence": "use C21", "records": [{"key": "e", "kind": "event", "content": "use C21",
                                              "time_range": "invalid"}]}
    rule = {"evidence": "use C21", "records": [{"key": "r", "kind": "rule", "content": "use C21"}]}
    assert asyncio.run(tool.ainvoke(bad)).output["pg_outcome"] == "not_applied"
    assert asyncio.run(tool.ainvoke(bad)).error == "duplicate_write"
    assert asyncio.run(tool.ainvoke(rule)).success
    assert len(requests) == 2


def test_fork_write_closes_after_an_unknown_receipt_and_never_replays(memory):
    plugin, _, requests, replies = memory
    session = _fork_session()
    tools = {tool.definition.name: tool for tool in plugin.fork_tools(session)}
    first = {"evidence": "use C21", "records": [{"key": "r", "kind": "rule", "content": "use C21"}]}
    second = {"evidence": "use C21", "records": [{"key": "s", "kind": "rule", "content": "use D22"}]}
    replies.append({"code": 900005, "error": {
        "stage": "sync_graph", "pg_outcome": "committed", "graph_outcome": "unknown",
    }})
    result = asyncio.run(tools["memory_remember"].ainvoke(first, task_id="ignored"))
    assert not result.success and result.output["graph_outcome"] == "unknown"
    blocked = asyncio.run(tools["memory_remember"].ainvoke(second, task_id="ignored"))
    assert blocked.error == "write_closed"
    assert len(requests) == 1


def test_fork_write_rejects_a_repeated_identical_attempt(memory):
    plugin, _, requests, replies = memory
    session = _fork_session()
    tool = {item.definition.name: item for item in plugin.fork_tools(session)}["memory_remember"]
    args = {"evidence": "use C21", "records": [{"key": "r", "kind": "rule", "content": "use C21"}]}
    replies.append({"rules": [{"ref": "r", "memory_id": str(UUID(int=9))}]})
    assert asyncio.run(tool.ainvoke(args, task_id="ignored")).success
    assert asyncio.run(tool.ainvoke(args, task_id="ignored")).error == "duplicate_write"
    assert len(requests) == 1


def test_fork_tools_stop_when_the_original_channel_changed(memory):
    plugin, _, requests, replies = memory
    session = _fork_session()
    tool = {item.definition.name: item for item in plugin.fork_tools(session)}["memory_recall"]

    async def changed(identity):
        return MemoryChannelBinding(UUID(int=2))

    plugin.resolve_binding = changed
    assert asyncio.run(tool.ainvoke({"query": "C21"}, task_id="ignored")).error == "channel_changed"
    assert session.aborted is True
    assert requests == []


def test_fork_tools_cover_all_session_memory_tools(memory):
    plugin, _, _, _ = memory
    main = {tool.definition.name for tool in plugin.build_tools()}
    fork = {tool.definition.name for tool in plugin.fork_tools(_fork_session())}
    assert fork == main == {
        "memory_recall", "memory_read", "rela_read", "knowledge_read",
        "memory_remember", "memory_archive", "knowledge_record", "rela_update",
    }


def test_fork_write_gate_applies_to_all_memory_writes(memory, monkeypatch):
    plugin, _, _, replies = memory
    session = _fork_session()
    tools = {tool.definition.name: tool for tool in plugin.fork_tools(session)}
    replies.append({"items": [row("rule", RULE)]})
    attempts = []

    async def write(method, path, body):
        attempts.append((method, path))
        await asyncio.sleep(0)
        return {}

    monkeypatch.setattr(plugin.client, "write", write)
    result = asyncio.run(tools["memory_archive"].ainvoke(
        {"evidence": "use C21", "ref": RULE_REF, "action": "archive"}, timeout_seconds=0,
    ))
    assert result.output["pg_outcome"] == "unknown"
    other = {"evidence": "use C21", "records": [{"key": "r", "kind": "rule", "content": "C21"}]}
    blocked = asyncio.run(tools["memory_remember"].ainvoke(other))
    assert blocked.error == "write_closed"
    assert len(attempts) == 1
