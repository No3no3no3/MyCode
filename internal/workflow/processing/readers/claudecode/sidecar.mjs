import { getSessionMessages, listSessions } from "@anthropic-ai/claude-agent-sdk";

const chunks = [];
for await (const chunk of process.stdin) chunks.push(chunk);

try {
  const request = JSON.parse(Buffer.concat(chunks).toString("utf8"));
  const options = request.projectDir ? { dir: request.projectDir } : {};

  if (request.operation === "list_sessions") {
    const sessions = await listSessions(options);
    write({ sessions: sessions.map(normalizeSession) });
  } else if (request.operation === "get_session_messages") {
    if (!request.sessionId) throw new Error("sessionId is required");
    const messages = await getSessionMessages(request.sessionId, options);
    write({ messages: messages.map(normalizeMessage) });
  } else {
    throw new Error(`unsupported operation ${JSON.stringify(request.operation)}`);
  }
} catch (error) {
  process.stderr.write(error instanceof Error ? error.message : String(error));
  process.exitCode = 1;
}

function normalizeSession(session) {
  return {
    id: session.sessionId,
    summary: session.summary ?? "",
    customTitle: session.customTitle ?? "",
    firstPrompt: session.firstPrompt ?? "",
    createdAt: toISO(session.createdAt),
    lastModified: toISO(session.lastModified),
  };
}

function normalizeMessage(message) {
  const content = message.message?.content;
  return {
    type: message.type,
    uuid: message.uuid,
    parentToolUseId: message.parent_tool_use_id ?? message.parentToolUseId ?? "",
    message: {
      role: message.message?.role ?? message.type,
      content: typeof content === "string"
        ? [{ type: "text", text: content }]
        : Array.isArray(content) ? content : [],
    },
  };
}

function toISO(value) {
  if (value === undefined || value === null) return "0001-01-01T00:00:00Z";
  return new Date(value).toISOString();
}

function write(value) {
  process.stdout.write(JSON.stringify(value));
}
