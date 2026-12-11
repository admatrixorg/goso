// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

// Command goso-parity prints the same 24h/7d work KPIs for GOSO and GoClaw.
// It is the measurement gate for SPEC 187: compare run/tool/usage/session
// counts on the same window instead of arguing from table sizes.
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

type metric struct {
	Name  string
	Query string
}

var gosoMetrics = []metric{
	{"sessions", `select count(*) from sessions where coalesce(label,'') not like 'heartbeat:%' and created_at::timestamptz > now() - $1::interval`},
	{"messages", `select count(*) from messages m join sessions s on s.id=m.session_id where coalesce(s.label,'') not like 'heartbeat:%' and m.created_at::timestamptz > now() - $1::interval`},
	{"runs", `select count(distinct run_id) from run_timeline_items where created_at::timestamptz > now() - $1::interval`},
	{"tool_calls", `select count(*) from run_timeline_items where item_type='tool.call' and created_at::timestamptz > now() - $1::interval`},
	{"llm_calls", `select count(*) from usage_events where event_type='llm_call' and created_at::timestamptz > now() - $1::interval`},
	{"failed_runs", `select count(*) from run_timeline_items where item_type='run.status' and status='failed' and created_at::timestamptz > now() - $1::interval`},
	{"usage_snapshots", `select count(*) from usage_snapshots where created_at::timestamptz > now() - $1::interval`},
	{"episodic", `select count(*) from episodic_summaries where created_at::timestamptz > now() - $1::interval`},
	{"vault_docs", `select count(*) from vault_docs`},
	{"kg_entities", `select count(*) from kg_entities`},
}

var goclawMetrics = []metric{
	{"sessions", `select count(*) from sessions where updated_at > now() - $1::interval`},
	// GoClaw stores messages as JSONB inside sessions; there is no row count.
	{"runs", `select count(distinct run_id) from run_timeline_items where created_at > now() - $1::interval`},
	{"tool_calls", `select count(*) from run_timeline_items where item_type='tool.call' and created_at > now() - $1::interval`},
	{"llm_calls", `select coalesce(sum(llm_call_count),0) from usage_snapshots where created_at > now() - $1::interval`},
	{"failed_runs", `select count(*) from run_timeline_items where item_type='run.status' and status='failed' and created_at > now() - $1::interval`},
	{"usage_snapshots", `select count(*) from usage_snapshots where created_at > now() - $1::interval`},
	{"episodic", `select count(*) from episodic_summaries`},
	{"vault_docs", `select count(*) from vault_documents`},
	{"kg_entities", `select count(*) from kg_entities`},
}

type value struct {
	Goso   int64
	Goclaw int64
	HasG   bool
	HasC   bool
}

func main() {
	gosoDSN := flag.String("goso-dsn", os.Getenv("GOSO_PARITY_GOSO_DSN"), "GOSO Postgres DSN")
	goclawDSN := flag.String("goclaw-dsn", os.Getenv("GOSO_PARITY_GOCLAW_DSN"), "GoClaw Postgres DSN")
	window := flag.String("window", "7d", "window: 24h or 7d")
	format := flag.String("format", "table", "output: table or json")
	flag.Parse()

	interval, err := windowInterval(*window)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}

	var goso, goclaw *sql.DB
	if strings.TrimSpace(*gosoDSN) != "" {
		goso, err = sql.Open("pgx", strings.TrimSpace(*gosoDSN))
		if err != nil {
			fmt.Fprintf(os.Stderr, "goso dsn: %v\n", err)
			os.Exit(1)
		}
		defer goso.Close()
	}
	if strings.TrimSpace(*goclawDSN) != "" {
		goclaw, err = sql.Open("pgx", strings.TrimSpace(*goclawDSN))
		if err != nil {
			fmt.Fprintf(os.Stderr, "goclaw dsn: %v\n", err)
			os.Exit(1)
		}
		defer goclaw.Close()
	}
	for name, db := range map[string]*sql.DB{"goso": goso, "goclaw": goclaw} {
		if db == nil {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err := db.PingContext(ctx)
		cancel()
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s ping: %v\n", name, err)
			os.Exit(1)
		}
	}

	out := map[string]value{}
	for _, m := range gosoMetrics {
		v := out[m.Name]
		if goso != nil {
			v.Goso, v.HasG = count(goso, m.Query, interval)
		}
		out[m.Name] = v
	}
	for _, m := range goclawMetrics {
		v := out[m.Name]
		if goclaw != nil {
			v.Goclaw, v.HasC = count(goclaw, m.Query, interval)
		}
		out[m.Name] = v
	}

	if *format == "json" {
		payload := map[string]any{"window": *window, "metrics": out}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(payload)
		return
	}

	fmt.Printf("window=%s\n", *window)
	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "metric\tgoso\tgoclaw")
	for _, name := range []string{"sessions", "messages", "runs", "tool_calls", "llm_calls", "failed_runs", "usage_snapshots", "episodic", "vault_docs", "kg_entities"} {
		v := out[name]
		fmt.Fprintf(tw, "%s\t%s\t%s\n", name, cell(v.Goso, v.HasG), cell(v.Goclaw, v.HasC))
	}
	_ = tw.Flush()
}

func count(db *sql.DB, query, interval string) (int64, bool) {
	var n int64
	var err error
	if strings.Contains(query, "$1") || strings.Contains(query, "?") {
		err = db.QueryRow(query, interval).Scan(&n)
	} else {
		err = db.QueryRow(query).Scan(&n)
	}
	if err != nil {
		return 0, false
	}
	return n, true
}

func cell(n int64, ok bool) string {
	if !ok {
		return "-"
	}
	return fmt.Sprintf("%d", n)
}

func windowInterval(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "24h", "1d":
		return "24 hours", nil
	case "7d", "168h":
		return "168 hours", nil
	default:
		return "", fmt.Errorf("unsupported window %q (use 24h or 7d)", raw)
	}
}
