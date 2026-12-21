"""Remote service address and credentials are supplied by the application, not plugin settings."""

from pydantic import BaseModel, ConfigDict, Field


class PluginConfig(BaseModel):
    model_config = ConfigDict(extra="forbid")

    # Allow for the backend's 30s forwarding deadline within the runtime's sync bridge.
    timeout_seconds: float = Field(default=32, gt=0, lt=35, allow_inf_nan=False)
