"""One Session-scoped Agent execution environment."""

from __future__ import annotations

import asyncio
from collections.abc import Awaitable, Callable
import logging

from icarus.core.hooks import HookDispatcher, HookRegistry
from icarus.runtime import (
    PluginManager,
    PluginRuntimeHost,
)
from icarus.runtime.session import SessionHost
from icarus.core.run_control import TaskChannelRegistry
from icarus.runtime.assets import PersistenceRuntime
from icarus.core.identity import SessionIdentity
from icarus.core.tools import ToolRegistry
from icarus.core.tools.tool_execute import ToolExecuteTool
from icarus.core.tools.tool_search import ToolSearchTool
from icarus.core.tools.tool_surface import RESIDENT_TOOLS, ToolSurfaceCatalog
from agent_app.config import ConfigModel
from agent_app.contracts.memory import MemoryBindingResolver
from agent_app.application.services.memory_turns import MemoryTurns
from icarus.core.models.messages import Message
from icarus.core.runtime_update import RuntimeUpdate


UpdatePublisher = Callable[[RuntimeUpdate], Awaitable[None]]


from agent_app.contracts.prompt import PromptContributor, PromptError, ToolGuidanceContributor
from agent_app.plugins.prompt.base_prompt import DEFAULT_SYSTEM_PROMPT
from agent_app.plugins.prompt.composer import prompt_context_block
from icarus.core.tools.result_budget import conservative_token_count


# 通用的"不加载"插件排斥, 这里目前是为了排除旧的记忆插件, 新插件使用icarus-mem
_EXCLUDED_BUILTIN_PLUGINS = frozenset({"memory", "knowledge", "relationship"})


class SessionRuntime(SessionHost):
    """Manage one fixed Session through a manifest-driven Runtime Host."""

    def __init__(
        self,
        identity: SessionIdentity,
        *,
        config: ConfigModel,
        publish_update: UpdatePublisher,
        system_prompt: str = DEFAULT_SYSTEM_PROMPT,
        tools: list[str] | None = None,
        initial_messages: list[Message] | None = None,
        instructions: str | None = None,
        memory_binding_resolver: MemoryBindingResolver | None = None,
        memory_client=None,
        logger: logging.Logger | None = None,
    ) -> None:
        self.identity = identity
        self.workspace_path = identity.workspace_path
        self.config = config
        self.logger = logger or logging.getLogger("icarus.agent.session")
        if config.icarus_data_dir is None:
            raise RuntimeError("ICARUS_DATA_DIR is required")

        self.hook_registry = HookRegistry()
        self.persistence = PersistenceRuntime(
            data_dir=config.icarus_data_dir,
            workspace_path=identity.workspace_path,
        )
        self.task_channels = TaskChannelRegistry(max_steps=config.agent.max_steps)
        self.memory_turns = MemoryTurns(
            task_channels=self.task_channels,
            logger=self.logger.getChild("memory"),
        )
        self.tool_registry = ToolRegistry()
        self.tool_search = ToolSearchTool()
        self.tool_execute = ToolExecuteTool()
        self.tool_registry.register_many([self.tool_search, self.tool_execute])
        self.plugin_manager = PluginManager(
            hook_dispatcher=HookDispatcher(self.hook_registry),
        )
        required = (frozenset(config.runtime.required_plugin_ids) | {"icarus-mem"}) - _EXCLUDED_BUILTIN_PLUGINS
        self.runtime_host = PluginRuntimeHost(
            identity.workspace_path,
            identity.session_id,
            plugin_dirs=tuple(config.runtime.plugin_dirs),
            builtin_package="agent_app.plugins",
            excluded_builtin_plugin_ids=_EXCLUDED_BUILTIN_PLUGINS,
            required_plugin_ids=required,
            plugin_configs=self._with_facilities({
                **config.runtime.plugin_config,
                "prompt": {
                    **config.runtime.plugin_config.get("prompt", {}),
                    "instructions": instructions,
                    "base_prompt": system_prompt,
                },
                "persistence": {
                    **config.runtime.plugin_config.get("persistence", {}),
                    "data_dir": config.icarus_data_dir,
                    "runtime": self.persistence,
                    "hook_registry": self.hook_registry,
                    "runtime_logger": self.logger,
                },
                "skill": {
                    **config.runtime.plugin_config.get("skill", {}),
                    "config_model": config,
                    "hook_registry": self.hook_registry,
                },
                "agent": {
                    **config.runtime.plugin_config.get("agent", {}),
                    "config_model": config,
                    "tool_registry": self.tool_registry,
                    "task_channels": self.task_channels,
                    "hook_registry": self.hook_registry,
                    "turn_observer": self.memory_turns,
                    "request_observer": self.memory_turns.observe_request,
                },
                "user-input": {
                    **config.runtime.plugin_config.get("user-input", {}),
                    "task_channels": self.task_channels,
                },
                "builtin-tools": {
                    **config.runtime.plugin_config.get("builtin-tools", {}),
                    "max_output_bytes": (
                        config.agent.tool_execution.max_result_file_bytes
                    ),
                    "default_read_lines": (
                        config.agent.tool_execution.default_read_lines
                    ),
                    "max_read_lines": (
                        config.agent.tool_execution.max_read_lines
                    ),
                },
                "blackboard": {
                    **config.runtime.plugin_config.get("blackboard", {}),
                    "model_role": config.model_roles.agent,
                    "tools": tools,
                    "initial_messages": list(initial_messages or []),
                    "config_model": config,
                    "hook_registry": self.hook_registry,
                },
                "runtime-update": {
                    **config.runtime.plugin_config.get("runtime-update", {}),
                    "publish_update": publish_update,
                },
                "mcp": {
                    **config.runtime.plugin_config.get("mcp", {}),
                    "servers": config.mcp_servers,
                    "default_page_size": (
                        config.agent.tool_execution.default_page_size
                    ),
                    "max_page_size": (
                        config.agent.tool_execution.max_page_size
                    ),
                },
                "memory": {
                    **config.runtime.plugin_config.get("memory", {}),
                },
                "icarus-mem": {
                    **config.runtime.plugin_config.get("icarus-mem", {}),
                    "resolve_binding": memory_binding_resolver,
                    "memory_client": memory_client,
                    "turn_observer": self.memory_turns,
                },
                "persona": {
                    **config.runtime.plugin_config.get("persona", {}),
                    "config_model": config,
                },
                "web-search": {
                    **config.runtime.plugin_config.get("web-search", {}),
                },
                "knowledge": {
                    **config.runtime.plugin_config.get("knowledge", {}),
                    "default_page_size": (
                        config.agent.tool_execution.default_page_size
                    ),
                    "max_page_size": (
                        config.agent.tool_execution.max_page_size
                    ),
                },
                "process": {
                    **config.runtime.plugin_config.get("process", {}),
                    "default_page_size": (
                        config.agent.tool_execution.default_page_size
                    ),
                    "max_page_size": (
                        config.agent.tool_execution.max_page_size
                    ),
                },
            }),
            before_restore=self._register_links,
            before_ready=self._finalize_links,
            plugin_manager=self.plugin_manager,
            tool_registry=self.tool_registry,
            logger=self.logger,
        )
        SessionHost.__init__(self, identity, runtime_host=self.runtime_host,
            assets=self.persistence, task_channels=self.task_channels, logger=self.logger,
            checkpoint_plugin_ids=("blackboard",))

    def _with_facilities(self, configs):
        user_configs = {key: dict(value) for key, value in self.config.runtime.plugin_config.items()}
        for key in configs:
            user_configs.setdefault(key, {})
        user_configs["builtin-tools"] = {k: v for k, v in configs["builtin-tools"].items()}
        user_configs["mcp"] = {k: v for k, v in configs["mcp"].items()}
        user_configs["knowledge"] = {k: v for k, v in configs["knowledge"].items()}
        user_configs["process"] = {k: v for k, v in configs["process"].items()}
        return {key: {**value, "runtime": self.persistence, "identity": self.identity,
                      "task_channels": self.task_channels, "_user_config": user_configs[key]}
                for key, value in configs.items()}

    async def _register_links(self, host):
        from agent_app.plugins.blackboard.plugin import BlackboardPlugin
        registrations = host.graph.registrations
        memory = registrations.get("icarus-mem") or registrations.get("memory")
        if memory is not None:
            for registration in registrations.values():
                board = registration.plugin
                if isinstance(board, BlackboardPlugin):
                    memory.plugin.region_registration = board.region_registry.register(memory.plugin.region_definition)

    async def _finalize_links(self, host):
        from agent_app.plugins.agent.plugin import AgentPlugin
        from agent_app.plugins.blackboard.plugin import BlackboardPlugin
        from agent_app.plugins.prompt.plugin import PromptPlugin
        if host.graph_snapshot is None:
            raise RuntimeError("Runtime graph snapshot is unavailable")
        prompt = next(r.plugin for r in host.graph.registrations.values() if isinstance(r.plugin, PromptPlugin))
        deferred_scopes = {owner for name, owner in host.graph_snapshot.tools
                           if name not in RESIDENT_TOOLS and self.tool_registry.get(name) is not None}
        guidance = {}
        for plugin_id, registration in host.graph.registrations.items():
            if plugin_id in deferred_scopes and isinstance(registration.plugin, ToolGuidanceContributor):
                text = registration.plugin.tool_scope_guidance()
                limit = prompt.config.max_section_tokens
                if not isinstance(text, str) or conservative_token_count(text) > limit:
                    raise PromptError("prompt_invalid", "Tool scope guidance is invalid or exceeds its budget")
                guidance[plugin_id] = text
        catalog = ToolSurfaceCatalog.build(host.graph_snapshot.tools, self.tool_registry, guidance)
        self.tool_search.bind_catalog(catalog)
        self.tool_execute.bind_registry(self.tool_registry)
        missing = [name for name in RESIDENT_TOOLS if self.tool_registry.get(name) is None]
        if missing:
            self.logger.warning("Session resident tools missing: names=%s; prompt guidance may describe unavailable capabilities",
                                ",".join(missing))
        active = set(host.graph.registrations)
        boards = [r.plugin for r in host.graph.registrations.values() if isinstance(r.plugin, BlackboardPlugin)]
        if not boards:
            raise PromptError("prompt_source_failed", "Prompt context consumer is unavailable")
        board = boards[0]
        prompt.context_result_source_id = host.graph.provider_id("task.control")

        def measure(system: str, content: str) -> int:
            serialized = board.prompt_composer.serialize_context([prompt_context_block(content)]) if content else ""
            wrapper = "<plugin_context>\n" + serialized + "\n</plugin_context>" if serialized else ""
            return conservative_token_count(system) + conservative_token_count(wrapper)

        def validate(system: str, content: str) -> None:
            if measure(system, content) > prompt.config.max_prompt_tokens:
                raise PromptError("prompt_too_large", "System and dynamic prompts exceed the total budget")

        static = {}
        dynamic = set()
        updates = set()
        required = frozenset(prompt.config.required_contributors)
        for plugin_id, registration in host.graph.registrations.items():
            plugin = registration.plugin
            if isinstance(plugin, PromptContributor):
                try:
                    static[plugin_id] = plugin.static_prompt_sections()
                except Exception:
                    if plugin_id in required:
                        raise PromptError("prompt_source_failed", "Required static prompt contributor failed") from None
                    self.logger.warning("Optional static prompt omitted: source=%s", plugin_id)
            manifest = host.graph.discovered[plugin_id].manifest
            if "prompt.contribution" in manifest.published_events:
                if "input.user_input" not in manifest.consumed_events:
                    raise PromptError("prompt_invalid", "Dynamic prompt contributor must consume user input")
                dynamic.add(plugin_id)
            if "prompt.update" in manifest.published_events:
                updates.add(plugin_id)
        prompt.prepare(static, dynamic_sources=frozenset(dynamic), update_sources=frozenset(updates),
                       required_sources=required, measure_dynamic=measure)
        for board in boards:
            if "web-search" in active:
                board.required_context_sources = board.required_context_sources | {"web-search"}
            board.validate_prompt_context = validate
            board.region_registry.remove_inactive_owners(active)
            board.region_store.initialize()
            board.region_registry.freeze()
        memory = host.graph.registrations.get("icarus-mem")
        agent = host.graph.registrations.get("agent")
        if (
            memory is not None
            and agent is not None
            and isinstance(agent.plugin, AgentPlugin)
        ):
            self.memory_turns.bind(
                memory=memory.plugin,
                create_llm=agent.plugin.create_llm,
                tool_policy=agent.plugin.tool_policy,
                tool_registry=agent.plugin.tool_registry,
                result_store=agent.plugin.tool_result_store,
            )

    def finish_memory_task(self, task_id: str, run_id: str | None, status: str) -> None:
        """Register background work without waiting on any network call."""

        self.memory_turns.finish(task_id, run_id, status)

    def abandon_memory_task(self, task_id: str) -> None:
        self.memory_turns.abandon(task_id)

    async def _stop_impl(self, timeout: float | None) -> None:
        # Stop accepting memory work, then cancel feedback and extraction before
        # closing the Plugin HTTP client and models.
        await self._shutdown_memory_turns(timeout)
        await super()._stop_impl(timeout)

    async def _shutdown_memory_turns(self, timeout: float | None) -> None:
        try:
            if timeout is None:
                await self.memory_turns.shutdown()
            else:
                async with asyncio.timeout(timeout):
                    await self.memory_turns.shutdown()
        except TimeoutError:
            self.logger.warning("Memory background tasks did not stop within the deadline")
        except Exception:
            self.logger.exception("Memory background task cleanup failed")

