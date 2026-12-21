"""All built-in plugins have a schema that keeps user values separate from injected resources."""

import importlib
from pathlib import Path
import pytest
from pydantic import ValidationError


def test_plugin_config_schemas_are_declared_for_all_builtins():
    plugins = Path(__file__).resolve().parents[3] / "src" / "agent_app" / "plugins"
    for path in plugins.glob("*/manifest.json"):
        module = importlib.import_module(f"agent_app.plugins.{path.parent.name}.config")
        assert hasattr(module, "PluginConfig"), path.parent.name


def test_icarus_mem_config_rejects_unknown_fields_and_oversized_items():
    from agent_app.plugins.icarus_mem.config import PluginConfig

    with pytest.raises(ValidationError):
        PluginConfig.model_validate({"unknown": True})
    with pytest.raises(ValidationError):
        PluginConfig.model_validate({"recall_context_tokens": 100, "recall_item_tokens": 101})
