"""Model-visible memory tool arguments. The application supplies scope and provenance."""

from typing import Annotated, Literal

from pydantic import BaseModel, ConfigDict, Field, StringConstraints


Text = Annotated[str, StringConstraints(min_length=1, pattern=r"\S")]
Kind = Literal["rule", "event", "entity", "knowledge"]


class Arguments(BaseModel):
    model_config = ConfigDict(extra="forbid", strict=True)


class Recall(Arguments):
    query: Text
    kinds: list[Kind] | None = Field(default=None, min_length=1, max_length=4)
    top_k: int = Field(default=20, ge=1, le=100)


class Read(Arguments):
    ref: Text = Field(description="Copy kind:UUID from the result, unchanged.")
