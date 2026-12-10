import pytest
from fastapi.testclient import TestClient

import app.main as main_module
from app.main import app


@pytest.fixture()
def client(monkeypatch):
    async def fake_run_chat(backend, token, message, **kwargs):
        assert token == "tok"
        return {"reply": f"echo:{message}"}

    monkeypatch.setattr(main_module, "run_chat", fake_run_chat)
    with TestClient(app) as c:
        yield c


def test_health():
    with TestClient(app) as c:
        resp = c.get("/health")
        assert resp.status_code == 200
        assert resp.json()["status"] == "healthy"


def test_chat_ok(client):
    resp = client.post("/chat", json={"message": "xin chào", "token": "tok"})
    assert resp.status_code == 200
    assert resp.json() == {"reply": "echo:xin chào"}


def test_chat_missing_token(client):
    resp = client.post("/chat", json={"message": "hi"})
    assert resp.status_code == 401


def test_chat_empty_message(client):
    resp = client.post("/chat", json={"message": "  ", "token": "tok"})
    assert resp.status_code == 400
