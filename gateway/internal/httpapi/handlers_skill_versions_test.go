// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mqglobal/goso/gateway/internal/store"
)

func TestSkillVersionsRecordedAndReadable(t *testing.T) {
	t.Setenv("GOSO_SKILLS_DIR", t.TempDir())
	t.Setenv("GOSO_WORKSPACE", "")
	st, err := store.OpenSQLite(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	h := NewRouter(Options{Store: st, Version: "0.1.0"})

	post := func(body string) {
		req := httptest.NewRequest("POST", "/api/skills", bytes.NewBufferString(body))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusCreated {
			t.Fatalf("create %d %s", w.Code, w.Body.String())
		}
	}
	post(`{"name":"ledger","body":"# ledger v1"}`)
	post(`{"name":"ledger","body":"# ledger v2"}`)

	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/v1/skills/ledger/versions", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("list versions %d %s", w.Code, w.Body.String())
	}
	var listed struct {
		Versions []int `json:"versions"`
		Current  int   `json:"current"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Versions) != 2 || listed.Current != 2 {
		t.Fatalf("versions = %+v", listed)
	}

	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/v1/skills/ledger/versions/1", nil))
	if w.Code != http.StatusOK || !bytes.Contains(w.Body.Bytes(), []byte("ledger v1")) {
		t.Fatalf("get v1 %d %s", w.Code, w.Body.String())
	}
}
