#!/usr/bin/env node
// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.
//
// SPEC 185 E2E: drives the Control Plane like a person would (skip onboarding,
// open the agent list, open a chat, send a message) against a seeded test
// gateway, then reports machine-checkable gates. goqc is run separately on the
// same Chrome (CDP) for the visual QC verdict.
//
// Prereqs (the runner prints them when missing):
//   gateway: /tmp/spec185/goso-gateway on 127.0.0.1:18089 with
//            GOSO_ENV=test GOSO_E2E_SCRIPTED=1 GOSO_E2E_DELAY_MS=2500 GOSO_DEV_MODE=1
//   UI:      Vite control-plane on http://127.0.0.1:3003 with VITE_BACKEND_PORT=18089
//   Chrome:  --headless=new --remote-debugging-port=9333
//   data:    node scripts/simulate-goclaw.mjs --source auto --db <gateway db>
//
// Usage: node scripts/e2e-spec185.mjs [--base http://127.0.0.1:18089] [--ui http://127.0.0.1:3003] [--cdp http://127.0.0.1:9333] [--out /tmp/spec185/e2e]

import { createRequire } from "node:module";
import { mkdirSync, writeFileSync } from "node:fs";

const require = createRequire(import.meta.url);
let chromium;
try {
  ({ chromium } = require("playwright"));
} catch {
  console.error("playwright module not found. Run: NODE_PATH=<npx cache>/node_modules node scripts/e2e-spec185.mjs");
  process.exit(2);
}

function args(argv) {
  const out = { base: "http://127.0.0.1:18089", ui: "http://127.0.0.1:3003", cdp: "http://127.0.0.1:9333", out: "/tmp/spec185/e2e" };
  for (let i = 0; i < argv.length; i++) {
    if (argv[i] === "--base") out.base = argv[++i];
    else if (argv[i] === "--ui") out.ui = argv[++i];
    else if (argv[i] === "--cdp") out.cdp = argv[++i];
    else if (argv[i] === "--out") out.out = argv[++i];
  }
  return out;
}

const opts = args(process.argv.slice(2));
mkdirSync(opts.out, { recursive: true });

async function getJSON(url) {
  const res = await fetch(url);
  if (!res.ok) throw new Error(`GET ${url} -> ${res.status}`);
  return res.json();
}

const health = await getJSON(`${opts.base}/healthz`).catch(() => null);
if (!health?.ok) {
  console.error(`gateway not healthy at ${opts.base}`);
  process.exit(2);
}
const agents = (await getJSON(`${opts.base}/api/agents`)).agents || [];
const simAgents = agents.filter((a) => (a.agent_key || "").startsWith("sim-"));
const target = simAgents[0];
if (!target) {
  console.error("no sim-* agents in gateway; run scripts/simulate-goclaw.mjs --db <db> first");
  process.exit(2);
}

const browser = await chromium.connectOverCDP(opts.cdp);
const ctx = browser.contexts()[0];
const page = ctx.pages()[0] || (await ctx.newPage());
const consoleErrors = [];
const failedRequests = [];
const badResponses = [];
page.on("console", (m) => { if (m.type() === "error") consoleErrors.push(m.text()); });
page.on("requestfailed", (r) => failedRequests.push(`${r.url()} :: ${r.failure()?.errorText || ""}`));
page.on("response", (r) => { if (r.status() >= 400 && r.url().startsWith(opts.base)) badResponses.push(`${r.status()} ${r.url()}`); });

const sessionKey = `agent:${target.id}:ws:direct:e2e-${Date.now()}`;
const gates = {};
const evidence = { base: opts.base, ui: opts.ui, sessionKey, agent: target.agent_key };

await page.goto(opts.ui + "/", { waitUntil: "domcontentloaded" });
await page.evaluate(() => {
  localStorage.setItem("goclaw:auth", JSON.stringify({ state: { token: "e2e", userId: "e2e-e2e", senderID: "e2e-device" }, version: 0 }));
  localStorage.setItem("goclaw:tenant_id", "default");
  localStorage.setItem("goclaw:tenant_hint", "default");
  localStorage.setItem("goclaw:setup_skipped:default:e2e-e2e", "1");
  localStorage.setItem("goclaw:language", "vi");
});

// 1. Agent list renders the seeded GoClaw-shaped dataset.
await page.goto(opts.ui + "/agents", { waitUntil: "networkidle" });
await page.waitForTimeout(2500);
let agentText = await page.evaluate(() => document.body.innerText);
gates.agentsListed = simAgents.filter((a) => agentText.includes(a.display_name)).length;
gates.agentsListedOk = gates.agentsListed >= Math.min(simAgents.length, 10);
await page.screenshot({ path: `${opts.out}/01-agents.png` });

// 2. Chat turn with a real tool call: the tool card must appear while running.
await page.goto(opts.ui + "/chat/" + encodeURIComponent(sessionKey), { waitUntil: "networkidle" });
await page.waitForTimeout(1500);
const textarea = page.locator("textarea").first();
gates.chatReady = (await textarea.count()) > 0;
if (gates.chatReady) {
  await textarea.click();
  await textarea.fill("mấy giờ rồi");
  await textarea.press("Enter");
  let sawTool = false;
  for (let i = 0; i < 40; i++) {
    const body = await page.evaluate(() => document.body.innerText);
    if (/datetime/i.test(body)) { sawTool = true; break; }
    await page.waitForTimeout(200);
  }
  gates.toolCardVisible = sawTool;
  if (sawTool) await page.screenshot({ path: `${opts.out}/02-tool-card.png` });
  let sawReply = false;
  for (let i = 0; i < 50; i++) {
    const body = await page.evaluate(() => document.body.innerText);
    if (/\bok\b/.test(body.split("mấy giờ rồi").pop() || "")) { sawReply = true; break; }
    await page.waitForTimeout(200);
  }
  gates.replyVisible = sawReply;
  await page.screenshot({ path: `${opts.out}/03-reply.png` });
}
agentText = await page.evaluate(() => document.body.innerText);
gates.wsConnected = /Đã kết nối|Connected/i.test(agentText);
gates.consoleErrors = [...new Set(consoleErrors)];
gates.consoleErrorsOk = gates.consoleErrors.length === 0;
gates.failedRequests = [...new Set(failedRequests)];
gates.badGatewayResponses = [...new Set(badResponses)];
gates.gatewayResponsesOk = gates.badGatewayResponses.length === 0;

const pass = gates.agentsListedOk && gates.chatReady && gates.toolCardVisible && gates.replyVisible && gates.gatewayResponsesOk;
const report = { at: new Date().toISOString(), spec: "185", pass, gates, evidence };
writeFileSync(`${opts.out}/report.json`, JSON.stringify(report, null, 2) + "\n");
console.log(JSON.stringify(report, null, 2));
await page.goto(opts.ui + "/chat/" + encodeURIComponent(sessionKey), { waitUntil: "networkidle" }).catch(() => {});
await browser.close();
process.exit(pass ? 0 : 1);
