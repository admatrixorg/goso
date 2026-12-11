package httpapi

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/mqglobal/goso/gateway/internal/store"
)

// skillVersionStore is the append-only skill history (SPEC 190 T09).
type skillVersionStore interface {
	AppendSkillVersion(tenant, skillID, content string) (int, error)
	ListSkillVersions(tenant, skillID string) ([]*store.SkillVersion, error)
	GetSkillVersion(tenant, skillID string, version int) (*store.SkillVersion, error)
}

func skillVersionsOf(st store.StoreIface) skillVersionStore {
	x, _ := st.(skillVersionStore)
	return x
}

// recordSkillVersion stores one body after a successful skill write. A
// version failure must not fail a write that already landed.
func recordSkillVersion(st store.StoreIface, tenant, name, body string) {
	if x := skillVersionsOf(st); x != nil {
		_, _ = x.AppendSkillVersion(tenant, name, body)
	}
}

// handleSkillVersionBody serves GET /v1/skills/{id}/versions/{version}.
func handleSkillVersionBody() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimSpace(r.PathValue("id"))
		version, err := strconv.Atoi(strings.TrimSpace(r.PathValue("version")))
		x := skillVersionsOf(skillListStore)
		if x == nil || name == "" || err != nil {
			writeErr(w, http.StatusBadRequest, "invalid version")
			return
		}
		v, err := x.GetSkillVersion(requestTenant(r), name, version)
		if err != nil {
			writeErr(w, http.StatusNotFound, "not_found")
			return
		}
		writeJSON(w, http.StatusOK, v)
	}
}
