"""Session-local routing references; the backend remains the source of live capabilities."""

from itertools import groupby
from operator import itemgetter
from secrets import token_hex
from typing import Any

from .client import ServiceTools


class ToolCatalog:
    def __init__(self) -> None:
        self.routes: dict[str, tuple[str, str]] = {}

    def refresh(self, services: list[ServiceTools], service: str | None) -> list[dict[str, Any]]:
        # Preserve references across pagination, but never redirect one to a replacement service.
        previous = {target: ref for ref, target in self.routes.items()}
        current = {}
        tools = []
        for group in services:
            for capability in group.capabilities:
                target = (group.service_id, capability.name)
                ref = previous.get(target) or "rt_" + token_hex(8)
                current[ref] = target
                if service is None or service == group.service_name:
                    tools.append({"service_name": group.service_name, "tool_ref": ref, **capability.model_dump()})
        self.routes = current
        return sorted(tools, key=itemgetter("service_name", "name"))


def list_page(tools: list[dict], page: int, page_size: int) -> dict:
    start = (page - 1) * page_size
    services = []
    for name, group in groupby(tools[start:start + page_size], key=itemgetter("service_name")):
        summaries = [{k: item[k] for k in ("tool_ref", "name", "description")} for item in group]
        services.append({"service_name": name, "tools": summaries})
    return {"services": services, "total": len(tools), "page": page, "page_size": page_size,
            "has_more": start + page_size < len(tools)}


def search(tools: list[dict], query: str, limit: int) -> dict:
    terms = query.casefold().split()

    def score(tool: dict) -> int:
        name = tool["name"].casefold()
        text = (tool["service_name"] + " " + tool["description"]).casefold()
        return sum(4 if term == name else 2 if term in name else 1 if term in text else 0 for term in terms)

    matches = [(score(tool), tool) for tool in tools]
    matches.sort(key=itemgetter(0), reverse=True)
    return {"tools": [tool for rank, tool in matches[:limit] if rank]}
