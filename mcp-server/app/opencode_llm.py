"""OpenCode Go LLM client (OpenAI-compatible Chat Completions + Bearer token).

Xác thực: ``Authorization: Bearer <OPENCODE_API_KEY>`` (key ``oc_sk_...`` lấy
từ ``opencode auth export`` hoặc OpenCode Console). Go yêu cầu thêm header
``x-opencode-session`` (id ổn định cho mỗi hội thoại) để routing/prompt cache,
và khuyến nghị User-Agent riêng thay vì tên HTTP library.
"""

import uuid

import httpx

from . import config

USER_AGENT = "calo-tracking-mcp/0.1.0"


class OpencodeError(Exception):
    def __init__(self, status: int, message: str):
        super().__init__(message)
        self.status = status
        self.message = message


def completions_url(base_url: str = config.OPENCODE_API_BASE_URL) -> str:
    """Trả về URL /chat/completions, tránh nối trùng khi base đã có sẵn path."""
    base = base_url.rstrip("/")
    if base.endswith("/chat/completions"):
        return base
    return base + "/chat/completions"


def build_headers(api_key: str, session_id: str) -> dict[str, str]:
    return {
        "Authorization": f"Bearer {api_key}",
        "x-opencode-session": session_id,
        "User-Agent": USER_AGENT,
        "Content-Type": "application/json",
        "Accept": "application/json",
    }


async def chat_completions(
    messages: list[dict],
    tools: list[dict] | None = None,
    *,
    api_key: str = "",
    model: str = "",
    session_id: str = "",
    max_tokens: int = 1024,
    transport: httpx.BaseTransport | None = None,
) -> dict:
    """POST một lượt Chat Completions tới OpenCode Go, trả về JSON nguyên bản."""
    key = api_key or config.OPENCODE_API_KEY
    if not key:
        raise OpencodeError(500, "missing OPENCODE_API_KEY (opencode auth export -> opencode-go key)")
    sid = session_id or config.OPENCODE_SESSION_ID or str(uuid.uuid4())
    body: dict = {
        "model": model or config.OPENCODE_MODEL,
        "messages": messages,
        "max_tokens": max_tokens,
    }
    if tools:
        body["tools"] = tools
        body["tool_choice"] = "auto"
    async with httpx.AsyncClient(transport=transport, timeout=120.0) as http:
        resp = await http.post(
            completions_url(), json=body, headers=build_headers(key, sid)
        )
    try:
        data = resp.json()
    except ValueError:
        raise OpencodeError(resp.status_code, f"opencode api returned HTTP {resp.status_code}")
    if resp.status_code >= 400:
        err = data.get("error") if isinstance(data, dict) else None
        if isinstance(err, dict):
            message = str(err.get("message") or err.get("type") or resp.status_code)
        else:
            message = str(err or f"opencode api returned HTTP {resp.status_code}")
        raise OpencodeError(resp.status_code, message)
    return data


def extract_message(response: dict) -> dict:
    choices = response.get("choices") or []
    if not choices:
        raise OpencodeError(502, "opencode api returned no choices")
    return choices[0].get("message") or {}


def extract_text(message: dict) -> str:
    content = message.get("content")
    if isinstance(content, str):
        return content
    if isinstance(content, list):
        return "".join(
            part.get("text", "") for part in content if isinstance(part, dict)
        )
    return ""
