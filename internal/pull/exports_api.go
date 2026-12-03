package pull

import (
	"net/http"

	"github.com/nxtw/fleetreeve/internal/compile"
)

// ExportsResponse is what there is to see of exported resources: what
// every host offers the others, and what every collect took in.
type ExportsResponse struct {
	// Enabled is false when the server keeps no exported resources.
	Enabled  bool                    `json:"enabled"`
	Exports  []compile.SharedExport  `json:"exports"`
	Collects []compile.SharedCollect `json:"collects"`
}

// getExports shows names and where things were declared, as a report
// does, and never what a resource holds: the read token will do.
func (s *Server) getExports(w http.ResponseWriter, r *http.Request) {
	if !s.allow(w, r, false) {
		return
	}
	res := ExportsResponse{Enabled: s.Exports != "", Exports: []compile.SharedExport{}, Collects: []compile.SharedCollect{}}
	if s.Exports == "" {
		writeJSON(w, http.StatusOK, res)
		return
	}
	inv, err := compile.LoadInventory(s.Inventory)
	if err != nil {
		apiError(w, "inventory: "+err.Error(), http.StatusInternalServerError)
		return
	}
	MergeHosts(inv, s.Hosts)
	shared, err := compile.LoadShared(s.Exports, func(name string) bool { _, ok := inv.Host(name); return ok })
	if err != nil {
		s.Log.Error("exports: reading exported resources failed", "error", err.Error())
		apiError(w, "reading exported resources failed", http.StatusInternalServerError)
		return
	}
	res.Exports, res.Collects = shared.Exports, shared.Collects
	writeJSON(w, http.StatusOK, res)
}
