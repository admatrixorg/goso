#!/usr/bin/env node
// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.
//
// simulate-goclaw.mjs seeds a GoClaw-shaped dataset into a GOSO gateway so the
// Control Plane can be exercised with realistic volume (agents, sessions,
// messages, vault docs, KG, cron, memories).
//
// Usage:
//   node scripts/simulate-goclaw.mjs --base http://127.0.0.1:18089 --source auto --scale 1 --db /tmp/x/goso.db --report /tmp/sim.json
//
// With --db the seed writes straight to the target SQLite file (deterministic
// ids, INSERT OR IGNORE, one transaction) and is idempotent. Without --db it
// seeds agents through the gateway HTTP API only, because messages, vault, KG
// and cron have no create endpoints on HEAD.

import { execFileSync } from "node:child_process";
import { readFileSync, writeFileSync, mkdirSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const HERE = dirname(fileURLToPath(import.meta.url));
const FIXTURE = join(HERE, "fixtures", "goclaw-sample.json");
const PSQL = "/usr/local/bin/docker";
const PG_DSN = "postgresql://mqglobal@host.docker.internal:5432/goclaw?sslmode=disable";
const TENANT = "default";

function parseArgs(argv) {
  const out = { base: "http://127.0.0.1:18089", source: "auto", scale: 1, db: "", report: "", dryRun: false };
  for (let i = 0; i < argv.length; i++) {
    const a = argv[i];
    if (a === "--base") out.base = argv[++i];
    else if (a === "--source") out.source = argv[++i];
    else if (a === "--scale") out.scale = Math.max(1, Number(argv[++i]) || 1);
    else if (a === "--db") out.db = argv[++i];
    else if (a === "--report") out.report = argv[++i];
    else if (a === "--dry-run") out.dryRun = true;
    else if (a === "--help" || a === "-h") {
      console.log("usage: simulate-goclaw.mjs [--base URL] [--source auto|fixture] [--scale N] [--db PATH] [--report PATH] [--dry-run]");
      process.exit(0);
    }
  }
  return out;
}

function pgRows(sql) {
  const out = execFileSync(PSQL, ["exec", "mos-test-pg", "psql", PG_DSN, "-tAc", sql], {
    encoding: "utf8",
    timeout: 20000,
    stdio: ["ignore", "pipe", "ignore"],
  });
  return out.split("\n").map((l) => l.trim()).filter(Boolean);
}

function readPostgres() {
  const agents = pgRows("select coalesce(agent_key,''),coalesce(display_name,''),coalesce(model,'') from agents order by created_at desc limit 12")
    .map((l) => l.split("|"));
  const vault = pgRows("select coalesce(title,'') from vault_documents order by created_at desc limit 10")
    .map((l) => l).filter(Boolean);
  const kg = pgRows("select coalesce(name,'') from kg_entities order by created_at desc limit 10")
    .map((l) => [l, "entity"]);
  if (!agents.length) throw new Error("no agents in goclaw postgres");
  return { agents, vault, kg };
}

function loadSource(opts) {
  const base = JSON.parse(readFileSync(FIXTURE, "utf8"));
  if (opts.source === "fixture") return { dataset: base, source: "fixture" };
  try {
    const pg = readPostgres();
    const agents = base.agents.map((a, i) => {
      const row = pg.agents[i % pg.agents.length];
      return {
        ...a,
        display_name: row[1] || a.display_name,
        model: row[2] || a.model,
        goclaw_agent_key: row[0] || "",
      };
    });
    const vault = base.vault.map((v, i) => ({
      ...v,
      title: pg.vault.length ? `${v.title} — ${pg.vault[i % pg.vault.length]}`.slice(0, 100) : v.title,
    }));
    const entities = base.kg.entities.map((e, i) => {
      const row = pg.kg[i % pg.kg.length] || [];
      return { ...e, name: row[0] || e.name, kind: row[1] || e.kind };
    });
    return {
      dataset: { ...base, agents, vault, kg: { ...base.kg, entities } },
      source: "postgres",
    };
  } catch {
    return { dataset: base, source: "fixture" };
  }
}

const esc = (v) => String(v ?? "").replace(/'/g, "''");
const q = (v) => `'${esc(v)}'`;

function nowIso(offsetMinutes = 0) {
  return new Date(Date.now() - offsetMinutes * 60000).toISOString();
}

// buildSeed returns {sql, expected} for the requested scale.
function buildSeed(ds, scale) {
  const agents = ds.agents.slice(0, Math.min(12 * scale, 60));
  const sessionsPerAgent = 3 * scale;
  const turns = 4;
  const vaultCount = Math.min(20 * scale, 60);
  const entityCount = Math.min(40 * scale, 120);
  const relCount = Math.min(40 * scale, 120);
  const cronCount = Math.min(10 * scale, 30);
  const memoryCount = Math.min(24 * scale, 60);

  const lines = ["BEGIN;"];
  const expected = { agents: 0, sessions: 0, messages: 0, vault: 0, kgEntities: 0, kgRelations: 0, cron: 0, memories: 0 };

  agents.forEach((a, ai) => {
    const key = (a.agent_key || `sim-agent-${ai}`).startsWith("sim-") ? a.agent_key || `sim-agent-${ai}` : `sim-${a.agent_key || ai}`;
    const id = `sim-agent-${ai}`;
    lines.push(
      `INSERT OR IGNORE INTO agents (id, agent_key, display_name, model, llm_provider, created_at, tenant_id, enabled, updated_at, instructions) VALUES (` +
        `${q(id)}, ${q(key)}, ${q(a.display_name)}, ${q(a.model || "")}, '', ${q(nowIso(ai))}, ${q(TENANT)}, 1, ${q(nowIso(ai))}, ${q(a.instructions || "")});`,
    );
    expected.agents++;
    for (let s = 0; s < sessionsPerAgent; s++) {
      const sid = `sim-sess-${ai}-${s}`;
      const label = `agent:${id}:ws:direct:sim-${s}`;
      lines.push(
        `INSERT OR IGNORE INTO sessions (id, agent_id, label, created_at, tenant_id) VALUES (${q(sid)}, ${q(id)}, ${q(label)}, ${q(nowIso(600 + ai * 5 + s))}, ${q(TENANT)});`,
      );
      expected.sessions++;
      for (let t = 0; t < turns; t++) {
        const conv = ds.conversations[(ai + s + t) % ds.conversations.length];
        const role = t % 2 === 0 ? "user" : "assistant";
        const content = role === "user" ? conv.q : conv.a;
        const mid = `sim-msg-${ai}-${s}-${t}`;
        const createdAt = nowIso(500 - (ai * 5 + s) * 2 - t);
        lines.push(
          `INSERT OR IGNORE INTO messages (id, session_id, role, content, created_at, agent_id, model, provider) VALUES (` +
            `${q(mid)}, ${q(sid)}, ${q(role)}, ${q(content)}, ${q(createdAt)}, ${q(id)}, ${q(a.model || "")}, 'router9');`,
        );
        expected.messages++;
      }
    }
  });

  for (let i = 0; i < vaultCount; i++) {
    const v = ds.vault[i % ds.vault.length];
    const idx = i + 1;
    const id = `sim-vault-${idx}`;
    const path = `sim/${v.path.replace(/^sim\//, "").replace(/\.md$/, "")}-${idx}.md`;
    lines.push(
      `INSERT OR IGNORE INTO vault_docs (id, title, path, sha256, mtime, body, tenant_id) VALUES (` +
        `${q(id)}, ${q(v.title)}, ${q(path)}, ${q("simsha" + idx)}, ${q(nowIso(90 + idx))}, ${q(v.body)}, ${q(TENANT)});`,
    );
    expected.vault++;
  }

  const idByName = new Map();
  for (let i = 0; i < entityCount; i++) {
    const e = ds.kg.entities[i % ds.kg.entities.length];
    const idx = i + 1;
    const id = `sim-entity-${idx}`;
    idByName.set(`${e.name}#${i}`, id);
    lines.push(
      `INSERT OR IGNORE INTO kg_entities (id, tenant_id, name, kind, body, valid_from, created_at, provenance) VALUES (` +
        `${q(id)}, ${q(TENANT)}, ${q(e.name)}, ${q(e.kind)}, ${q(e.body)}, ${q(nowIso(120 + idx))}, ${q(nowIso(120 + idx))}, 'sim');`,
    );
    expected.kgEntities++;
  }
  for (let i = 0; i < relCount; i++) {
    const r = ds.kg.relations[i % ds.kg.relations.length];
    const fromId = idByName.get(`${r.from}#${i % entityCount}`) || idByName.get(`${r.from}#0`) || "sim-entity-1";
    const toId = idByName.get(`${r.to}#${(i + 1) % entityCount}`) || idByName.get(`${r.to}#1`) || "sim-entity-2";
    const id = `sim-rel-${i + 1}`;
    lines.push(
      `INSERT OR IGNORE INTO kg_relations (id, tenant_id, from_id, to_id, rel, body, valid_from, provenance) VALUES (` +
        `${q(id)}, ${q(TENANT)}, ${q(fromId)}, ${q(toId)}, ${q(r.rel)}, ${q(r.body)}, ${q(nowIso(100 + i))}, 'sim');`,
    );
    expected.kgRelations++;
  }

  const firstSession = "sim-sess-0-0";
  for (let i = 0; i < cronCount; i++) {
    const c = ds.cron[i % ds.cron.length];
    lines.push(
      `INSERT OR IGNORE INTO cron_jobs (id, spec, session_id, message, enabled, tenant_id) VALUES (` +
        `${q(`sim-cron-${i + 1}`)}, ${q(c.spec)}, ${q(firstSession)}, ${q(c.message)}, 1, ${q(TENANT)});`,
    );
    expected.cron++;
  }
  for (let i = 0; i < memoryCount; i++) {
    const m = ds.memories[i % ds.memories.length];
    lines.push(
      `INSERT OR IGNORE INTO memories (id, session_id, kind, body, created_at, tenant_id) VALUES (` +
        `${q(`sim-mem-${i + 1}`)}, ${q(`sim-sess-${i % (agents.length || 1)}-0`)}, ${q(m.kind)}, ${q(m.body)}, ${q(nowIso(80 + i))}, ${q(TENANT)});`,
    );
    expected.memories++;
  }
  lines.push("COMMIT;");
  return { sql: lines.join("\n"), expected };
}

function sqlite(db, sql) {
  return execFileSync("/usr/bin/sqlite3", [db], { input: sql, encoding: "utf8", timeout: 60000 });
}

function countSim(db) {
  const sql =
    "select " +
    [
      "(select count(*) from agents where agent_key like 'sim-%')",
      "(select count(*) from sessions where id like 'sim-%')",
      "(select count(*) from messages where id like 'sim-%')",
      "(select count(*) from vault_docs where id like 'sim-%')",
      "(select count(*) from kg_entities where id like 'sim-%')",
      "(select count(*) from kg_relations where id like 'sim-%')",
      "(select count(*) from cron_jobs where id like 'sim-%')",
      "(select count(*) from memories where id like 'sim-%')",
    ].join("||'|'||");
  const parts = sqlite(db, sql).trim().split("|").map((n) => Number(n) || 0);
  const [agents, sessions, messages, vault, kgEntities, kgRelations, cron, memories] = parts;
  return { agents, sessions, messages, vault, kgEntities, kgRelations, cron, memories };
}

async function apiSeed(base, ds, scale) {
  const agents = ds.agents.slice(0, Math.min(12 * scale, 60));
  const existing = await (await fetch(`${base}/api/agents`)).json().catch(() => ({ agents: [] }));
  const keys = new Set((existing.agents || []).map((a) => a.agent_key));
  const created = { agents: 0 };
  const skipped = { agents: 0 };
  for (const a of agents) {
    const key = (a.agent_key || "").startsWith("sim-") ? a.agent_key : `sim-${a.agent_key}`;
    if (keys.has(key)) {
      skipped.agents++;
      continue;
    }
    const res = await fetch(`${base}/api/agents`, {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ agent_key: key, display_name: a.display_name, model: a.model, instructions: a.instructions, enabled: true }),
    });
    if (!res.ok) throw new Error(`create agent ${key}: HTTP ${res.status}`);
    created.agents++;
  }
  return { created, skipped, note: "HTTP API only seeds agents; pass --db for sessions/messages/vault/KG/cron" };
}

async function main() {
  const opts = parseArgs(process.argv.slice(2));
  const { dataset, source } = loadSource(opts);
  const { sql, expected } = buildSeed(dataset, opts.scale);
  const report = { at: new Date().toISOString(), source, base: opts.base, db: opts.db || null, scale: opts.scale, dryRun: opts.dryRun };

  if (opts.db) {
    const before = countSim(opts.db);
    if (opts.dryRun) {
      report.created = { agents: 0, sessions: 0, messages: 0, vault: 0, kgEntities: 0, kgRelations: 0, cron: 0, memories: 0 };
      report.skipped = expected;
      report.expected = expected;
    } else {
      sqlite(opts.db, sql);
      const after = countSim(opts.db);
      const created = {};
      const skipped = {};
      for (const k of Object.keys(expected)) {
        created[k] = Math.max(0, after[k] - before[k]);
        skipped[k] = expected[k] - created[k];
      }
      report.created = created;
      report.skipped = skipped;
      report.totals = after;
    }
  } else {
    const seeded = await apiSeed(opts.base, dataset, opts.scale);
    report.created = seeded.created;
    report.skipped = seeded.skipped;
    report.note = seeded.note;
  }

  if (opts.report) {
    mkdirSync(dirname(opts.report), { recursive: true });
    writeFileSync(opts.report, JSON.stringify(report, null, 2) + "\n");
  }
  console.log(JSON.stringify(report, null, 2));
  const failed = Object.values(report.created.sessions || {}).length ? false : false;
  process.exit(failed ? 1 : 0);
}

main().catch((err) => {
  console.error("simulate-goclaw failed:", err.message);
  process.exit(1);
});
