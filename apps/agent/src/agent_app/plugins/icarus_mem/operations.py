"""Search and read records for the session's memory tools."""

from icarus.core.tools import ToolExecutionResult
from icarus.core.tools.result_budget import preview_json_value

from .access import Access, split_ref
from .arguments import Recall
from .client import QueryEmbeddingError
from .context import memory_items


# Leave room in the tool result for the document metadata and its reference.
_KNOWLEDGE_CONTENT_TOKENS = 12_000


async def search(access: Access, args: Recall) -> ToolExecutionResult:
    channel = await access.check()
    keyword_only = False
    try:
        rows = await access.client.search(channel, args.query, top_k=args.top_k, kinds=args.kinds)
    except QueryEmbeddingError:
        channel = await access.check()
        rows = await access.client.search(channel, args.query, mode="keyword", top_k=args.top_k, kinds=args.kinds)
        keyword_only = True
    return ToolExecutionResult(True, {"keyword_only": keyword_only, "items": memory_items(rows)})


async def read(access: Access, ref: str) -> ToolExecutionResult:
    kind, value = split_ref(ref)
    rows = await access.records((ref,))
    item, = memory_items(rows)
    if kind == "knowledge":
        await access.check()
        content = await access.client.knowledge_content(value)
        item["content"], item["truncated"] = preview_json_value(
            content, max_tokens=_KNOWLEDGE_CONTENT_TOKENS, omission_marker="document excerpt",
        )
    return ToolExecutionResult(True, item)
