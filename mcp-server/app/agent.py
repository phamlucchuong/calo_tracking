"""Agent brain: OpenCode Go LLM + in-process backend tools.

Giữ nguyên surface MCP (Python MCP SDK trong tools.py). Brain thay
Claude Agent SDK bằng vòng lặp tool-calling trên OpenCode Go Chat
Completions: model chỉ thấy tham số domain, backend JWT được bind trong
closure mỗi request và forward thành ``Authorization: Bearer`` tới backend.
"""

import json
import uuid
from collections.abc import Awaitable, Callable
from typing import Any

from . import tools as core
from .backend import BackendClient, BackendError
from .config import OPENCODE_MAX_TURNS
from .opencode_llm import OpencodeError, chat_completions, extract_message, extract_text

SYSTEM_PROMPT = """Bạn là trợ lý theo dõi calo Calo Tracking, trả lời bằng tiếng Việt.
Bạn có các công cụ người dùng và Telegram:
- Dùng list_users / get_user khi cần tra cứu tài khoản.
- Telegram: dùng get_telegram_account để kiểm tra liên kết, create_telegram_link_code để hướng dẫn liên kết.
- Khi backend có thêm công cụ món ăn / bữa ăn / cân nặng, hãy dùng chúng để ghi nhận và tổng hợp calo; số liệu trình bày gọn với dấu chấm phân tách nghìn."""


def _tool(name: str, description: str, properties: dict, required: list[str]) -> dict:
    return {
        "type": "function",
        "function": {
            "name": name,
            "description": description,
            "parameters": {
                "type": "object",
                "properties": properties,
                "required": required,
            },
        },
    }


OPENAI_TOOLS = [
    _tool("list_users", "List users (paginated).",
          {"page": {"type": "integer"}, "page_size": {"type": "integer"}}, []),
    _tool("get_user", "Get one user by ID.",
          {"user_id": {"type": "string"}}, ["user_id"]),
    _tool("create_telegram_link_code",
          "Create a short-lived code to link a Telegram account (valid 10 minutes).",
          {}, []),
    _tool("get_telegram_account", "Get the linked Telegram account, if any.", {}, []),
    _tool("unlink_telegram", "Unlink the Telegram account from the current user.", {}, []),
]

TOOL_NAMES = [t["function"]["name"] for t in OPENAI_TOOLS]


async def execute_tool(
    client: BackendClient, token: str, name: str, arguments: Any
) -> Any:
    """Chạy một backend tool với token đã bind. arguments là dict hoặc JSON string."""
    args = json.loads(arguments) if isinstance(arguments, str) else (arguments or {})
    if name == "list_users":
        return await core.core_list_users(client, token, args.get("page", 1), args.get("page_size", 20))
    if name == "get_user":
        return await core.core_get_user(client, token, args["user_id"])
    if name == "create_telegram_link_code":
        return await core.core_create_telegram_link_code(client, token)
    if name == "get_telegram_account":
        return await core.core_get_telegram_account(client, token)
    if name == "unlink_telegram":
        return await core.core_unlink_telegram(client, token)
    raise OpencodeError(502, f"unknown tool: {name}")


ChatFn = Callable[[list[dict], list[dict]], Awaitable[dict]]


def default_chat_fn(session_id: str) -> ChatFn:
    async def _chat(messages: list[dict], tools: list[dict]) -> dict:
        data = await chat_completions(messages, tools, session_id=session_id)
        return extract_message(data)

    return _chat


async def run_chat(
    client: BackendClient,
    token: str,
    message: str,
    session_id: str = "",
    chat_fn: ChatFn | None = None,
) -> dict[str, Any]:
    """Chạy một lượt agent: lặp tool-call tới khi model trả lời text (tối đa OPENCODE_MAX_TURNS)."""
    if not token:
        raise BackendError(401, "missing backend token (log in to the app first)")
    sid = session_id or str(uuid.uuid4())
    chat = chat_fn or default_chat_fn(sid)
    messages: list[dict] = [
        {"role": "system", "content": SYSTEM_PROMPT},
        {"role": "user", "content": message},
    ]
    for _ in range(max(1, OPENCODE_MAX_TURNS)):
        try:
            assistant = await chat(messages, OPENAI_TOOLS)
        except OpencodeError:
            raise
        except BackendError:
            raise
        except Exception as exc:  # noqa: BLE001 - gom lỗi transport thành 502
            raise OpencodeError(502, f"opencode api call failed: {exc}")
        tool_calls = assistant.get("tool_calls") or []
        if not tool_calls:
            return {"reply": extract_text(assistant)}
        messages.append(
            {
                "role": "assistant",
                "content": assistant.get("content"),
                "tool_calls": tool_calls,
            }
        )
        for call in tool_calls:
            fn = call.get("function", {})
            name = fn.get("name", "")
            call_id = call.get("id", "")
            try:
                result = await execute_tool(client, token, name, fn.get("arguments", "{}"))
                payload: dict[str, Any] = {"data": result}
            except BackendError as exc:
                payload = {"error": {"status": exc.status, "message": exc.message}}
            except OpencodeError as exc:
                payload = {"error": {"status": exc.status, "message": exc.message}}
            messages.append(
                {
                    "role": "tool",
                    "tool_call_id": call_id,
                    "content": json.dumps(payload, ensure_ascii=False),
                }
            )
    raise OpencodeError(502, "agent exceeded max turns without final answer")


def build_tool_names() -> list[str]:
    """Tên tool cho parity-check (MCP registration giữ ở tools.py)."""
    return list(TOOL_NAMES)
