import json
from collections.abc import AsyncIterator, Iterator
from pathlib import Path
from typing import Any, Callable

from anthropic import Anthropic, AsyncAnthropic

from agent_app.model_provider.image_payload import (
    OUTBOUND_IMAGE_BUDGET_BYTES,
    OUTBOUND_IMAGE_HARD_LIMIT,
    OUTBOUND_IMAGE_LIMIT,
    ImageEncoder,
    prepare_outbound_images,
    shared_image_encoder,
)
from agent_app.model_provider.provider_files import (
    ensure_file_id,
    shared_file_registry,
)
from icarus.core.llm import BaseLLM, InvalidToolCallArgumentsError
from icarus.core.models.messages import (
    FinishReason,
    ImagePart,
    ContentPart,
    LLMResponse,
    LLMStreamChunk,
    Message,
    TextPart,
    ToolCall,
    ToolDefinition,
    UnknownBlock,
    Usage,
)


class AnthropicLLM(BaseLLM):
    """使用 Anthropic Messages 协议完成单次 LLM 调用。"""

    def __init__(
        self,
        model_name: str,
        api_key: str,
        max_tokens: int,
        base_url: str | None = None,
        temperature: float | None = None,
        thinking_budget: int = 1024,
        image_resolver: Callable[[ImagePart], Path] | None = None,
        supports_vision: bool = True,
        image_demoter: Callable[[ImagePart], ImagePart | None] | None = None,
        image_warm_turns: int | None = None,
        use_file_ids: bool = False,
    ) -> None:
        self.model_name = model_name
        self.max_tokens = max_tokens
        self.temperature = temperature
        self.thinking_budget = thinking_budget
        self.supports_vision = supports_vision
        self._image_resolver = image_resolver
        self._image_demoter = image_demoter
        self._image_warm_turns = image_warm_turns
        self._use_file_ids = use_file_ids
        # file_id 属于 provider 侧状态，按 endpoint 分区，避免串号。
        self._provider_key = f"anthropic:{base_url or 'default'}"
        self._file_registry = shared_file_registry()
        self._image_encoder: ImageEncoder = shared_image_encoder()
        self._client = Anthropic(api_key=api_key, base_url=base_url)
        self._async_client = AsyncAnthropic(api_key=api_key, base_url=base_url)

    def invoke(
        self,
        messages: list[Message],
        tools: list[ToolDefinition] | None = None,
    ) -> LLMResponse:
        response = self._client.messages.create(
            **self._request_params(messages, tools),
        )
        return self._convert_response(response)

    async def ainvoke(
        self,
        messages: list[Message],
        tools: list[ToolDefinition] | None = None,
    ) -> LLMResponse:
        response = await self._async_client.messages.create(
            **self._request_params(messages, tools),
        )
        return self._convert_response(response)

    def stream(
        self,
        messages: list[Message],
        tools: list[ToolDefinition] | None = None,
    ) -> Iterator[LLMStreamChunk]:
        stream = self._client.messages.create(
            **self._request_params(messages, tools),
            stream=True,
        )
        tool_calls: dict[int, dict[str, str]] = {}
        input_tokens = 0

        for event in stream:
            if event.type == "message_start":
                input_tokens = event.message.usage.input_tokens
                continue

            if event.type == "content_block_start":
                block = event.content_block
                if block.type == "text" and block.text:
                    yield LLMStreamChunk(text_delta=block.text)
                elif block.type == "thinking" and block.thinking:
                    yield LLMStreamChunk(reasoning_delta=block.thinking)
                elif block.type == "tool_use":
                    tool_calls[event.index] = {
                        "id": block.id,
                        "name": block.name,
                        "arguments": (
                            json.dumps(block.input, ensure_ascii=False)
                            if block.input
                            else ""
                        ),
                    }
                continue

            if event.type == "content_block_delta":
                delta = event.delta
                if delta.type == "text_delta":
                    yield LLMStreamChunk(text_delta=delta.text)
                elif delta.type == "thinking_delta":
                    yield LLMStreamChunk(reasoning_delta=delta.thinking)
                elif delta.type == "input_json_delta":
                    tool_calls[event.index]["arguments"] += delta.partial_json
                continue

            if event.type == "content_block_stop":
                state = tool_calls.pop(event.index, None)
                if state is not None:
                    yield LLMStreamChunk(
                        tool_calls=[
                            self._complete_tool_call(
                                state, finish_reason=None
                            )
                        ],
                    )
                continue

            if event.type == "message_delta":
                yield LLMStreamChunk(
                    usage=Usage(
                        input_tokens=input_tokens,
                        output_tokens=event.usage.output_tokens,
                    ),
                    finish_reason=self._convert_finish_reason(
                        event.delta.stop_reason,
                    ),
                )

    async def astream(
        self,
        messages: list[Message],
        tools: list[ToolDefinition] | None = None,
    ) -> AsyncIterator[LLMStreamChunk]:
        stream = await self._async_client.messages.create(
            **self._request_params(messages, tools),
            stream=True,
        )
        tool_calls: dict[int, dict[str, str]] = {}
        input_tokens = 0

        async for event in stream:
            if event.type == "message_start":
                input_tokens = event.message.usage.input_tokens
                continue

            if event.type == "content_block_start":
                block = event.content_block
                if block.type == "text" and block.text:
                    yield LLMStreamChunk(text_delta=block.text)
                elif block.type == "thinking" and block.thinking:
                    yield LLMStreamChunk(reasoning_delta=block.thinking)
                elif block.type == "tool_use":
                    tool_calls[event.index] = {
                        "id": block.id,
                        "name": block.name,
                        "arguments": (
                            json.dumps(block.input, ensure_ascii=False)
                            if block.input
                            else ""
                        ),
                    }
                continue

            if event.type == "content_block_delta":
                delta = event.delta
                if delta.type == "text_delta":
                    yield LLMStreamChunk(text_delta=delta.text)
                elif delta.type == "thinking_delta":
                    yield LLMStreamChunk(reasoning_delta=delta.thinking)
                elif delta.type == "input_json_delta":
                    tool_calls[event.index]["arguments"] += delta.partial_json
                continue

            if event.type == "content_block_stop":
                state = tool_calls.pop(event.index, None)
                if state is not None:
                    yield LLMStreamChunk(
                        tool_calls=[
                            self._complete_tool_call(
                                state, finish_reason=None
                            )
                        ],
                    )
                continue

            if event.type == "message_delta":
                yield LLMStreamChunk(
                    usage=Usage(
                        input_tokens=input_tokens,
                        output_tokens=event.usage.output_tokens,
                    ),
                    finish_reason=self._convert_finish_reason(
                        event.delta.stop_reason,
                    ),
                )

    def _request_params(
        self,
        messages: list[Message],
        tools: list[ToolDefinition] | None,
    ) -> dict[str, Any]:
        prepared = prepare_outbound_images(
            messages,
            supports_vision=self.supports_vision,
            encoder=self._image_encoder,
            resolver=self._image_resolver,
            image_limit=OUTBOUND_IMAGE_HARD_LIMIT,
            large_image_limit=OUTBOUND_IMAGE_LIMIT,
            budget_bytes=OUTBOUND_IMAGE_BUDGET_BYTES,
            demoter=getattr(self, "_image_demoter", None),
            warm_turns=getattr(self, "_image_warm_turns", None),
        )
        if getattr(self, "_use_file_ids", False):
            # 只上传真正会发出去的图片，已退役/降级的不会浪费上传额度。
            self._ensure_file_ids(prepared)
        system, converted_messages = self._convert_messages(prepared)
        params: dict[str, Any] = {
            "model": self.model_name,
            "max_tokens": self.max_tokens,
            "messages": converted_messages,
            "thinking": {
                "type": "enabled",
                "budget_tokens": self.thinking_budget,
            },
        }
        if getattr(self, "_use_file_ids", False):
            params["extra_headers"] = {"anthropic-beta": "files-api-2025-04-14"}
        if system:
            params["system"] = system
        if tools:
            params["tools"] = [
                {
                    "name": tool.name,
                    "description": tool.description,
                    "input_schema": tool.input_schema,
                }
                for tool in tools
            ]
        if self.temperature is not None:
            params["temperature"] = self.temperature
        return params

    def close(self) -> None:
        self._client.close()

    async def aclose(self) -> None:
        self._client.close()
        await self._async_client.close()

    def _convert_messages(
        self,
        messages: list[Message],
    ) -> tuple[str, list[dict[str, Any]]]:
        system_parts: list[str] = []
        converted_messages: list[dict[str, Any]] = []

        for message in messages:
            if message.role == "system":
                if message.tool_calls or message.tool_call_id:
                    raise ValueError("Anthropic system message cannot contain tool data")
                system_parts.append(self._text_content(message))
                continue

            converted = self._convert_message(message)
            if (
                converted_messages
                and converted_messages[-1]["role"] == converted["role"]
            ):
                converted_messages[-1]["content"].extend(converted["content"])
            else:
                converted_messages.append(converted)

        return "\n".join(system_parts), converted_messages

    def _convert_message(self, message: Message) -> dict[str, Any]:
        if message.role == "tool":
            if not message.tool_call_id:
                raise ValueError("Anthropic tool message requires tool_call_id")
            parts: list[dict[str, Any]] = []
            for part in message.content:
                if isinstance(part, TextPart):
                    parts.append({"type": "text", "text": part.text})
                elif isinstance(part, ImagePart):
                    parts.append(self._convert_image(part))
            tool_content: str | list[dict[str, Any]]
            if all(isinstance(part, TextPart) for part in message.content):
                tool_content = "".join(
                    part.text
                    for part in message.content
                    if isinstance(part, TextPart)
                )
            else:
                tool_content = parts
            return {
                "role": "user",
                "content": [
                    {
                        "type": "tool_result",
                        "tool_use_id": message.tool_call_id,
                        "content": tool_content,
                    }
                ],
            }

        content = self._convert_content(message)
        if message.role == "assistant":
            content.extend(
                {
                    "type": "tool_use",
                    "id": tool_call.id,
                    "name": tool_call.name,
                    "input": tool_call.arguments,
                }
                for tool_call in message.tool_calls
            )
        return {"role": message.role, "content": content}

    def _convert_content(self, message: Message) -> list[dict[str, Any]]:
        content: list[dict[str, Any]] = []
        for part in message.content:
            if isinstance(part, TextPart):
                content.append({"type": "text", "text": part.text})
            elif isinstance(part, ImagePart):
                if message.role != "user":
                    raise ValueError(
                        f"Anthropic {message.role} message only supports text content",
                    )
                content.append(self._convert_image(part))
            # 未知块跳过，保持请求可发送。
        return content

    def _convert_image(self, image: ImagePart) -> dict[str, Any]:
        if image.source_type == "url":
            return {
                "type": "image",
                "source": {"type": "url", "url": image.source},
            }
        if getattr(self, "_use_file_ids", False) and self._image_resolver:
            try:
                file_id = self._file_registry.get(
                    self._image_resolver(image), self._provider_key
                )
            except OSError:
                file_id = None
            if file_id:
                return {
                    "type": "image",
                    "source": {"type": "file", "file_id": file_id},
                }
        encoded = self._image_encoder.encode(image, self._image_resolver)
        return {
            "type": "image",
            "source": {
                "type": "base64",
                "media_type": encoded.media_type,
                "data": encoded.data,
            },
        }

    def _ensure_file_ids(self, messages: list[Message]) -> None:
        """把历史里的 asset 图片上传一次，之后请求只带 file_id。"""

        if not getattr(self, "_use_file_ids", False) or self._image_resolver is None:
            return
        for message in messages:
            for part in message.content:
                if not isinstance(part, ImagePart) or part.source_type != "asset":
                    continue
                try:
                    ensure_file_id(
                        part,
                        registry=self._file_registry,
                        resolver=self._image_resolver,
                        provider=self._provider_key,
                        uploader=self._upload_file,
                    )
                except Exception:
                    # 上传失败（网络/额度/不支持）时回退 base64，不阻塞对话。
                    continue

    def _upload_file(self, data: bytes, media_type: str) -> str:
        extension = "png" if media_type.endswith("png") else "jpg"
        uploaded = self._client.beta.files.upload(
            file=(f"icarus.{extension}", data, media_type)
        )
        return str(uploaded.id)

    @staticmethod
    def _text_content(message: Message) -> str:
        texts: list[str] = []
        for part in message.content:
            if isinstance(part, UnknownBlock):
                continue
            if isinstance(part, ImagePart):
                raise ValueError(f"{message.role} message only supports text content")
            texts.append(part.text)
        return "".join(texts)

    def _convert_response(self, response: Any) -> LLMResponse:
        content: list[ContentPart] = []
        reasoning: list[str] = []
        tool_calls: list[ToolCall] = []

        for block in response.content:
            if block.type == "text":
                content.append(TextPart(block.text))
            elif block.type == "thinking":
                reasoning.append(block.thinking)
            elif block.type == "tool_use":
                if not isinstance(block.input, dict):
                    raise InvalidToolCallArgumentsError(
                        tool_name=block.name,
                        raw_arguments=json.dumps(
                            block.input, ensure_ascii=False, default=str
                        ),
                        finish_reason=self._convert_finish_reason(
                            response.stop_reason
                        ),
                        detail="arguments must decode to a JSON object",
                    )
                tool_calls.append(
                    ToolCall(
                        id=block.id,
                        name=block.name,
                        arguments=block.input,
                    )
                )

        return LLMResponse(
            message=Message(
                role="assistant",
                content=content,
                tool_calls=tool_calls,
            ),
            reasoning="".join(reasoning) or None,
            usage=Usage(
                input_tokens=response.usage.input_tokens,
                output_tokens=response.usage.output_tokens,
            ),
            finish_reason=self._convert_finish_reason(response.stop_reason),
        )

    @classmethod
    def _complete_tool_call(
        cls,
        state: dict[str, str],
        *,
        finish_reason: FinishReason | None,
    ) -> ToolCall:
        return ToolCall(
            id=state["id"],
            name=state["name"],
            arguments=cls._parse_arguments(
                state["arguments"],
                tool_name=state["name"],
                finish_reason=finish_reason,
            ),
        )

    @staticmethod
    def _parse_arguments(
        arguments: str,
        *,
        tool_name: str,
        finish_reason: FinishReason | None,
    ) -> dict[str, Any]:
        if not arguments:
            return {}
        try:
            parsed = json.loads(arguments)
        except json.JSONDecodeError as error:
            raise InvalidToolCallArgumentsError(
                tool_name=tool_name,
                raw_arguments=arguments,
                finish_reason=finish_reason,
                detail=str(error),
            ) from error
        if not isinstance(parsed, dict):
            raise InvalidToolCallArgumentsError(
                tool_name=tool_name,
                raw_arguments=arguments,
                finish_reason=finish_reason,
                detail="arguments must decode to a JSON object",
            )
        return parsed

    @staticmethod
    def _convert_finish_reason(reason: str | None) -> FinishReason | None:
        if reason is None:
            return None
        mapping: dict[str, FinishReason] = {
            "end_turn": "stop",
            "stop_sequence": "stop",
            "max_tokens": "length",
            "tool_use": "tool_call",
            "refusal": "content_filter",
        }
        return mapping.get(reason, "other")
