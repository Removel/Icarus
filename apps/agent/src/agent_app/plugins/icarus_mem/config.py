"""User configuration for the Icarus-mem service connection."""

from pydantic import BaseModel, ConfigDict, HttpUrl


class PluginConfig(BaseModel):
    model_config = ConfigDict(extra="forbid")
    endpoint: HttpUrl | None = None
