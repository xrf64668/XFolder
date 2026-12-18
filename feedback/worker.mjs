const issues = "https://api.github.com/repos/xrf64668/XFolder/issues";
const maxBytes = 64 * 1024;

function reply(status, data = {}) {
  return Response.json(data, { status, headers: { "Cache-Control": "no-store" } });
}

// Bound streamed requests too, even when Content-Length is absent.
async function readInput(request) {
  if (Number(request.headers.get("content-length")) > maxBytes) return null;
  const reader = request.body?.getReader();
  if (!reader) return null;
  const bytes = new Uint8Array(maxBytes);
  let offset = 0;
  for (;;) {
    const { done, value } = await reader.read();
    if (done) break;
    if (offset + value.length > maxBytes) {
      await reader.cancel();
      return null;
    }
    bytes.set(value, offset);
    offset += value.length;
  }
  return JSON.parse(new TextDecoder("utf-8", { fatal: true }).decode(bytes.subarray(0, offset)));
}

function issueFrom(input) {
  if (!input || typeof input !== "object" ||
      Object.keys(input).some(k => !["category", "title", "body", "environment"].includes(k))) return;
  const { category, title, body, environment = "" } = input;
  if (category !== "problem" && category !== "suggestion") return;
  if (typeof title !== "string" || !title.trim() || [...title].length > 120 || /[\p{Cc}\p{Cf}\p{Zl}\p{Zp}]/u.test(title)) return;
  if (typeof body !== "string" || !body.trim() || [...body].length > 8000 || body.includes("\0")) return;
  if (typeof environment !== "string" || (environment &&
      !/^XFolder \d{1,5}\.\d{1,5}\.\d{1,5} · (macOS|Windows|Linux) · (arm64|amd64)$/.test(environment))) return;

  // Untrusted text is published under the service account. Keep Markdown,
  // mentions, remote images and slash commands inert in a literal block.
  const description = body.trim().replace(/\r\n?|[\u2028\u2029]/g, "\n").replace(/^/gm, "    ");
  const prefix = category === "problem" ? "【问题】" : "【建议】";
  return {
    title: prefix + title.trim().replaceAll("@", "＠"),
    body: "来自 XFolder 的免登录反馈\n\n" + description + (environment ? "\n\n---\n" + environment : ""),
  };
}

export default {
  async fetch(request, env) {
    const path = new URL(request.url).pathname;
    const ready = Boolean(env.GITHUB_TOKEN?.trim() && env.BY_IP && env.BY_LOCATION);
    if (path === "/health" && request.method === "GET") return reply(ready ? 200 : 503, { ready });
    if (path !== "/feedback") return reply(404);
    if (request.method !== "POST") return reply(405);
    if (!ready) return reply(503);
    if (request.headers.has("origin") || request.headers.has("authorization")) return reply(403);
    if (request.headers.get("content-type")?.split(";")[0].trim().toLowerCase() !== "application/json") return reply(415);

    const ip = request.headers.get("cf-connecting-ip");
    if (!ip) return reply(403);
    try {
      if (!(await env.BY_IP.limit({ key: ip })).success) return reply(429);
    } catch {
      return reply(503);
    }
    let issue;
    try {
      issue = issueFrom(await readInput(request));
    } catch {
      return reply(400);
    }
    if (!issue) return reply(400);
    try {
      if (!(await env.BY_LOCATION.limit({ key: "xfolder" })).success) return reply(429);
    } catch {
      return reply(503);
    }

    try {
      const response = await fetch(issues, {
        method: "POST", redirect: "manual", signal: AbortSignal.timeout(15000),
        headers: {
          "User-Agent": "XFolder-Feedback",
          "Content-Type": "application/json",
          "Accept": "application/vnd.github+json",
          "X-GitHub-Api-Version": "2022-11-28",
          "Authorization": "Bearer " + env.GITHUB_TOKEN.trim(),
        },
        body: JSON.stringify(issue),
      });
      if (response.status === 429 || response.status === 403 && response.headers.get("x-ratelimit-remaining") === "0") return reply(429);
      if ([401, 403, 404, 410].includes(response.status)) return reply(503);
      if (response.status === 422) return reply(422);
      if (response.status !== 201) return reply(502);
      const { number } = await response.json();
      if (Number.isSafeInteger(number) && number > 0) return reply(201, { number });
    } catch {
      // A timeout does not prove the issue was not created. Never retry POST.
    }
    return reply(502);
  },
};
