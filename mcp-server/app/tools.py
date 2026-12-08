"""Calo-tracking base tools.

Core functions talk to the Go backend and are shared by two surfaces:
- the FastAPI-mounted MCP server below (external MCP clients), where the
  backend JWT travels as an explicit ``token`` argument;
- the Claude Agent brain in agent.py, which binds the token in a closure
  per chat request so the model never sees it.

Domain tools (food, meal, weight, ...) sẽ được thêm vào đây khi backend
calo-tracking có endpoint tương ứng — giữ nguyên pattern core_* + register.
"""

from typing import Any

from mcp.server.mcpserver import MCPServer

from .backend import BackendClient

mcp = MCPServer("calo-tracking")


def _params(**kwargs: Any) -> dict[str, Any]:
    return {k: v for k, v in kwargs.items() if v is not None}


TOKEN_DESC = "Backend JWT from the app login (Authorization Bearer token)."


# ---------------------------------------------------------------- users
async def core_list_users(client: BackendClient, token: str, page: int = 1, page_size: int = 20) -> Any:
    return await client.get("/api/v1/users", token, params={"page": page, "page_size": page_size})


async def core_get_user(client: BackendClient, token: str, user_id: str) -> Any:
    return await client.get(f"/api/v1/users/{user_id}", token)


# ---------------------------------------------------------------- telegram (base)
async def core_create_telegram_link_code(client: BackendClient, token: str) -> Any:
    return await client.post("/api/v1/telegram/link-code", token)


async def core_get_telegram_account(client: BackendClient, token: str) -> Any:
    return await client.get("/api/v1/telegram/account", token)


async def core_unlink_telegram(client: BackendClient, token: str) -> Any:
    return await client.delete("/api/v1/telegram/account", token)


# ------------------------------------------------------- MCP registration
def register_tools(server: MCPServer, client: BackendClient) -> MCPServer:
    """Expose the core functions as MCP tools (token travels per call)."""

    @server.tool()
    async def list_users(token: str, page: int = 1, page_size: int = 20) -> dict:
        """List users (paginated). token is the backend JWT from the app login."""
        return await core_list_users(client, token, page, page_size)

    @server.tool()
    async def get_user(token: str, user_id: str) -> dict:
        """Get one user by ID."""
        return await core_get_user(client, token, user_id)

    @server.tool()
    async def create_telegram_link_code(token: str) -> dict:
        """Create a short-lived code to link a Telegram account (valid 10 minutes)."""
        return await core_create_telegram_link_code(client, token)

    @server.tool()
    async def get_telegram_account(token: str) -> dict:
        """Get the linked Telegram account, if any."""
        return await core_get_telegram_account(client, token)

    @server.tool()
    async def unlink_telegram(token: str) -> dict:
        """Unlink the Telegram account from the current user."""
        return await core_unlink_telegram(client, token)

    return server
