"""Delivery confirmation rules for memory usage feedback."""

import json
import logging
from uuid import UUID

from agent_app.application.services.memory_turns import MemoryTurns
from icarus.core.hooks import hook_context
from icarus.core.models.messages import Message, TextPart, ToolCall
from icarus.core.run_control import TaskChannelRegistry
from icarus.core.tools import ToolExecutionResult


CHANNEL = UUID(int=1)
CHANNEL_B = UUID(int=2)
A = UUID(int=11)
B = UUID(int=12)
C = UUID(int=13)
TASK = "task-1"
RUN = "run-1"
BLOCK = "<memory_context>remembered</memory_context>"


def _turns() -> MemoryTurns:
    return MemoryTurns(task_channels=TaskChannelRegistry(), logger=logging.getLogger("test.memory"))


def _result(ids: tuple[UUID, ...]) -> ToolExecutionResult:
    return ToolExecutionResult(
        True, metadata={"delivered_memory_ids": [str(value) for value in ids]},
    )


def _observe(turns: MemoryTurns, messages: list[Message]) -> None:
    with hook_context({"task_id": TASK}, run_id=RUN):
        turns.observe_request(messages, [])


def _tool_message(call_id: str, ids: tuple[UUID, ...]) -> Message:
    return Message(
        "tool",
        [TextPart(json.dumps({
            "success": True,
            "output": {"items": [{"ref": f"rule:{value}"} for value in ids]},
        }))],
        tool_call_id=call_id,
    )


def test_confirmation_accumulates_visible_references_in_first_seen_order():
    turns = _turns()
    turns.begin_turn(task_id=TASK, input_event_id="input-1", prompt="plan", channel_id=CHANNEL)
    turns.record_delivery(
        task_id=TASK, event_id="context-1", channel_id=CHANNEL,
        content=BLOCK, memory_ids=(str(A),),
    )
    turns.record_tool_scope(task_id=TASK, channel_id=CHANNEL, memory_ids=(str(A), str(B), str(C)))
    turns.on_tool_completed(
        TASK,
        ToolCall("call-1", "memory_recall", {}),
        ToolCall("call-1", "memory_recall", {}),
        _result((A, B, C)),
    )

    # The tool budget kept the first two references and dropped C.
    _observe(turns, [
        Message("user", [TextPart(f"<runtime_context>\n1. {BLOCK}\n</runtime_context>\n\nplan")]),
        _tool_message("call-1", (A, B)),
    ])

    state = turns._turns[TASK]
    assert state.confirmed == (str(A), str(B))

    # A later request drops A, and the last one also drops B.
    call = ToolCall("call-2", "memory_recall", {})
    turns.on_tool_completed(TASK, call, call, _result((B, C)))
    for visible in ((B, C), (C,)):
        _observe(turns, [Message("user", [TextPart("plan")]), _tool_message(call.id, visible)])
    assert state.confirmed == (str(A), str(B), str(C))


def test_confirmation_keeps_records_delivered_from_other_channels():
    turns = _turns()
    turns.begin_turn(task_id=TASK, input_event_id="input-1", prompt="plan", channel_id=CHANNEL)
    turns.record_tool_scope(task_id=TASK, channel_id=CHANNEL, memory_ids=(str(A),))
    turns.record_tool_scope(task_id=TASK, channel_id=CHANNEL_B, memory_ids=(str(B),))
    turns.on_tool_completed(
        TASK,
        ToolCall("call-1", "memory_recall", {}),
        ToolCall("call-1", "memory_recall", {}),
        _result((A, B)),
    )

    _observe(turns, [
        Message("user", [TextPart("plan")]),
        _tool_message("call-1", (A, B)),
    ])

    state = turns._turns[TASK]
    assert state.confirmed == (str(A), str(B))


def test_reused_tool_call_ids_from_history_do_not_confirm_a_removed_result():
    turns = _turns()
    turns.begin_turn(task_id=TASK, input_event_id="input-1", prompt="plan", channel_id=CHANNEL)
    turns.record_tool_scope(task_id=TASK, channel_id=CHANNEL, memory_ids=(str(A),))
    turns.on_tool_completed(
        TASK,
        ToolCall("call-1", "memory_recall", {}),
        ToolCall("call-1", "memory_recall", {}),
        _result((A,)),
    )

    _observe(turns, [
        Message("user", [TextPart("previous turn")]),
        _tool_message("call-1", (A,)),
        Message("user", [TextPart("plan")]),
    ])

    assert turns._turns[TASK].confirmed == ()


def test_replayed_history_and_unconfirmed_scopes_are_never_reported():
    turns = _turns()
    turns.begin_turn(task_id=TASK, input_event_id="input-1", prompt="plan", channel_id=CHANNEL)

    _observe(turns, [
        Message("user", [TextPart(f"old turn {BLOCK}")]),
        Message("user", [TextPart("plan")]),
    ])
    assert turns._turns[TASK].confirmed == ()

    turns.on_tool_completed(
        TASK,
        ToolCall("call-9", "memory_read", {}),
        ToolCall("call-9", "memory_read", {}),
        _result((C,)),
    )
    _observe(turns, [_tool_message("call-9", (C,))])
    # Metadata without a recorded channel is unverifiable and stays out.
    assert turns._turns[TASK].confirmed == ()


def test_failed_or_discovered_tools_do_not_add_candidates():
    turns = _turns()
    turns.begin_turn(task_id=TASK, input_event_id="input-1", prompt="plan", channel_id=CHANNEL)
    turns.record_tool_scope(task_id=TASK, channel_id=CHANNEL, memory_ids=(str(A),))
    turns.on_tool_completed(
        TASK,
        ToolCall("call-1", "memory_recall", {}),
        ToolCall("call-1", "memory_recall", {}),
        ToolExecutionResult(False, metadata={"delivered_memory_ids": [str(A)]}),
    )
    turns.on_tool_completed(
        TASK,
        ToolCall("call-2", "tool_search", {}),
        ToolCall("call-2", "tool_search", {}),
        _result((A,)),
    )
    turns.on_tool_completed(
        TASK,
        ToolCall("call-3", "tool_execute", {}),
        ToolCall("call-3", "memory_remember", {}),
        _result((A,)),
    )
    assert turns._turns[TASK].deliveries == []


def test_snapshot_only_accepts_successful_tool_calls_from_this_turn():
    turns = _turns()
    turns.begin_turn(task_id=TASK, input_event_id="input-1", prompt="plan", channel_id=CHANNEL)
    for name, success in (
        ("build", True), ("check", False), ("memory_recall", True), ("rela_read", True),
    ):
        call = ToolCall(name, name, {})
        turns.on_tool_completed(TASK, call, call, ToolExecutionResult(success))
    _observe(turns, [
        Message("user", [TextPart("plan")]),
        *(_tool_message(name, (A,)) for name in (
            "build", "check", "memory_recall", "rela_read", "unknown",
        )),
    ])
    turns.on_run_completed(
        TASK, run_id=RUN, model_role="main", message=Message("assistant", [TextPart("done")]),
        task_message_start=0,
    )
    snapshot = turns._snapshot(turns._turns[TASK])
    assert [message.tool_call_id for message in snapshot.evidence_messages] == ["build"]


def test_history_and_relation_reads_deliver_usage_ids():
    turns = _turns()
    turns.begin_turn(task_id=TASK, input_event_id="input-1", prompt="plan", channel_id=CHANNEL)
    turns.record_tool_scope(task_id=TASK, channel_id=CHANNEL, memory_ids=(str(A), str(B)))
    for index, name in enumerate(("memory_read", "rela_read")):
        call = ToolCall(f"call-{index}", name, {})
        turns.on_tool_completed(TASK, call, call, _result((A, B)))
    _observe(turns, [
        Message("user", [TextPart("plan")]),
        _tool_message("call-0", (A,)),
        _tool_message("call-1", (B,)),
    ])
    assert turns._turns[TASK].confirmed == (str(A), str(B))


def test_observation_without_a_trusted_turn_context_is_ignored():
    turns = _turns()
    turns.begin_turn(task_id=TASK, input_event_id="input-1", prompt="plan", channel_id=CHANNEL)
    turns.observe_request([Message("user", [TextPart("plan")])], [])
    assert turns._turns[TASK].messages is None
