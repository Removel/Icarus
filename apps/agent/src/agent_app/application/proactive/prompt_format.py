"""Format event data for the current User Prompt."""

import re
from collections.abc import Sequence
from xml.sax.saxutils import escape

from .models import InboxMessage, IncomingEvent, MemorySnippet


_ATTRIBUTE_KEY = re.compile(r"[A-Za-z0-9_.-]+")
_CHANNEL_TAG = re.compile(r"</?channel", re.IGNORECASE)
_ATTRIBUTE_ENTITIES = {'"': "&quot;"}


def _wrap(attributes: dict[str, str], content: str) -> str:
    encoded = " ".join(
        f'{key}="{escape(value, _ATTRIBUTE_ENTITIES)}"' for key, value in attributes.items()
    )
    body = _CHANNEL_TAG.sub(lambda match: "&lt;" + match[0][1:], content)
    return f"<channel {encoded}>\n{body}\n</channel>"


def wrap_event(event: IncomingEvent) -> str:
    attributes = {"source": event.source, "event_id": event.event_id, "sender": event.sender}
    if event.channel_id is not None:
        attributes["channel_id"] = event.channel_id
    if event.user_id is not None:
        attributes["user_id"] = event.user_id
    attributes.update(
        (f"meta.{key}", value)
        for key, value in event.metadata.items()
        if _ATTRIBUTE_KEY.fullmatch(key)
    )
    return _wrap(attributes, event.content)


def compose_event_prompt(
    event: IncomingEvent,
    *,
    memory_snippets: Sequence[MemorySnippet] = (),
    inbox_messages: Sequence[InboxMessage] = (),
    approval_note: str | None = None,
) -> str:
    sections: list[str] = []
    if memory_snippets:
        sections.extend(
            _wrap({"source": "channel_memory", "memory_id": snippet.memory_id}, snippet.content)
            for snippet in memory_snippets
        )
    sections.extend(
        _wrap({"source": "session_inbox", "sender": message.from_session_id}, message.content)
        for message in inbox_messages
    )
    if approval_note is not None:
        sections.append(_wrap({"source": "approval_note"}, approval_note))
    sections.append(wrap_event(event))
    return "\n\n".join(sections)
