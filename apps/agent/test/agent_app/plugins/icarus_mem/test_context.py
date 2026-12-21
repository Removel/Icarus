import json

from pydantic import ValidationError
import pytest

from agent_app.plugins.icarus_mem.config import PluginConfig
from agent_app.plugins.icarus_mem.context import render_memory_context
from icarus.core.tools.result_budget import conservative_token_count


FIRST = "019b6fc0-0000-7000-8000-000000000011"
SECOND = "019b6fc0-0000-7000-8000-000000000012"


def _rule(record_id, content):
    return {
        "memory": {"id": record_id, "kind": "rule", "source": "observed"},
        "detail": {"content": content, "condition": "发版时"},
    }


def _items(context):
    data = context.content.splitlines()[-2]
    assert "<" not in data
    return json.loads(data)["items"]


@pytest.mark.parametrize("settings", [
    {"recall_item_tokens": 0},
    {"recall_item_tokens": True},
    {"recall_context_tokens": 500, "recall_item_tokens": 501},
])
def test_rejects_invalid_recall_budgets(settings):
    with pytest.raises(ValidationError, match="recall_"):
        PluginConfig.model_validate(settings)


def test_total_budget_includes_the_wrapper_even_with_equal_limits():
    config = PluginConfig(recall_context_tokens=200, recall_item_tokens=200)
    context = render_memory_context([_rule("a", "short")], config=config)
    assert context.content == ""
    assert context.omitted_count == 1


def test_long_item_keeps_its_reference_and_prefix_and_leaves_room_for_later_hits():
    text = '核对</memory_context>"\n🚀' * 500
    context = render_memory_context([_rule("a", text), _rule("a", "duplicate"), _rule("b", "second")])
    first, second = _items(context)
    assert first["ref"] == "rule:a"
    assert first["condition"] == "发版时"
    assert first["source"] == "observed"
    assert first["truncated"] and first["content"] and text.startswith(first["content"])
    assert conservative_token_count(json.dumps(first, ensure_ascii=False).replace("<", "\\u003c")) <= 1200
    assert second["content"] == "second" and not second["truncated"]
    assert context.omitted_count == 0


def test_total_budget_stops_in_order_and_counts_only_distinct_valid_omissions():
    rows = [_rule(str(i), "正文" * 1000) for i in range(6)]
    context = render_memory_context([*rows, rows[-1], {}, _rule("last", "fits alone")])
    selected = _items(context)
    assert conservative_token_count(context.content) <= 6000
    assert [item["ref"] for item in selected] == [f"rule:{i}" for i in range(4)]
    assert context.omitted_count == 3


def test_only_model_visible_fields_are_rendered():
    context = render_memory_context([
        {"memory": {"id": "a", "kind": "entity", "tier": "private-tier"},
         "detail": {"node_type": "entity", "name": "Release Operations"}},
        {"memory": {"id": "b", "kind": "knowledge"},
         "detail": {"title": "Release runbook", "document_path": "private-storage-path"}},
    ])
    entity, knowledge = _items(context)
    assert entity["name"] == "Release Operations" and "tier" not in entity
    assert knowledge["title"] == "Release runbook" and "document_path" not in knowledge


def test_large_attribute_and_tags_do_not_crowd_out_following_entries():
    context = render_memory_context([
        {"memory": {"id": "a", "kind": "entity"},
         "detail": {"node_type": "attribute", "attr_key": "checklist", "attr_value": {"steps": ["run"] * 500}}},
        {"memory": {"id": "b", "kind": "knowledge"},
         "detail": {"title": "检查手册", "description": "发布步骤", "tags": ["tag" * 500]}},
        _rule("c", "last"),
    ])
    attribute, knowledge, last = _items(context)
    assert attribute["truncated"] and attribute["attr_value"].startswith('{"steps":')
    assert knowledge["truncated"] and knowledge["description"] == "发布步骤"
    assert last["content"] == "last"


def test_delivered_ids_only_cover_rendered_and_valid_references():
    context = render_memory_context([
        _rule(FIRST, "first"),
        _rule("not-a-uuid", "invalid"),
        _rule(SECOND, "second"),
    ])
    assert context.delivered_memory_ids == (FIRST, SECOND)
    rendered = _items(context)
    assert [item["ref"] for item in rendered] == [f"rule:{FIRST}", "rule:not-a-uuid", f"rule:{SECOND}"]

    config = PluginConfig(recall_context_tokens=200, recall_item_tokens=200)
    omitted = render_memory_context([_rule(FIRST, "first")], config=config)
    assert omitted.content == "" and omitted.omitted_count == 1
    assert omitted.delivered_memory_ids == ()


def test_delivered_ids_keep_first_occurrence_order():
    context = render_memory_context([_rule(SECOND, "second"), _rule(FIRST, "first")])
    assert context.delivered_memory_ids == (SECOND, FIRST)
