"""Model-visible memory tool arguments. The application supplies scope and provenance."""

from typing import Annotated, Any, Literal

from pydantic import BaseModel, ConfigDict, Field, StringConstraints


Text = Annotated[str, StringConstraints(min_length=1, pattern=r"\S")]
Key = Annotated[str, StringConstraints(pattern=r"^[A-Za-z0-9_-]{1,64}$")]
Kind = Literal["rule", "event", "entity", "knowledge"]


class Arguments(BaseModel):
    model_config = ConfigDict(extra="forbid", strict=True)


class Recall(Arguments):
    query: Text
    kinds: list[Kind] | None = Field(default=None, min_length=1, max_length=4)
    top_k: int = Field(default=20, ge=1, le=100)


class Read(Arguments):
    ref: Text = Field(description="Copy kind:UUID from the result unchanged.")
    include_history: bool = Field(
        default=False,
        description="Include evolution history; default false.",
    )


class KnowledgeRead(Arguments):
    ref: Text = Field(description="Copy kind:UUID from the result unchanged.")


class RelationRead(Arguments):
    ref: Text = Field(description="Copy kind:UUID from the result unchanged.")


class Evidence(Arguments):
    evidence: Text = Field(description="Exact quote from this task's input or a successful tool output.")


class Rule(Arguments):
    key: Key
    kind: Literal["rule"]
    content: Text
    condition: Text | None = None


class Event(Arguments):
    key: Key
    kind: Literal["event"]
    content: Text
    time_text: Text | None = None
    time_range: Text | None = None


class Entity(Arguments):
    key: Key
    kind: Literal["entity"]
    name: Text
    entity_type: Text


class Attribute(Arguments):
    key: Key
    kind: Literal["attribute"]
    attr_key: Text
    attr_value: Any


class Link(Arguments):
    start: Text
    end: Text
    category: Literal["related", "identity", "attribute", "evolution"]
    description: Text


class Remember(Evidence):
    records: list[Rule | Event | Entity | Attribute] = Field(min_length=1, max_length=100)
    links: list[Link] = Field(default_factory=list, max_length=100)


class Archive(Evidence):
    ref: Text
    action: Literal["archive", "restore"]


class KnowledgeRecord(Evidence):
    file_ref: Text = Field(description="Workspace-relative Markdown or text file.")
    title: Text
    description: Text
    tags: list[Text] = Field(default_factory=list)


class Relation(Evidence):
    start: Text
    end: Text
    category: Literal["related", "identity", "attribute"]
    description: Text
    link_ref: Text | None = Field(default=None, description="Existing link:UUID to edit.")
