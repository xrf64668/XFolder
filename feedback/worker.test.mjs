import test from "node:test";
import assert from "node:assert/strict";
import worker from "./worker.mjs";

const input = { category: "problem", title: "操作 @someone", body: "第一行\r\n@user\n\n![x](https://example.org/)\n/command" };
const allow = { limit: async () => ({ success: true }) };
const deny = { limit: async () => ({ success: false }) };
const bindings = { GITHUB_TOKEN: "test-only", BY_IP: allow, BY_LOCATION: allow };

function send(data, config = {}, headers = {}) {
  return worker.fetch(new Request("https://example.org/feedback", {
    method: "POST",
    headers: { "cf-connecting-ip": "192.0.2.1", "content-type": "application/json", ...headers },
    body: typeof data === "string" ? data : JSON.stringify(data),
  }), { ...bindings, ...config });
}

test("only issue text reaches the fixed GitHub repository", async t => {
  const github = t.mock.method(globalThis, "fetch", async (url, options) => {
    assert.equal(url, "https://api.github.com/repos/xrf64668/XFolder/issues");
    assert.equal(options.method, "POST");
    assert.equal(options.redirect, "manual");
    assert.equal(options.headers.Authorization, "Bearer test-only");
    return Response.json({ number: 52, private: "secret" }, { status: 201 });
  });
  for (const category of ["problem", "suggestion"]) {
    const environment = category === "suggestion" ? "XFolder 0.7.73 · macOS · arm64" : undefined;
    const response = await send({ ...input, category, environment });
    assert.equal(response.status, 201);
    assert.deepEqual(await response.json(), { number: 52 });
    const payload = JSON.parse(github.mock.calls.at(-1).arguments[1].body);
    assert.deepEqual(payload, {
      title: (environment ? "【建议】" : "【问题】") + "操作 ＠someone",
      body: "来自 XFolder 的免登录反馈\n\n    第一行\n    @user\n    \n    ![x](https://example.org/)\n    /command" +
        (environment ? "\n\n---\n" + environment : ""),
    });
  }
  assert.equal(github.mock.callCount(), 2);
});

test("reject invalid, oversized, unauthenticated bindings and rate-limited requests before GitHub", async t => {
  const github = t.mock.method(globalThis, "fetch", async () => { throw Error("unexpected"); });
  for (const data of ["{", "a".repeat(65537), null, {}, { ...input, category: "other" },
    { ...input, title: "\n" }, { ...input, title: "文".repeat(121) }, { ...input, body: "a".repeat(8001) },
    { ...input, environment: "@attacker" }, { ...input, labels: ["admin"] }, { ...input, token: "test" }]) {
    assert.equal((await send(data)).status, 400);
  }
  assert.equal((await send(input, {}, { origin: "https://example.org" })).status, 403);
  assert.equal((await send(input, {}, { "content-type": "text/plain" })).status, 415);
  assert.equal((await send(input, { GITHUB_TOKEN: "" })).status, 503);
  assert.equal((await send(input, { BY_IP: null })).status, 503);
  assert.equal((await send(input, { BY_IP: deny })).status, 429);
  assert.equal((await send(input, { BY_LOCATION: deny })).status, 429);
  const health = new Request("https://example.org/health");
  assert.deepEqual(await (await worker.fetch(health, bindings)).json(), { ready: true });
  assert.equal((await worker.fetch(health, {})).status, 503);
  assert.equal(github.mock.callCount(), 0);
});

test("no retries, secrets or upstream details on failures", async t => {
  const github = t.mock.method(globalThis, "fetch", async () => { throw Error("test-only"); });
  assert.equal((await send(input)).status, 502);
  for (const [status, expected] of [[201, 502], [401, 503], [403, 503], [422, 422], [429, 429], [500, 502]]) {
    github.mock.mockImplementation(async () => new Response("test-only", { status }));
    const response = await send(input);
    assert.equal(response.status, expected);
    assert.deepEqual(await response.json(), {});
  }
  assert.equal(github.mock.callCount(), 7);
});
