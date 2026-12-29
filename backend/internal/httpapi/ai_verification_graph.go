package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

func (s *server) verificationGraph(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	w.Header().Set("Cache-Control", "no-store")
	export := strings.HasSuffix(r.Pattern, "/export")
	id, e := positiveID(r.PathValue("run"))
	q, err := exactQuery(r, "against", "snapshot")
	if e != nil || err != nil || export && len(q) > 0 || q.Has("snapshot") && (q.Get("snapshot") != "1" || q.Has("against")) {
		fail(w, 400, "请核对快照和比较范围。")
		return
	}
	var against int64
	if q.Has("against") {
		against, e = positiveID(q.Get("against"))
		if e != nil || id == against {
			fail(w, 400, "请选择另一轮验证记录。")
			return
		}
	}
	out, e := s.store.ReviewVerificationGraph(r.Context(), ws.ID, u.ID, id, against, !export && !q.Has("snapshot"))
	if e != nil {
		operationsFailure(w, e)
		return
	}
	if !export {
		respond(w, http.StatusOK, out)
		return
	}
	file, e := json.Marshal(out.Snapshot)
	if e != nil {
		fail(w, 500, "无法生成图谱快照。")
		return
	}
	if !s.prepareVerificationFile(w, r, ws.ID, u.ID, id, "graph_json", out.ReportDigest, file) {
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="anyaisec-graph-%d.json"`, id))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(file)
}

// A preparation record establishes exactly which bytes were offered. It
// cannot establish whether the network or browser finished the transfer.
func (s *server) prepareVerificationFile(w http.ResponseWriter, r *http.Request, ws, actor, id int64, format, digest string, file []byte) bool {
	if r.Method == http.MethodHead {
		return true
	}
	entry, e := s.store.PrepareVerificationExport(r.Context(), ws, actor, id, format, digest, file)
	if e != nil {
		operationsFailure(w, e)
		return false
	}
	w.Header().Set("X-Export-ID", strconv.FormatInt(entry.ID, 10))
	w.Header().Set("X-File-SHA256", entry.FileDigest)
	return true
}
func (s *server) verificationExports(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	w.Header().Set("Cache-Control", "no-store")
	id, e := positiveID(r.PathValue("run"))
	q, err := exactQuery(r, "before")
	var before int64
	if err == nil && q.Has("before") {
		before, err = positiveID(q.Get("before"))
	}
	if e != nil || err != nil {
		fail(w, 400, "请核对验证编号和分页位置。")
		return
	}
	items, e := s.store.VerificationExports(r.Context(), ws.ID, u.ID, id, before)
	if e != nil {
		operationsFailure(w, e)
		return
	}
	respond(w, http.StatusOK, items)
}
