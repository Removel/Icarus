"""Service Manage HTTP contract. The application owns the shared HTTP client."""

from typing import Any

import httpx
from pydantic import BaseModel, Field, StrictBool

from icarus.core.tools import ToolExecutionResult


class Capability(BaseModel):
    name: str = Field(min_length=1)
    description: str
    parameters: dict[str, Any] | StrictBool


class ServiceTools(BaseModel):
    service_id: str = Field(min_length=1)
    service_name: str = Field(min_length=1)
    capabilities: list[Capability]


class _Catalog(BaseModel):
    items: list[ServiceTools]


class _Result(BaseModel):
    success: StrictBool
    output: Any
    error: str | None = None


class ServiceError(Exception):
    def __init__(self, code: int):
        super().__init__(code)
        self.code = code


class RemoteToolClient:
    def __init__(self, http: httpx.AsyncClient, services_url: str, service_key: str):
        self._http = http
        self._url = services_url.rstrip("/") + "/tools"
        self._headers = {"Authorization": f"Bearer {service_key}"}

    async def _request(self, method: str, url: str, **kwargs) -> dict:
        # The plugin applies the total tool deadline. Never forward credentials on redirects.
        response = await self._http.request(method, url, headers=self._headers, timeout=None,
                                            follow_redirects=False, **kwargs)
        response.raise_for_status()
        envelope = response.json()
        if not isinstance(envelope, dict) or type(envelope.get("code")) is not int:
            raise ValueError("Invalid Service Manage response")
        if envelope["code"] != 0:
            raise ServiceError(envelope["code"])
        data = envelope.get("data")
        if not isinstance(data, dict):
            raise ValueError("Missing Service Manage result")
        return data

    async def list_tools(self) -> list[ServiceTools]:
        return _Catalog.model_validate(await self._request("GET", self._url)).items

    async def call_tool(self, call_id: str, service_id: str, name: str, arguments: dict) -> ToolExecutionResult:
        data = await self._request("POST", self._url + "/call", json={
            "id": call_id, "service_id": service_id, "tool_name": name, "arguments": arguments,
        })
        result = _Result.model_validate(data)
        return ToolExecutionResult(result.success, output=result.output, error=result.error or None)
