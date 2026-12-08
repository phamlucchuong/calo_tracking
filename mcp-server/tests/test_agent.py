import httpx
import pytest

from app import agent
from app.backend import BackendClient


def ok_client(body) -> BackendClient:
    def handler(request: httpx.Request) -> httpx.Response:
        return httpx.Response(200, json={"data": body, "timestamp": "t"})

    return BackendClient(base_url="http://backend.test", transport=httpx.MockTransport(handler))


@pytest.mark.asyncio
async def test_sdk_tool_binds_token_and_calls_backend():
    seen = {}
    real = ok_client([{"id": "u1", "name": "An"}])
    orig = real.get

    async def spy(path, token, **kwargs):
        seen["token"] = token
        return await orig(path, token, **kwargs)

    real.get = spy  # type: ignore[method-assign]
    sdk_tools = agent.build_sdk_tools(real, "secret-jwt")
    by_name = {t.name: t for t in sdk_tools}
    out = await by_name["list_users"].handler({"page": 1})
    assert out == {"data": [{"id": "u1", "name": "An"}]}
    assert seen["token"] == "secret-jwt"


@pytest.mark.asyncio
async def test_sdk_tools_full_parity():
    client = ok_client({"ok": True})
    sdk_tools = agent.build_sdk_tools(client, "tok")
    by_name = {t.name: t for t in sdk_tools}
    # MCP parity: base phải có đủ user + telegram từ agent.
    for name in [
        "list_users", "get_user",
        "create_telegram_link_code", "get_telegram_account", "unlink_telegram",
    ]:
        assert name in by_name, f"agent missing tool {name}"


@pytest.mark.asyncio
async def test_run_chat_assembles_reply():
    from claude_agent_sdk import AssistantMessage, ResultMessage, TextBlock

    messages = [
        AssistantMessage(content=[TextBlock(text="Để tôi kiểm tra tài khoản.")], model="m", parent_tool_use_id=None,
                         error=None, usage=None, message_id="1", stop_reason=None, session_id="s", uuid="u1",
                         user_message_uuid=None, user_message_uuids=[]),
        ResultMessage(subtype="success", duration_ms=1, duration_api_ms=1, is_error=False,
                      num_turns=1, session_id="s", total_cost_usd=0.01, usage=None, result="Bạn đã liên kết Telegram.",
                      structured_output=None, model_usage=None, permission_denials=[], uuid="u2",
                      terminal_reason=None, origin=None, user_message_uuid=None, user_message_uuids=[]),
    ]

    async def fake_query(prompt, options=None):
        for m in messages:
            yield m

    client = ok_client({})
    out = await agent.run_chat(client, "tok", "telegram của tôi?", query_fn=fake_query)
    assert out["reply"] == "Bạn đã liên kết Telegram."


@pytest.mark.asyncio
async def test_run_chat_missing_token():
    client = ok_client({})

    async def fake_query(prompt, options=None):
        yield None

    with pytest.raises(Exception):
        await agent.run_chat(client, "", "hi", query_fn=fake_query)


@pytest.mark.asyncio
async def test_run_chat_agent_error():
    from claude_agent_sdk import ResultMessage

    async def fake_query(prompt, options=None):
        yield ResultMessage(subtype="error", duration_ms=1, duration_api_ms=1, is_error=True,
                            num_turns=1, session_id="s", total_cost_usd=0, usage=None, result="boom",
                            structured_output=None, model_usage=None, permission_denials=[], uuid="u3",
                            terminal_reason=None, origin=None, user_message_uuid=None, user_message_uuids=[])

    client = ok_client({})
    with pytest.raises(RuntimeError):
        await agent.run_chat(client, "tok", "hi", query_fn=fake_query)
