"""Icarus-mem connection settings and automatic recall limits."""

from pydantic import BaseModel, ConfigDict, Field, HttpUrl


class PluginConfig(BaseModel):
    model_config = ConfigDict(extra="forbid") # 非业务字段, 禁止未知字段
    endpoint: HttpUrl | None = None
    recall_timeout_seconds: float = Field(default=5, gt=0, allow_inf_nan=False)
