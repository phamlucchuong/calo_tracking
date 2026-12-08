"""Runtime configuration from environment variables."""

import os


def _get(name: str, default: str) -> str:
    return os.environ.get(name, default)


BACKEND_URL = _get("BACKEND_URL", "http://localhost:8080").rstrip("/")
HOST = _get("HOST", "0.0.0.0")
PORT = int(_get("PORT", "8001"))
AGENT_MODEL = os.environ.get("AGENT_MODEL") or None
AGENT_MAX_TURNS = int(_get("AGENT_MAX_TURNS", "10"))
