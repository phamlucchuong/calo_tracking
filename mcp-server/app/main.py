"""FastAPI entrypoint: chatbot brain (/chat) + MCP endpoint (/mcp)."""

from contextlib import asynccontextmanager

import httpx
from fastapi import FastAPI, Header, HTTPException
from pydantic import BaseModel

from . import config
from .agent import run_chat
from .backend import BackendClient, BackendError
from .opencode_llm import OpencodeError
from .tools import mcp, register_tools


@asynccontextmanager
async def lifespan(app: FastAPI):
    client = BackendClient(config.BACKEND_URL)
    register_tools(mcp, client)
    app.state.backend = client
    yield
    await client.close()


app = FastAPI(title="Calo Tracking MCP + Agent", lifespan=lifespan)
app.mount("/mcp", mcp.streamable_http_app())


class ChatRequest(BaseModel):
    message: str
    token: str = ""
    session_id: str = ""  # id hội thoại ổn định cho x-opencode-session (tự sinh nếu trống)


class ChatResponse(BaseModel):
    reply: str


@app.get("/health")
async def health() -> dict:
    status: dict = {"status": "healthy"}
    try:
        async with httpx.AsyncClient(timeout=5.0) as probe:
            resp = await probe.get(config.BACKEND_URL + "/health")
            status["backend"] = "healthy" if resp.status_code == 200 else f"http-{resp.status_code}"
    except Exception as exc:  # noqa: BLE001 - best-effort probe
        status["backend"] = f"unreachable: {exc}"
    return status


@app.post("/chat", response_model=ChatResponse)
async def chat(req: ChatRequest, authorization: str = Header(default="")) -> ChatResponse:
    token = req.token or _bearer(authorization)
    if not token:
        raise HTTPException(status_code=401, detail="missing backend token (log in to the app first)")
    if not req.message.strip():
        raise HTTPException(status_code=400, detail="message must not be empty")
    try:
        out = await run_chat(app.state.backend, token, req.message, session_id=req.session_id)
    except BackendError as exc:
        raise HTTPException(status_code=exc.status, detail=exc.message)
    except OpencodeError as exc:
        raise HTTPException(status_code=exc.status if exc.status != 500 else 502, detail=exc.message)
    except RuntimeError as exc:
        raise HTTPException(status_code=502, detail=str(exc))
    return ChatResponse(reply=out["reply"])


def _bearer(authorization: str) -> str:
    if authorization.lower().startswith("bearer "):
        return authorization[7:].strip()
    return ""
