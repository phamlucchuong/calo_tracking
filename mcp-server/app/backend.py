"""Thin async client for the Go backend API.

Every call takes the end user's backend JWT (from the app login) and
forwards it as a Bearer token, so all backend ownership rules apply.
"""

from typing import Any

import httpx

from .config import BACKEND_URL


class BackendError(Exception):
    def __init__(self, status: int, message: str):
        super().__init__(message)
        self.status = status
        self.message = message


class BackendClient:
    def __init__(self, base_url: str = BACKEND_URL, transport: httpx.BaseTransport | None = None):
        self._client = httpx.AsyncClient(base_url=base_url.rstrip("/"), transport=transport, timeout=30.0)

    async def close(self) -> None:
        await self._client.aclose()

    def _headers(self, token: str) -> dict[str, str]:
        return {"Authorization": f"Bearer {token}"}

    async def _request(self, method: str, path: str, token: str, **kwargs: Any) -> Any:
        if not token:
            raise BackendError(401, "missing backend token (log in to the app first)")
        resp = await self._client.request(method, path, headers=self._headers(token), **kwargs)
        try:
            body = resp.json()
        except ValueError:
            raise BackendError(resp.status_code, f"backend returned HTTP {resp.status_code}")
        if resp.status_code >= 400:
            err = body.get("error") if isinstance(body, dict) else None
            message = err.get("message") if isinstance(err, dict) else f"backend returned HTTP {resp.status_code}"
            raise BackendError(resp.status_code, str(message))
        if isinstance(body, dict) and "data" in body:
            return body["data"]
        return body

    def get(self, path: str, token: str, **kwargs: Any):
        return self._request("GET", path, token, **kwargs)

    def post(self, path: str, token: str, **kwargs: Any):
        return self._request("POST", path, token, **kwargs)

    def put(self, path: str, token: str, **kwargs: Any):
        return self._request("PUT", path, token, **kwargs)

    def delete(self, path: str, token: str, **kwargs: Any):
        return self._request("DELETE", path, token, **kwargs)
