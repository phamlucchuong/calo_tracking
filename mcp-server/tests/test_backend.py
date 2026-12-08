import httpx
import pytest

from app.backend import BackendClient, BackendError


def make_client(handler) -> BackendClient:
    return BackendClient(base_url="http://backend.test", transport=httpx.MockTransport(handler))


def envelope(data=None, status=200):
    return httpx.Response(status, json={"data": data, "error": None, "meta": None, "timestamp": "t"})


def error_envelope(status, message):
    return httpx.Response(status, json={
        "data": None,
        "error": {"code": status, "message": message, "status": status},
        "timestamp": "t",
    })


@pytest.mark.asyncio
async def test_get_returns_data_and_bearer():
    seen = {}

    def handler(request: httpx.Request) -> httpx.Response:
        seen["auth"] = request.headers["authorization"]
        seen["path"] = request.url.path
        return envelope([{"id": 1}])

    client = make_client(handler)
    data = await client.get("/api/v1/users", "tok", params={"page": 1})
    assert data == [{"id": 1}]
    assert seen["auth"] == "Bearer tok"
    assert seen["path"] == "/api/v1/users"
    await client.close()


@pytest.mark.asyncio
async def test_error_envelope_raises():
    def handler(request: httpx.Request) -> httpx.Response:
        return error_envelope(404, "user not found")

    client = make_client(handler)
    with pytest.raises(BackendError) as exc:
        await client.get("/api/v1/users/abc", "tok")
    assert exc.value.status == 404
    assert "user not found" in exc.value.message
    await client.close()


@pytest.mark.asyncio
async def test_missing_token():
    client = make_client(lambda request: envelope({}))
    with pytest.raises(BackendError) as exc:
        await client.get("/api/v1/users", "")
    assert exc.value.status == 401
    await client.close()


@pytest.mark.asyncio
async def test_non_json_body():
    def handler(request: httpx.Request) -> httpx.Response:
        return httpx.Response(502, text="bad gateway")

    client = make_client(handler)
    with pytest.raises(BackendError):
        await client.get("/api/v1/users", "tok")
    await client.close()
