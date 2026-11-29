package store

import (
	"database/sql"
	"strings"
	"testing"
)

// An older Postgres database has a connectors table without tenant_id. Opening
// it adds the column, keeps the existing row under the default tenant, and
// scopes later reads by tenant. Opening it a second time changes nothing.
func TestConnectorTenantMigratesLegacyPostgres(t *testing.T) {
	dsn := postgresTestDSN()
	if dsn == "" {
		t.Skip("GOSO_TEST_POSTGRES_DSN unset")
	}
	t.Setenv("GOSO_DATABASE_URL", "")
	schema := "conn_tenant_" + strings.ReplaceAll(newID(), "-", "")
	scoped := prepareSchema(t, dsn, schema, false)
	raw, err := sql.Open("pgx", scoped)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	for _, q := range []string{
		`CREATE TABLE connectors (
			name TEXT PRIMARY KEY,
			transport TEXT NOT NULL,
			endpoint TEXT,
			credential_ref TEXT,
			schema_version TEXT,
			enabled INTEGER NOT NULL DEFAULT 1,
			manifest_url TEXT,
			manifest_json TEXT,
			timeout_ms INTEGER,
			retries INTEGER,
			created_at TEXT NOT NULL
		)`,
		`INSERT INTO connectors(name, transport, endpoint, credential_ref, schema_version, enabled, manifest_url, manifest_json, timeout_ms, retries, created_at)
			VALUES('legacy', 'http', 'http://x', '', '', 0, '', '', 0, 0, '2026-01-01T00:00:00Z')`,
	} {
		if _, err := raw.Exec(q); err != nil {
			t.Fatal(err)
		}
	}

	st, err := OpenPostgres(scoped)
	if err != nil {
		t.Fatal(err)
	}
	got, err := st.GetConnector("legacy")
	if err != nil || got.TenantID != DefaultTenant {
		_ = st.Close()
		t.Fatalf("legacy row %v %+v", err, got)
	}
	if _, err := st.CreateConnector(ConnectorRecord{Name: "goclaw-minh-an-a-wiki", TenantID: "minh-an-a", Endpoint: "http://a"}); err != nil {
		_ = st.Close()
		t.Fatal(err)
	}
	if _, err := st.CreateConnector(ConnectorRecord{Name: "goclaw-minh-an-b-wiki", TenantID: "minh-an-b", Endpoint: "http://b"}); err != nil {
		_ = st.Close()
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	again, err := OpenPostgres(scoped)
	if err != nil {
		t.Fatalf("second open: %v", err)
	}
	defer again.Close()
	a := again.ListConnectorsForTenant("minh-an-a")
	if len(a) != 1 || a[0].Name != "goclaw-minh-an-a-wiki" || a[0].TenantID != "minh-an-a" {
		t.Fatalf("tenant a sees %+v", a)
	}
	def := again.ListConnectorsForTenant("")
	if len(def) != 1 || def[0].Name != "legacy" {
		t.Fatalf("default tenant sees %+v", def)
	}
	if all := again.ListConnectors(); len(all) != 3 {
		t.Fatalf("all connectors %d", len(all))
	}
}
