import httpx
import pytest

from app import tools
from app.backend import BackendClient, BackendError


def make_client(handler) -> BackendClient:
    return BackendClient(base_url="http://backend.test", transport=httpx.MockTransport(handler))


def ok(data):
    return httpx.Response(200, json={"data": data, "timestamp": "t"})


def err(status, message):
    return httpx.Response(status, json={
        "data": None, "timestamp": "t",
        "error": {"code": status, "message": message, "status": status},
    })


@pytest.mark.asyncio
async def test_list_users_forwards_pagination():
    seen = {}

    def handler(request: httpx.Request) -> httpx.Response:
        seen["method"] = request.method
        seen["path"] = request.url.path
        seen["query"] = dict(request.url.params)
        return ok([{"id": "u1"}])

    client = make_client(handler)
    out = await tools.core_list_users(client, "tok", page=2, page_size=10)
    assert out == [{"id": "u1"}]
    assert seen["method"] == "GET"
    assert seen["path"] == "/api/v1/users"
    assert seen["query"]["page"] == "2"
    await client.close()


@pytest.mark.asyncio
async def test_get_user_path():
    seen = []

    def handler(request: httpx.Request) -> httpx.Response:
        seen.append(request.url.path)
        return ok({"id": "u1"})

    client = make_client(handler)
    await tools.core_get_user(client, "tok", "u1")
    assert seen == ["/api/v1/users/u1"]
    await client.close()


@pytest.mark.asyncio
async def test_backend_error_propagates():
    def handler(request: httpx.Request) -> httpx.Response:
        return err(404, "user not found")

    client = make_client(handler)
    with pytest.raises(BackendError) as exc:
        await tools.core_get_user(client, "tok", "missing")
    assert exc.value.status == 404
    await client.close()


@pytest.mark.asyncio
async def test_telegram_paths():
    seen = []

    def handler(request: httpx.Request) -> httpx.Response:
        seen.append((request.method, request.url.path))
        return ok({"linked": False})

    client = make_client(handler)
    await tools.core_create_telegram_link_code(client, "tok")
    await tools.core_get_telegram_account(client, "tok")
    await tools.core_unlink_telegram(client, "tok")
    assert seen == [
        ("POST", "/api/v1/telegram/link-code"),
        ("GET", "/api/v1/telegram/account"),
        ("DELETE", "/api/v1/telegram/account"),
    ]
    await client.close()
