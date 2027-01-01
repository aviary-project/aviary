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

// A program that sends the agent a message with the A2A SDK and prints the reply, as
// docs/src/content/docs/build/call-an-agent.md explains it. Only links to the API get the
// key: others come from the agent.
export function python(address: string): string {
  const client =
    'httpx.AsyncClient(timeout=None, headers={"Authorization": f"Bearer {TOKEN}"})';
  return [
    "import asyncio, httpx",
    "from a2a.client import ClientConfig, create_client",
    "from a2a.helpers import get_stream_response_text, new_text_message",
    "from a2a.types import Role, SendMessageRequest",
    "",
    "# A long text comes as a preview, a notice and a link to the whole text.",
    "async def whole(http, parts):",
    "    texts = []",
    "    for part in parts:",
    `        if part.url.startswith("${new URL(address).origin}/") and part.media_type == "text/plain":`,
    "            response = await http.get(part.url)",
    "            response.raise_for_status()",
    '            texts[-2:] = ["\\n\\n" + response.text]',
    "        else:",
    "            texts.append(part.text)",
    '    return "".join(texts)',
    "",
    "async def main():",
    `    config = ClientConfig(httpx_client=${client})`,
    '    reply = ""',
    `    async with await create_client("${address}", config) as agent:`,
    '        message = new_text_message("Hello", role=Role.ROLE_USER)',
    "        async for event in agent.send_message(SendMessageRequest(message=message)):",
    "            text = get_stream_response_text(event)",
    '            if event.HasField("artifact_update"):',
    "                reply = reply + text if event.artifact_update.append else text",
    "                if event.artifact_update.last_chunk:",
    "                    reply = await whole(config.httpx_client, event.artifact_update.artifact.parts)",
    "            elif text:",
    "                print(text)",
    "    print(reply)",
    "",
    "asyncio.run(main())",
  ].join("\n");
}
