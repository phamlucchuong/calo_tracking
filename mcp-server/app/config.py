"""Runtime configuration from environment variables."""

import os


def _get(name: str, default: str) -> str:
    return os.environ.get(name, default)


BACKEND_URL = _get("BACKEND_URL", "http://localhost:8080").rstrip("/")
HOST = _get("HOST", "0.0.0.0")
PORT = int(_get("PORT", "8001"))

# OpenCode Go LLM (OpenAI-compatible Chat Completions + Bearer token auth).
# Lấy key bằng: opencode auth export  (integration "opencode-go", type key: oc_sk_...)
# hoặc tạo personal/service API key trong OpenCode Console.
OPENCODE_API_KEY = (
    os.environ.get("OPENCODE_API_KEY")
    or os.environ.get("OPENCODE_GO_API_KEY")
    or ""
)
OPENCODE_API_BASE_URL = _get(
    "OPENCODE_API_BASE_URL",
    "https://opencode.ai/inference/go/openai/v1",
).rstrip("/")
OPENCODE_MODEL = (
    os.environ.get("OPENCODE_MODEL")
    or os.environ.get("AGENT_MODEL")  # legacy fallback
    or "muse-spark-1.3-contributor"
)
OPENCODE_MAX_TURNS = int(
    os.environ.get("OPENCODE_MAX_TURNS")
    or os.environ.get("AGENT_MAX_TURNS", "10")
)
# Stable per-conversation id gửi kèm mỗi request (Go yêu cầu để routing/cache).
OPENCODE_SESSION_ID = os.environ.get("OPENCODE_SESSION_ID", "")
