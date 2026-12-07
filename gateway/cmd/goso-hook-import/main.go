// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

// Command goso-hook-import loads GoClaw hook_executions into goso. The input
// is JSONL with one execution per line (see scripts/export-goclaw-hooks.sh):
//
//	{"id":"<uuid>","tenant":"Master","hook_id":"<uuid>","hook_name":"...", ...}
//
// Rows keep the GoClaw id behind a gc-hx: prefix, so a re-run inserts nothing.
// Tenant names are slugged to goso ids; -tenant-map overrides one. SPEC 190 T05.
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode"

	"github.com/mqglobal/goso/gateway/internal/store"
)

type row struct {
	ID         string `json:"id"`
	Tenant     string `json:"tenant"`
	HookID     string `json:"hook_id"`
	HookName   string `json:"hook_name"`
	SessionID  string `json:"session_id"`
	Event      string `json:"event"`
	InputHash  string `json:"input_hash"`
	Decision   string `json:"decision"`
	DurationMS int    `json:"duration_ms"`
	Retry      int    `json:"retry"`
	DedupKey   string `json:"dedup_key"`
	Error      string `json:"error"`
	CreatedAt  string `json:"created_at"`
}

type report struct {
	DryRun   bool `json:"dry_run"`
	Rows     int  `json:"rows"`
	Inserted int  `json:"inserted"`
	Existing int  `json:"existing"`
	BadRows  int  `json:"bad_rows"`
}

func main() {
	dsn := flag.String("db", os.Getenv("GOSO_DATABASE_URL"), "Postgres DSN or SQLite path")
	exportPath := flag.String("export", "", "JSONL export of GoClaw hook executions")
	dry := flag.Bool("dry-run", false, "measure only, do not write")
	tmap := flag.String("tenant-map", "", "extra tenant mapping, e.g. \"Test Co A=test-a\"")
	flag.Parse()
	if strings.TrimSpace(*dsn) == "" || strings.TrimSpace(*exportPath) == "" {
		fmt.Fprintln(os.Stderr, "-db and -export are required (or set GOSO_DATABASE_URL)")
		os.Exit(2)
	}
	st, closeFn, err := store.Open(*dsn)
	if err != nil {
		fmt.Fprintln(os.Stderr, "open:", err)
		os.Exit(2)
	}
	defer closeFn()
	var sq *store.SQLiteStore
	switch x := st.(type) {
	case *store.PostgresStore:
		sq = x.SQLiteStore
	case *store.SQLiteStore:
		sq = x
	default:
		fmt.Fprintln(os.Stderr, "unsupported store type")
		os.Exit(2)
	}
	f, err := os.Open(*exportPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "open export:", err)
		os.Exit(2)
	}
	defer f.Close()
	rep, err := runImport(sq, f, *dry, parseMap(*tmap))
	if err != nil {
		fmt.Fprintln(os.Stderr, "import:", err)
		os.Exit(2)
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(rep)
}

func runImport(sq *store.SQLiteStore, in io.Reader, dry bool, mapping map[string]string) (report, error) {
	rep := report{DryRun: dry}
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 0, 1<<20), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		rep.Rows++
		var r row
		if json.Unmarshal([]byte(line), &r) != nil || strings.TrimSpace(r.ID) == "" {
			rep.BadRows++
			continue
		}
		e := store.HookExecution{
			ID: "gc-hx:" + r.ID, TenantID: gosoTenant(r.Tenant, mapping),
			HookID: r.HookID, HookName: r.HookName, SessionID: r.SessionID,
			Event: r.Event, InputHash: r.InputHash, Decision: r.Decision,
			DurationMS: r.DurationMS, Retry: r.Retry, DedupKey: r.DedupKey,
			Error: r.Error, CreatedAt: r.CreatedAt,
		}
		if dry {
			rep.Inserted++
			continue
		}
		created, err := sq.InsertHookExecutionIfAbsent(e)
		if err != nil {
			return rep, err
		}
		if created {
			rep.Inserted++
		} else {
			rep.Existing++
		}
	}
	return rep, sc.Err()
}

var tenantAliases = map[string]string{
	"Test Co A":       "test-a",
	"Meta App Review": "meta-review",
}

func gosoTenant(name string, mapping map[string]string) string {
	name = strings.TrimSpace(name)
	if v, ok := mapping[name]; ok {
		return v
	}
	if v, ok := tenantAliases[name]; ok {
		return v
	}
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(name) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
			lastDash = false
		case r == '.' || r == '_' || r == '-' || unicode.IsSpace(r):
			if !lastDash && b.Len() > 0 {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return store.DefaultTenant
	}
	return out
}

func parseMap(s string) map[string]string {
	out := map[string]string{}
	for _, pair := range strings.Split(s, ",") {
		pair = strings.TrimSpace(pair)
		if pair == "" {
			continue
		}
		parts := strings.SplitN(pair, "=", 2)
		if len(parts) != 2 {
			continue
		}
		out[strings.TrimSpace(parts[0])] = strings.TrimSpace(parts[1])
	}
	return out
}
