import asyncio

import pytest

from agent_app.application.proactive import ConcurrencySlots


def test_normal_saturation_leaves_reserved_urgent_capacity():
    async def run():
        slots = ConcurrencySlots(max_concurrency=3, reserved_urgent_slots=1)
        waiting = asyncio.Event()
        entered = asyncio.Event()

        async def background():
            waiting.set()
            async with slots.acquire("normal"):
                entered.set()

        async with slots.acquire("normal"), slots.acquire("normal"):
            worker = asyncio.create_task(background())
            await waiting.wait()
            assert not entered.is_set()
            async with asyncio.timeout(1), slots.acquire("urgent"):
                assert not entered.is_set()
        await worker
        assert entered.is_set()

    asyncio.run(run())


def test_cancelled_waiter_does_not_consume_a_slot():
    async def run():
        slots = ConcurrencySlots(1, 0)
        async with slots.acquire("urgent"):
            waiter = asyncio.create_task(slots.acquire("normal").__aenter__())
            await asyncio.sleep(0)
            waiter.cancel()
            with pytest.raises(asyncio.CancelledError):
                await waiter
        async with asyncio.timeout(1), slots.acquire("normal"):
            pass

    asyncio.run(run())


@pytest.mark.parametrize("total,reserved", [(0, 0), (3, -1), (2, 2)])
def test_invalid_configuration(total, reserved):
    with pytest.raises(ValueError):
        ConcurrencySlots(total, reserved)
