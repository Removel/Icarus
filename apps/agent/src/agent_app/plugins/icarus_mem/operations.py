"""Search, read and update records for the session's memory tools."""

import asyncio
from dataclasses import dataclass
import json
import os
from pathlib import Path
import stat
from uuid import UUID

from icarus.core.models.messages import Message, TextPart
from icarus.core.tools import ToolExecutionResult
from icarus.core.tools.result_budget import preview_json_value

from .access import Access, MemoryDenied, split_ref
from .arguments import (
    Archive, Evidence, KnowledgeRecord, Recall, Relation, RelationRead, Remember,
)
from .client import QueryEmbeddingError
from .context import memory_items, memory_ref_id


_GROUP = {"event": "events", "rule": "rules", "entity": "entities", "attribute": "entities"}
_MAX_FILE_BYTES = 50 << 20  # Default wiki.max_file_bytes in Icarus-mem.
# Leave room in the tool result for the document metadata and its reference.
_KNOWLEDGE_CONTENT_TOKENS = 12_000


def _delivered_ids(items: list[dict]) -> list[str]:
    """References the model can still see, kept outside the model-visible output."""

    ids: list[str] = []
    for item in items:
        value = memory_ref_id(item.get("ref"))
        if value is not None and value not in ids:
            ids.append(value)
    return ids


async def search(access: Access, args: Recall) -> ToolExecutionResult:
    channel = await access.check()
    keyword_only = False
    try:
        rows = await access.client.search(channel, args.query, top_k=args.top_k, kinds=args.kinds)
    except QueryEmbeddingError:
        channel = await access.check()
        rows = await access.client.search(channel, args.query, mode="keyword", top_k=args.top_k, kinds=args.kinds)
        keyword_only = True
    items = memory_items(rows)
    return ToolExecutionResult(
        True, {"keyword_only": keyword_only, "items": items},
        metadata={"delivered_memory_ids": _delivered_ids(items)},
    )


async def read(access: Access, ref: str, *, include_history: bool = False) -> ToolExecutionResult:
    kind, value = split_ref(ref)
    if kind == "knowledge":
        raise ValueError("knowledge ref requires knowledge_read")
    await access.check()
    if include_history:
        return await _read_history(access, ref, kind, value)
    rows = await access.records((ref,))
    item, = memory_items(rows)
    return ToolExecutionResult(
        True, item, metadata={"delivered_memory_ids": _delivered_ids([item])},
    )


async def read_knowledge(access: Access, ref: str) -> ToolExecutionResult:
    kind, value = split_ref(ref)
    if kind != "knowledge":
        raise ValueError("knowledge_read requires a knowledge ref")
    await access.check()
    rows = await access.records((ref,))
    item, = memory_items(rows)
    await access.check()
    content = await access.client.knowledge_content(value)
    item["content"], item["truncated"] = preview_json_value(
        content, max_tokens=_KNOWLEDGE_CONTENT_TOKENS, omission_marker="document excerpt",
    )
    return ToolExecutionResult(
        True, item, metadata={"delivered_memory_ids": _delivered_ids([item])},
    )


async def _read_history(access: Access, ref: str, kind: str, value: str) -> ToolExecutionResult:
    await access.check()
    data = await access.client.search_evolution(value)
    rows = [row for row in data["nodes"] if isinstance(row, dict)]
    items = memory_items(rows)
    refs = _refs_by_id(items, ref)
    for row in rows:
        memory = row.get("memory")
        if isinstance(memory, dict) and isinstance(memory.get("id"), str) and isinstance(memory.get("kind"), str):
            refs.setdefault(memory["id"], f"{memory['kind']}:{memory['id']}")
    output = {"root_ref": ref, "truncated": bool(data.get("truncated")), "items": items}
    links = _graph_links(data["edges"], refs)
    if links:
        output["links"] = links
    return ToolExecutionResult(
        True, output, metadata={"delivered_memory_ids": _active_delivered_ids(rows, items)},
    )


def _active_delivered_ids(rows: list[dict], items: list[dict]) -> list[str]:
    # The backend rejects usage feedback for archived or deleted records.
    active = {
        memory["id"] for row in rows
        if isinstance((memory := row.get("memory")), dict)
        and isinstance(memory.get("id"), str)
        and memory.get("status", "active") == "active"
    }
    return [value for value in _delivered_ids(items) if value in active]


def _refs_by_id(items: list[dict], anchor_ref: str | None = None) -> dict[str, str]:
    refs: dict[str, str] = {}
    if anchor_ref is not None:
        value = memory_ref_id(anchor_ref)
        if value is not None:
            refs[value] = anchor_ref
    for item in items:
        ref = item.get("ref")
        value = memory_ref_id(ref)
        if value is not None and isinstance(ref, str):
            refs.setdefault(value, ref)
    return refs


def _graph_links(edges: object, refs: dict[str, str]) -> list[dict]:
    if not isinstance(edges, list):
        return []
    links: list[dict] = []
    for edge in edges:
        if not isinstance(edge, dict):
            continue
        out: dict = {}
        for end in ("from", "to"):
            kind = edge.get(f"{end}_kind")
            raw = edge.get(f"{end}_ref")
            if isinstance(raw, str):
                if kind == "memory" or kind is None:
                    out[end] = refs.get(raw, raw)
                elif isinstance(kind, str):
                    out[end] = f"{kind}:{raw}"
        for key in ("category", "description"):
            value = edge.get(key)
            if isinstance(value, str) and value:
                out[key] = value
        if out.get("from") is not None or out.get("to") is not None:
            links.append(out)
    return links


async def neighbors(access: Access, args: RelationRead) -> ToolExecutionResult:
    kind, value = split_ref(args.ref)
    await access.check()
    data = await access.client.search_links(value)
    rows = [
        row for row in data["neighbors"]
        if isinstance(row, dict) and row.get("kind") == "memory"
    ]
    items = memory_items(rows)
    refs = _refs_by_id(items, f"{kind}:{value}")
    for row in rows:
        memory = row.get("memory")
        if isinstance(memory, dict) and isinstance(memory.get("id"), str) and isinstance(memory.get("kind"), str):
            refs.setdefault(memory["id"], f"{memory['kind']}:{memory['id']}")
    output = {
        "anchor_ref": f"{kind}:{value}",
        "truncated": bool(data.get("truncated")),
        "items": items,
    }
    links = _graph_links(data["edges"], refs)
    if links:
        output["links"] = links
    return ToolExecutionResult(
        True, output, metadata={"delivered_memory_ids": _active_delivered_ids(rows, items)},
    )


@dataclass(frozen=True)
class Source:
    source: str
    ref: str

    def fields(self) -> dict:
        return {
            "source": self.source, "importance": 0.5,
            "source_trust": 1.0 if self.source == "user_stated" else 0.8,
        }


def _contains_quote(value: object, quote: str) -> bool:
    if isinstance(value, str):
        return quote in value
    if isinstance(value, dict):
        return any(_contains_quote(item, quote) for item in value.values())
    if isinstance(value, list):
        return any(_contains_quote(item, quote) for item in value)
    return False


def verify_source(
    task_id: str, args: Evidence, inputs: list[tuple[str, str]], messages: tuple[Message, ...],
) -> Source:
    # The rendered user message also contains plugin data. Only raw inputs count as user speech.
    for event_id, text in reversed(inputs):
        if args.evidence in text:
            return Source("user_stated", f"agent:{task_id}:input:{event_id}")
    if not isinstance(args, Archive):
        for message in reversed(messages):
            if message.role != "tool" or not message.tool_call_id or not message.content:
                continue
            part = message.content[0]
            if isinstance(part, TextPart):
                result = json.loads(part.text)
                if (isinstance(result, dict) and result.get("success") is True
                        and _contains_quote(result.get("output"), args.evidence)):
                    return Source("observed", f"agent:{task_id}:tool:{message.tool_call_id}")
    raise MemoryDenied("evidence_unverified")


async def remember(access: Access, args: Remember, source: Source) -> dict:
    await access.check()
    keys = {record.key: record.kind for record in args.records}
    if len(keys) != len(args.records):
        raise ValueError("Repeated record key")
    refs = tuple(dict.fromkeys(
        ref for edge in args.links for ref in (edge.start, edge.end) if ":" in ref
    ))
    existing = dict(zip(refs, await access.records(refs))) if refs else {}

    def endpoint(ref: str) -> dict:
        if ref in keys:
            return {"ref": ref}
        return {"memory_id": split_ref(ref)[1]}

    body: dict = {"source_ref": source.ref, "links": []}
    for record in args.records:
        fields = record.model_dump(exclude={"key", "kind"}, exclude_none=True)
        if record.kind in ("entity", "attribute"):
            fields.update(node_type=record.kind, tier="long" if record.kind == "entity" else "mid")
        body.setdefault(_GROUP[record.kind], []).append({"ref": record.key, **fields, **source.fields()})
    for edge in args.links:
        if edge.start == edge.end or (edge.start not in keys and edge.end not in keys):
            raise ValueError("Each link must involve a new record")
        if edge.category == "evolution":
            if edge.start in keys or edge.end not in keys:
                raise ValueError("Evolution must point from an existing record to a new one")
            new_kind = keys[edge.end]
            if split_ref(edge.start)[0] != ("entity" if new_kind == "attribute" else new_kind):
                raise ValueError("Mismatched evolution types")
            if source.source == "observed" and existing[edge.start]["memory"].get("source") != "observed":
                raise MemoryDenied("An observation cannot supersede a user statement. Save a separate event.")
        body["links"].append({
            "from": endpoint(edge.start), "to": endpoint(edge.end), "category": edge.category,
            "description": edge.description, "source": source.source,
        })
    body["channel_id"] = str(await access.check())
    return await access.client.write("POST", "records", body)


async def relation(access: Access, args: Relation, source: Source) -> dict:
    await access.check()
    endpoints = {
        "from_kind": "memory", "from_ref": split_ref(args.start)[1],
        "to_kind": "memory", "to_ref": split_ref(args.end)[1], "category": args.category,
    }
    fields = {"description": args.description, "source": source.source, "source_ref": source.ref}
    if args.link_ref:
        link_id = split_ref(args.link_ref, link=True)[1]
        rows = await access.records((args.start, args.end))
        links = rows[0].get("links") if isinstance(rows[0], dict) else None
        expected = {**endpoints, "id": link_id, "status": "active"}
        if not any(isinstance(edge, dict) and expected.items() <= edge.items() for edge in links or []):
            raise MemoryDenied("link_mismatch")
        await access.check()
        return await access.client.write("PATCH", f"links/{link_id}", fields)
    await access.check()
    return await access.client.write("POST", "links", {**endpoints, **fields})


async def archive(access: Access, args: Archive) -> dict:
    kind, value = split_ref(args.ref)
    if kind not in ("event", "rule", "entity"):
        raise ValueError("Unsupported archive target")
    await access.check()
    row, = await access.records((args.ref,), archived=True)
    status = "archived" if args.action == "archive" else "active"
    if row["memory"]["status"] == status:
        return {"code": 0, "data": {"memory": row["memory"]}, "unchanged": True}
    await access.check()
    return await access.client.write("PATCH", f"{_GROUP[kind]}/{value}", {"status": status})


def _document(root: Path, ref: str) -> bytes:
    path = Path(ref)
    if path.anchor or ".." in path.parts or ":" in ref:
        raise ValueError("Invalid workspace reference")
    target = root / path
    if target.resolve(strict=True) != target or target.suffix.lower() not in {".txt", ".md", ".markdown"}:
        raise MemoryDenied("file_unavailable")
    expected = target.stat()
    if not stat.S_ISREG(expected.st_mode) or expected.st_size > _MAX_FILE_BYTES:
        raise MemoryDenied("file_unavailable")
    with target.open("rb") as stream:
        if not os.path.samestat(expected, os.fstat(stream.fileno())) or target.resolve(strict=True) != target:
            raise MemoryDenied("file_unavailable")
        content = stream.read(_MAX_FILE_BYTES + 1)
    if len(content) > _MAX_FILE_BYTES:
        raise MemoryDenied("file_unavailable")
    return content


async def upload(access: Access, args: KnowledgeRecord, source: Source) -> dict:
    await access.check()
    content = await asyncio.to_thread(_document, access.identity.workspace_path, args.file_ref)
    metadata = {
        "channel_id": str(await access.check()), "source_ref": source.ref,
        "items": [{"ref": "doc", "file_field": "file", "title": args.title,
                   "description": args.description, "tags": args.tags, **source.fields()}],
    }
    return await access.client.write("POST", "records/knowledge", metadata,
                                     files={"file": (Path(args.file_ref).name, content, "text/plain")})


def _refs(data: dict) -> dict[str, str]:
    refs = {}
    for key, kind in (("events", "event"), ("rules", "rule"), ("entities", "entity"), ("items", "knowledge")):
        for item in data.get(key) or []:
            refs[item["ref"]] = f"{kind}:{UUID(item['memory_id'])}"
    for edge in data.get("links") or []:
        refs[f"link:{edge['index']}"] = f"link:{UUID(edge['id'])}"
    if "link" in data:
        refs["link"] = f"link:{UUID(data['link']['id'])}"
    if "memory" in data:
        memory = data["memory"]
        refs["memory"] = f"{memory['kind']}:{UUID(memory['id'])}"
    return refs


def receipt(envelope: dict) -> ToolExecutionResult:
    code = envelope.get("code")
    data = envelope.get("data")
    if type(code) is int and code == 0 and isinstance(data, dict):
        try:
            refs = _refs(data)
        except (KeyError, ValueError, TypeError, AttributeError):
            refs = {}
        if refs:
            if envelope.get("unchanged"):
                return ToolExecutionResult(True, {"unchanged": True, "refs": refs})
            return ToolExecutionResult(True, {"pg_outcome": "committed", "graph_outcome": "synced", "refs": refs})

    error = envelope.get("error")
    error = error if isinstance(error, dict) else {}
    pg = error.get("pg_outcome", error.get("outcome"))
    if pg not in ("committed", "partial", "rolled_back", "not_applied"):
        pg = "not_applied" if isinstance(code, int) and 100000 <= code < 300000 else "unknown"
    graph = error.get("graph_outcome")
    if graph not in ("synced", "not_applied", "unknown"):
        graph = "not_applied" if pg in ("rolled_back", "not_applied") else "unknown"
    output = {
        "code": code, "pg_outcome": pg, "graph_outcome": graph,
        **{key: error[key] for key in ("stage", "outcome", "ids", "memory_ids", "link_ids") if key in error},
    }
    if isinstance(error.get("issues"), list):
        output["issues"] = [
            {key: issue[key] for key in ("object_type", "index", "path") if key in issue}
            for issue in error["issues"][:5] if isinstance(issue, dict)
        ]
    return ToolExecutionResult(False, output, error="Report both outcomes. Stop this write attempt. Do not retry.")
