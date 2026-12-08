"""Claude Agent SDK brain.

Each chat request builds an in-process MCP tool server whose tools close
over the caller's backend JWT, so the model only ever sees domain
arguments and never the token itself.
"""

from collections.abc import AsyncIterator, Callable
from typing import Any

from claude_agent_sdk import (
    AssistantMessage,
    ClaudeAgentOptions,
    ResultMessage,
    TextBlock,
    ToolUseBlock,
    create_sdk_mcp_server,
    query,
    tool,
)

from . import tools as core
from .backend import BackendClient, BackendError
from .config import AGENT_MAX_TURNS, AGENT_MODEL

SYSTEM_PROMPT = """Bạn là trợ lý theo dõi calo Calo Tracking, trả lời bằng tiếng Việt.
Bạn có các công cụ người dùng và Telegram:
- Dùng list_users / get_user khi cần tra cứu tài khoản.
- Telegram: dùng get_telegram_account để kiểm tra liên kết, create_telegram_link_code để hướng dẫn liên kết.
- Khi backend có thêm công cụ món ăn / bữa ăn / cân nặng, hãy dùng chúng để ghi nhận và tổng hợp calo; số liệu trình bày gọn với dấu chấm phân tách nghìn."""


def _schema(*, properties: dict[str, Any], required: list[str]) -> dict[str, Any]:
    return {"type": "object", "properties": properties, "required": required}


def build_sdk_tools(client: BackendClient, token: str) -> list:
    """SDK tool functions with the token bound in closures."""

    @tool("list_users", "List users (paginated).",
          _schema(properties={"page": {"type": "integer"}, "page_size": {"type": "integer"}}, required=[]))
    async def list_users(args: dict[str, Any]) -> dict[str, Any]:
        return {"data": await core.core_list_users(client, token, args.get("page", 1), args.get("page_size", 20))}

    @tool("get_user", "Get one user by ID.",
          _schema(properties={"user_id": {"type": "string"}}, required=["user_id"]))
    async def get_user(args: dict[str, Any]) -> dict[str, Any]:
        return {"data": await core.core_get_user(client, token, args["user_id"])}

    @tool("create_telegram_link_code", "Create a short-lived code to link a Telegram account (valid 10 minutes).",
          _schema(properties={}, required=[]))
    async def create_telegram_link_code(args: dict[str, Any]) -> dict[str, Any]:
        return {"data": await core.core_create_telegram_link_code(client, token)}

    @tool("get_telegram_account", "Get the linked Telegram account, if any.",
          _schema(properties={}, required=[]))
    async def get_telegram_account(args: dict[str, Any]) -> dict[str, Any]:
        return {"data": await core.core_get_telegram_account(client, token)}

    @tool("unlink_telegram", "Unlink the Telegram account from the current user.",
          _schema(properties={}, required=[]))
    async def unlink_telegram(args: dict[str, Any]) -> dict[str, Any]:
        return {"data": await core.core_unlink_telegram(client, token)}

    return [list_users, get_user,
            create_telegram_link_code, get_telegram_account, unlink_telegram]


QueryFn = Callable[..., AsyncIterator[Any]]


async def run_chat(
    client: BackendClient,
    token: str,
    message: str,
    query_fn: QueryFn = query,
) -> dict[str, Any]:
    """Run one agent turn. query_fn is injectable for tests."""
    if not token:
        raise BackendError(401, "missing backend token (log in to the app first)")
    sdk_tools = build_sdk_tools(client, token)
    server = create_sdk_mcp_server("calo-tracking", tools=sdk_tools)
    tool_names = [f"mcp__calo-tracking__{t.name}" for t in sdk_tools]
    options = ClaudeAgentOptions(
        system_prompt=SYSTEM_PROMPT,
        mcp_servers={"calo-tracking": server},
        allowed_tools=tool_names,
        permission_mode="bypassPermissions",
        max_turns=AGENT_MAX_TURNS,
        model=AGENT_MODEL,
    )
    texts: list[str] = []
    result_text = ""
    async for msg in query_fn(prompt=message, options=options):
        if isinstance(msg, AssistantMessage):
            for block in msg.content:
                if isinstance(block, TextBlock):
                    texts.append(block.text)
                elif isinstance(block, ToolUseBlock):
                    texts.append(f"[{block.name}]")
        elif isinstance(msg, ResultMessage):
            result_text = msg.result or ""
            if msg.is_error:
                raise RuntimeError(result_text or "agent run failed")
    reply = result_text or "\n".join(texts)
    return {"reply": reply}
