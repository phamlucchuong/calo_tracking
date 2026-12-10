# Calo Tracking MCP Server + Agent brain

Python (FastAPI) service that exposes the calo-tracking base domain as MCP
tools and answers natural-language requests through an OpenCode Go LLM.

## What it provides

- **MCP endpoint** `POST /mcp` (streamable HTTP): base tools covering
  users (`list/get`) and telegram (`create-link-code/get-account/unlink`).
  Every tool takes the user's backend JWT as `token` and forwards it as
  `Authorization: Bearer`, so all backend ownership rules still apply.
  Domain tools (food/meal/weight/...) sẽ được thêm vào `app/tools.py`
  theo pattern `core_*` khi backend có endpoint tương ứng.
- **Agent endpoint** `POST /chat {message, token, session_id?}`: runs one
  agentic turn against the OpenCode Go Chat Completions API with an
  OpenAI-style tool loop executed in-process. The backend JWT is bound in
  tool closures per request, so the model never sees it.
- **GET /health**: self status plus a best-effort backend probe.

The LLM needs `OPENCODE_API_KEY` (`oc_sk_...` Bearer token). Get it via
`opencode auth export` (integration `opencode-go`, type `key`) or create a
personal/service API key in OpenCode Console. Each request also sends a
stable `x-opencode-session` id (pass `session_id`, or one is generated) plus
a dedicated `User-Agent`, as OpenCode Go requires for routing/prompt cache.

## Run locally

```bash
cd mcp-server
python3 -m venv .venv && .venv/bin/pip install -e ".[dev]"
cp .env.example .env   # set BACKEND_URL + OPENCODE_API_KEY
BACKEND_URL=http://localhost:8080 OPENCODE_API_KEY=oc_sk_... .venv/bin/uvicorn app.main:app --port 8001
```

Backend must be running (`npm run dev:backend`). Log in via the app to get a JWT,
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
docker run -p 8001:8001 -e BACKEND_URL=http://host.docker.internal:8080 -e OPENCODE_API_KEY=oc_sk_... calo-tracking-mcp
```

## Notes / follow-ups

- The Telegram bot calls the Go backend directly today; routing it
  through `/chat` needs a bot-to-JWT exchange (link code currently only
  maps Telegram IDs, it does not mint JWTs).
- `/chat` accepts an optional `session_id` for stable `x-opencode-session`
  routing, but keeps no server-side history yet; send full context or add
  session storage when multi-turn conversations are needed.
