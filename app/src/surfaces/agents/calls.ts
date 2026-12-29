// The command that sends the agent a message.
export function curl(address: string, messageId?: string): string {
  const id = messageId ?? `'"\${MESSAGE_ID:?Set MESSAGE_ID first}"'`;
  return [
    `curl ${address}/message:send \\`,
    '  -H "Authorization: Bearer $TOKEN" \\',
    "  -H 'Content-Type: application/json' \\",
    "  -H 'A2A-Version: 1.0' \\",
    `  -d '{"message": {`,
    `    "messageId": "${id}",`,
    '    "role": "ROLE_USER",',
    '    "parts": [{"text": "Hello"}]',
    "  }}'",
  ].join("\n");
}

// A program that sends the agent a message with the A2A SDK.
export function python(address: string): string {
  const client =
    'httpx.AsyncClient(timeout=None, headers={"Authorization": f"Bearer {TOKEN}"})';
  return [
    "import asyncio, httpx",
    "from a2a.client import ClientConfig, create_client",
    "from a2a.helpers import get_stream_response_text, new_text_message",
    "from a2a.types import Role, SendMessageRequest",
    "",
    "async def main():",
    `    config = ClientConfig(httpx_client=${client})`,
    `    async with await create_client("${address}", config) as agent:`,
    '        message = new_text_message("Hello", role=Role.ROLE_USER)',
    "        async for event in agent.send_message(SendMessageRequest(message=message)):",
    '            print(get_stream_response_text(event), end="", flush=True)',
    "",
    "asyncio.run(main())",
  ].join("\n");
}
