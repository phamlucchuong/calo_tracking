# Calo Tracking MCP Server + Claude Agent brain

Python (FastAPI) service that exposes the calo-tracking base domain as MCP
tools and answers natural-language requests through Claude Agent SDK.

## What it provides

- **MCP endpoint** `POST /mcp` (streamable HTTP): base tools covering
  users (`list/get`) and telegram (`create-link-code/get-account/unlink`).
  Every tool takes the user's backend JWT as `token` and forwards it as
  `Authorization: Bearer`, so all backend ownership rules still apply.
  Domain tools (food/meal/weight/...) sẽ được thêm vào `app/tools.py`
  theo pattern `core_*` khi backend có endpoint tương ứng.
- **Agent endpoint** `POST /chat {message, token}`: runs one Claude Agent
  turn with an in-process MCP tool server. The token is bound in tool
  closures per request, so the model never sees it.
- **GET /health**: self status plus a best-effort backend probe.

The agent needs `ANTHROPIC_API_KEY` and the `claude` CLI
(`npm i -g @anthropic-ai/claude-code`), same as Claude Agent SDK requires.

## Run locally

```bash
cd mcp-server
python3 -m venv .venv && .venv/bin/pip install -e ".[dev]"
cp .env.example .env   # set BACKEND_URL + ANTHROPIC_API_KEY
BACKEND_URL=http://localhost:8080 .venv/bin/uvicorn app.main:app --port 8001
```

Backend must be running (`make run-be`). Log in via the app to get a JWT,
then:

```bash
curl -X POST localhost:8001/chat \
  -H 'Content-Type: application/json' \
  -d '{"message": "Telegram của tôi đã liên kết chưa?", "token": "<JWT>"}'
```

## Test

```bash
.venv/bin/python -m pytest -q
```

## Docker

```bash
docker build -t calo-tracking-mcp ./mcp-server
docker run -p 8001:8001 -e BACKEND_URL=http://host.docker.internal:8080 calo-tracking-mcp
```

## Notes / follow-ups

- The Telegram bot calls the Go backend directly today; routing it
  through `/chat` needs a bot-to-JWT exchange (link code currently only
  maps Telegram IDs, it does not mint JWTs).
- `/chat` is single-turn (no `session_id` passthrough yet); add it when
  multi-turn conversations are needed.
