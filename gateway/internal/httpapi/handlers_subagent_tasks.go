package httpapi

import (
	"net/http"
	"strings"

	"github.com/mqglobal/goso/gateway/internal/store"
)

// registerSubagentTaskRoutes exposes the delegation queue (SPEC 190 T03).
func registerSubagentTaskRoutes(mux *http.ServeMux, st store.StoreIface) {
	mux.HandleFunc("GET /api/subagent-tasks", handleSubagentTaskList(st))
}

func handleSubagentTaskList(st store.StoreIface) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		x := store.SubagentTasks(st)
		tenant := requestTenant(r)
		status := strings.TrimSpace(r.URL.Query().Get("status"))
		if x == nil {
			writeJSON(w, http.StatusOK, map[string]any{"tasks": []any{}, "total": 0})
			return
		}
		list, err := x.ListSubagentTasks(tenant, status, 100)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "store")
			return
		}
		if list == nil {
			list = []*store.SubagentTask{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"tasks": list, "total": len(list)})
	}
}
