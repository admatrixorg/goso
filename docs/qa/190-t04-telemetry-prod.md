# QA 190 — T04 telemetry deployed on VPS 2

> Ticket: T04 (SPEC 190). Image: `goso-full-gateway:2e9db4d` (commit `2e9db4d6bfa6d9b6baf738cc57a882790418c650`).
> Deployed: 2026-12-07 13:41 ICT. Host: VPS 2 (4 vCPU / 7,8 GB), Postgres `goso-full-pg`.
> Rollback: previous image `goso-full-gateway:9ddf71b`, recorded at `/opt/omni/goso-full/.rollback-gateway-image`.

## What was deployed

T04 (run timeline keeps the GoClaw shape) plus T12 (image label = commit). The deploy used a
compose override because `/opt/omni/goso-full/compose.yml` is root-owned:

~~~text
docker compose -f compose.yml -f ~/goso-override.yml up -d --no-build --no-deps gateway
~~~

## Verification

### Image provenance

~~~text
$ docker inspect -f '{{index .Config.Labels "org.opencontainers.image.revision"}}' goso-full-gateway
2e9db4d6bfa6d9b6baf738cc57a882790418c650
$ docker ps --filter name=goso-full-gateway --format '{{.Image}} {{.Status}}'
goso-full-gateway:2e9db4d Up (healthy)
$ curl -o /dev/null -w '%{http_code}' http://127.0.0.1:18090/healthz   → 200
$ curl -o /dev/null -w '%{http_code}' http://127.0.0.1:18090/readyz    → 200
~~~

### Backfill (`docker exec goso-full-gateway goso-backfill -verify`)

~~~json
{
  "vault_links_inserted": 0,
  "usage_rollups": 4406,
  "timeline_rows_enriched": 3870,
  "counts": {
    "channel_instances": 0,
    "embedding_cache": 41,
    "episodic_summaries": 1893,
    "hook_executions": 2500,
    "subagent_tasks": 0,
    "usage_event_rollups": 4406,
    "usage_snapshots": 375,
    "vault_links": 390
  }
}
~~~

### Timeline shape after migration 11 + backfill

~~~sql
SELECT count(*) AS total,
       count(*) FILTER (WHERE item_type <> '')        AS typed,
       count(*) FILTER (WHERE item_type='tool.call')  AS tool_calls,
       count(*) FILTER (WHERE tool_name <> '')        AS with_tool_name,
       count(*) FILTER (WHERE session_key <> '')      AS with_session
FROM run_timeline_items;
~~~

| total | typed | tool_calls | with_tool_name | with_session |
|---:|---:|---:|---:|---:|
| 39.946 | 39.946 (100%) | 6.485 | 12.978 | 36.076 |

Before this change the same table had `item_type = ''` on every live row, so `goso-parity`
reported **0** tool calls no matter what the engine did.

### Parity tool, 24h window (goso only; GoClaw DSN still absent on VPS 2)

~~~text
$ docker exec goso-full-gateway sh -c 'goso-parity -goso-dsn "$GOSO_DATABASE_URL" -window 24h'
metric           goso   goclaw
sessions         3      -
messages         27     -
runs             276    -
tool_calls       13     -        ← was 0 before T04
llm_calls        276    -
failed_runs      0      -
usage_snapshots  59     -
episodic         276    -
vault_docs       3641   -
kg_entities      10101  -
~~~

## Gaps left

- GoClaw side-by-side still needs a DSN/import on VPS 2 (T13).
- `channel_instances` and `subagent_tasks` stay 0 until T02/T03 land (PR #176 and T03).
- 36.076 rows have no `session_key` because they are import rows with no matching `runs` row; new
  runs set it.

## Rollback

~~~text
cd /opt/omni/goso-full
echo "$(cat .rollback-gateway-image)"
docker compose -f compose.yml -f ~/goso-override.yml up -d --no-build --no-deps gateway
# with the override pointing back at the old tag
~~~
