import httpx
import pytest

from app import agent, config
from app.backend import BackendClient, BackendError
from app.opencode_llm import OpencodeError, chat_completions, completions_url


def ok_client(body) -> BackendClient:
    def handler(request: httpx.Request) -> httpx.Response:
        return httpx.Response(200, json={"data": body, "timestamp": "t"})

    return BackendClient(base_url="http://backend.test", transport=httpx.MockTransport(handler))


def test_tool_names_parity_with_mcp():
    # Brain phải có đủ 5 tool như MCP surface trong tools.py.
    assert sorted(agent.build_tool_names()) == sorted([
        "list_users", "get_user",
        "create_telegram_link_code", "get_telegram_account", "unlink_telegram",
    ])


@pytest.mark.asyncio
async def test_execute_tool_binds_token_and_calls_backend():
    seen = {}
    real = ok_client([{"id": "u1", "name": "An"}])
    orig = real.get

    async def spy(path, token, **kwargs):
        seen["token"] = token
        return await orig(path, token, **kwargs)

    real.get = spy  # type: ignore[method-assign]
    out = await agent.execute_tool(real, "secret-jwt", "list_users", {"page": 1})
    assert out == [{"id": "u1", "name": "An"}]
    assert seen["token"] == "secret-jwt"


@pytest.mark.asyncio
async def test_execute_tool_unknown_name():
    with pytest.raises(OpencodeError):
        await agent.execute_tool(ok_client({}), "tok", "nope", {})


@pytest.mark.asyncio
async def test_run_chat_direct_reply():
    async def fake_chat(messages, tools):
        assert tools == agent.OPENAI_TOOLS
        return {"role": "assistant", "content": "Xin chào!"}

    out = await agent.run_chat(ok_client({}), "tok", "hi", chat_fn=fake_chat)
    assert out == {"reply": "Xin chào!"}


@pytest.mark.asyncio
async def test_run_chat_tool_loop_forwards_backend_result():
    calls = []

    async def fake_chat(messages, tools):
        if len(calls) == 0:
            calls.append(1)
            return {
                "role": "assistant",
                "content": None,
                "tool_calls": [{
                    "id": "call_1",
                    "type": "function",
                    "function": {"name": "get_telegram_account", "arguments": "{}"},
                }],
            }
        tool_msg = messages[-1]
        assert tool_msg["role"] == "tool"
        assert "linked" in tool_msg["content"]
        return {"role": "assistant", "content": "Bạn đã liên kết Telegram."}

    def handler(request: httpx.Request) -> httpx.Response:
        assert request.headers["authorization"] == "Bearer secret-jwt"
        return httpx.Response(200, json={"data": {"linked": True}, "timestamp": "t"})

    client = BackendClient(base_url="http://backend.test", transport=httpx.MockTransport(handler))
    out = await agent.run_chat(client, "secret-jwt", "telegram của tôi?", chat_fn=fake_chat)
    assert out["reply"] == "Bạn đã liên kết Telegram."
    await client.close()


@pytest.mark.asyncio
async def test_run_chat_missing_token():
    async def fake_chat(messages, tools):
        raise AssertionError("must not call LLM without backend token")

    with pytest.raises(BackendError):
        await agent.run_chat(ok_client({}), "", "hi", chat_fn=fake_chat)


@pytest.mark.asyncio
async def test_run_chat_missing_api_key(monkeypatch):
    monkeypatch.setattr(config, "OPENCODE_API_KEY", "")
    with pytest.raises(OpencodeError):
        await agent.run_chat(ok_client({}), "tok", "hi")


@pytest.mark.asyncio
async def test_run_chat_llm_error_propagates():
    async def fake_chat(messages, tools):
        raise OpencodeError(403, "OpenCode Go subscription required.")

    with pytest.raises(OpencodeError):
        await agent.run_chat(ok_client({}), "tok", "hi", chat_fn=fake_chat)


def test_completions_url_no_double_suffix():
    assert completions_url("https://opencode.ai/inference/go/openai/v1") == \
        "https://opencode.ai/inference/go/openai/v1/chat/completions"
    assert completions_url("https://opencode.ai/inference/go/openai/v1/chat/completions") == \
        "https://opencode.ai/inference/go/openai/v1/chat/completions"


@pytest.mark.asyncio
async def test_chat_completions_sends_bearer_and_session():
    seen = {}

    def handler(request: httpx.Request) -> httpx.Response:
        seen["auth"] = request.headers["authorization"]
        seen["session"] = request.headers["x-opencode-session"]
        seen["ua"] = request.headers["user-agent"]
        return httpx.Response(200, json={
            "choices": [{"message": {"role": "assistant", "content": "pong"}}],
        })

    data = await chat_completions(
        [{"role": "user", "content": "ping"}],
        api_key="oc_sk_test",
        model="muse-spark-1.3-contributor",
        session_id="sess-123",
        transport=httpx.MockTransport(handler),
    )
    assert data["choices"][0]["message"]["content"] == "pong"
    assert seen["auth"] == "Bearer oc_sk_test"
    assert seen["session"] == "sess-123"
    assert "python-httpx" not in seen["ua"]
