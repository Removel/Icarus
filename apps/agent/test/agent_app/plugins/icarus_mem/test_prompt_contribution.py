import logging

from agent_app.contracts.prompt import PromptContributor
from agent_app.plugins.icarus_mem.config import PluginConfig
from agent_app.plugins.icarus_mem.plugin import IcarusMemPlugin
from icarus.core.identity import SessionIdentity
from icarus.core.tools.result_budget import conservative_token_count, serialize_tool_result
from icarus.core.tools.tool_search import ToolSearchTool
from icarus.core.tools.tool_surface import ToolSurfaceCatalog


def _plugin(tmp_path):
    return IcarusMemPlugin(
        "icarus-mem",
        identity=SessionIdentity.create(tmp_path),
        client=None,
        resolve_binding=None,
        config=PluginConfig(),
        logger=logging.getLogger(),
    )


def test_memory_guidance_is_static_session_prompt(tmp_path):
    plugin = _plugin(tmp_path)
    assert isinstance(plugin, PromptContributor)
    sections = plugin.static_prompt_sections()
    assert len(sections) == 1
    section = sections[0]
    assert section.section_id == "memory-use"
    assert section.layer == "session"
    content = section.content
    for phrase in (
        "rule", "event", "entity", "knowledge", "kind:UUID", "source",
        "truncated", "memory_recall", "memory_read", "knowledge_read",
        "include_history=true", "rela_read", "memory_remember", "evolution",
        "knowledge_record", "rela_update", "memory_archive", "evidence quote",
        "pg_outcome", "graph_outcome", "channel id", "unconfirmed write",
    ):
        assert phrase in content
    assert conservative_token_count(content) <= 2000
    guidance = plugin.tool_scope_guidance()
    assert "memory_read" in guidance and "rela_read" in guidance


def test_full_memory_tool_scope_fits_default_output_budget(tmp_path):
    plugin = _plugin(tmp_path)
    tools = {tool.definition.name: tool for tool in plugin.build_tools()}

    class Registry:
        def get(self, name):
            return tools.get(name)

    catalog = ToolSurfaceCatalog.build(
        [(name, "icarus-mem") for name in tools], Registry(),
        {"icarus-mem": plugin.tool_scope_guidance()},
    )
    result = ToolSearchTool(catalog).invoke({"query": "icarus-mem"})
    assert result.success and len(result.output["tools"]) == 7
    assert conservative_token_count(serialize_tool_result(result)) <= 8000
