// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

// Command goso-vault-links-import loads GoClaw vault_links into goso without
// re-importing documents. The input is JSONL with one link per line:
//
//	{"tenant":"Master","from_path":"a/b.md","to_path":"c/d.md","raw":"[[d]]"}
//
// Tenant names are slugged to goso tenant ids (Master -> master, EAC Group ->
// eac-group) unless -tenant-map overrides one. A link whose target document is
// missing is still inserted with an empty to_id and counted as unresolved.
// The run is idempotent: (from_id, raw) is the identity (SPEC 190 T05).
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
	"unicode"

	"github.com/mqglobal/goso/gateway/internal/store"
)

type row struct {
	Tenant   string `json:"tenant"`
	FromPath string `json:"from_path"`
	ToPath   string `json:"to_path"`
	Raw      string `json:"raw"`
}

type report struct {
	DryRun       bool     `json:"dry_run"`
	Rows         int      `json:"rows"`
	Inserted     int      `json:"inserted"`
	Existing     int      `json:"existing"`
	FromMissing  int      `json:"from_missing"`
	ToUnresolved int      `json:"to_unresolved"`
	BadRows      int      `json:"bad_rows"`
	Samples      []string `json:"samples,omitempty"`
}

func main() {
	dsn := flag.String("db", os.Getenv("GOSO_DATABASE_URL"), "Postgres DSN or SQLite path")
	exportPath := flag.String("export", "", "JSONL export of GoClaw vault links")
	dry := flag.Bool("dry-run", false, "measure only, do not write")
	tmap := flag.String("tenant-map", "", "extra tenant mapping, e.g. \"Master=master,EAC Group=eac-group\"")
	samples := flag.Int("samples", 10, "how many missing paths to print")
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
	if store.VaultLinks(st) == nil {
		fmt.Fprintln(os.Stderr, "store has no vault link capability")
		os.Exit(2)
	}
	mapping := parseMap(*tmap)
	f, err := os.Open(*exportPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "open export:", err)
		os.Exit(2)
	}
	defer f.Close()
	rep, err := runImport(st, f, *dry, mapping, *samples)
	if err != nil {
		fmt.Fprintln(os.Stderr, "import:", err)
		os.Exit(2)
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(rep)
}

// runImport is main without flags or stdout, so tests can drive it.
func runImport(st store.StoreIface, in io.Reader, dry bool, mapping map[string]string, samples int) (report, error) {
	q := store.VaultLinks(st)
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
		if json.Unmarshal([]byte(line), &r) != nil || r.FromPath == "" {
			rep.BadRows++
			continue
		}
		tenant := gosoTenant(r.Tenant, mapping)
		from, err := findDoc(st, tenant, r.FromPath)
		if err != nil {
			rep.FromMissing++
			if len(rep.Samples) < samples {
				rep.Samples = append(rep.Samples, tenant+": "+r.FromPath)
			}
			continue
		}
		toID := ""
		if r.ToPath != "" {
			doc, err := findDoc(st, tenant, r.ToPath)
			if err != nil {
				rep.ToUnresolved++
			} else {
				toID = doc.ID
			}
		}
		raw := strings.TrimSpace(r.Raw)
		if raw == "" {
			raw = "[[" + strings.TrimSuffix(path.Base(r.ToPath), path.Ext(r.ToPath)) + "]]"
		}
		if dry {
			rep.Inserted++
			continue
		}
		created, err := q.InsertVaultLinkIfAbsent(from.ID, toID, raw)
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

func findDoc(st store.StoreIface, tenant, p string) (*store.VaultDoc, error) {
	p = strings.TrimSpace(p)
	doc, err := st.FindVaultDocByPath(tenant, p)
	if err == nil && doc != nil {
		return doc, nil
	}
	// A GoClaw path may carry a leading slash; retry once without it.
	if strings.HasPrefix(p, "/") {
		return st.FindVaultDocByPath(tenant, strings.TrimPrefix(p, "/"))
	}
	return nil, store.ErrNotFound
}

// tenantAliases fixes the GoClaw tenant names whose goso id is not the plain
// slug (the goso tenant was renamed or abbreviated). -tenant-map can add more.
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
