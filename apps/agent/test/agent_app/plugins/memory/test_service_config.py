from pathlib import Path


REPO_ROOT = Path(__file__).resolve().parents[6]
RUNTIME_SMOKE = REPO_ROOT / "apps" / "agent" / "scripts" / "smoke_memory_runtime.py"


def test_memory_runtime_smoke包含标准必需knowledge配置():
    text = RUNTIME_SMOKE.read_text(encoding="utf-8")
    assert '"knowledge": {"knowledge_base": "icarus-project"}' in text
