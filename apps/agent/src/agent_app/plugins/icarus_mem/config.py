"""Icarus-mem connection settings and automatic recall limits."""

from pydantic import BaseModel, ConfigDict, Field, HttpUrl, StrictInt, model_validator


class PluginConfig(BaseModel):
    model_config = ConfigDict(extra="forbid") # 非业务字段, 禁止未知字段
    endpoint: HttpUrl | None = None
    recall_timeout_seconds: float = Field(default=5, gt=0, allow_inf_nan=False)
    recall_context_tokens: StrictInt = Field(default=6000, gt=0)
    recall_item_tokens: StrictInt = Field(default=1200, gt=0)

    @model_validator(mode="after")
    def validate_limits(self) -> "PluginConfig":
        if self.recall_item_tokens > self.recall_context_tokens:
            raise ValueError("recall_item_tokens cannot exceed recall_context_tokens")
        return self
