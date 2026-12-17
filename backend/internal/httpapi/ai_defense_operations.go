package httpapi

import (
	"net/http"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

func (s *server) defenseQuality(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	q, e := exactQuery(r, "hours", "sourceId")
	hours := int64(24)
	var source int64
	if e == nil && q.Has("hours") {
		hours, e = positiveID(q.Get("hours"))
	}
	if e == nil && q.Has("sourceId") {
		source, e = positiveID(q.Get("sourceId"))
	}
	if e != nil {
		defenseFailure(w, e)
		return
	}
	out, e := s.store.DefenseQuality(r.Context(), ws.ID, u.ID, int(hours), source)
	if e != nil {
		defenseFailure(w, e)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	respond(w, 200, out)
}

func (s *server) defenseProofs(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	f, e := defensePage(r)
	if e != nil {
		defenseFailure(w, e)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	out, e := s.store.DefenseProofs(r.Context(), ws.ID, u.ID, f)
	if e != nil {
		defenseFailure(w, e)
		return
	}
	respond(w, 200, out)
}
func (s *server) reviewHold(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	id, e := positiveID(r.PathValue("id"))
	if e == nil {
		_, e = exactQuery(r)
	}
	if e != nil {
		defenseFailure(w, e)
		return
	}
	var in struct{}
	if !readStrictResultJSON(w, r, &in, 64) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	result, e := s.store.ReviewDefenseHold(r.Context(), ws.ID, u.ID, id)
	if e != nil {
		defenseFailure(w, e)
		return
	}
	respond(w, 200, map[string]string{"result": result})
}

func (s *server) defenseLandscape(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	if _, e := exactQuery(r); e != nil {
		defenseFailure(w, e)
		return
	}
	out, e := s.store.DefenseLandscape(r.Context(), ws.ID, u.ID)
	if e != nil {
		defenseFailure(w, e)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	respond(w, 200, out)
}
func (s *server) defenseAttribution(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	if _, e := exactQuery(r); e != nil {
		defenseFailure(w, e)
		return
	}
	var in store.DefenseLinkInput
	if !readStrictResultJSON(w, r, &in, 2048) {
		return
	}
	if e := s.store.SaveDefenseAttribution(r.Context(), ws.ID, u.ID, in); e != nil {
		defenseFailure(w, e)
		return
	}
	w.WriteHeader(204)
}

func (s *server) defenseBriefing(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	w.Header().Set("Cache-Control", "no-store")
	values, e := exactQuery(r, "intent", "credentialId", "caseId")
	q := store.DefenseQuestion{Intent: values.Get("intent")}
	if e == nil && values.Has("credentialId") {
		q.CredentialID, e = positiveID(values.Get("credentialId"))
	}
	if e == nil && values.Has("caseId") {
		q.CaseID, e = positiveID(values.Get("caseId"))
	}
	if e != nil {
		defenseFailure(w, e)
		return
	}
	out, e := s.store.DefenseBriefing(r.Context(), ws.ID, u.ID, q)
	if e != nil {
		defenseFailure(w, e)
		return
	}
	respond(w, 200, out)
}

func (s *server) defenseAdvice(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	w.Header().Set("Cache-Control", "no-store")
	if ws.Role != "owner" {
		defenseFailure(w, store.ErrForbidden)
		return
	}
	if _, e := exactQuery(r); e != nil {
		defenseFailure(w, e)
		return
	}
	var in struct {
		EngineRevision int64                 `json:"engineRevision"`
		Question       store.DefenseQuestion `json:"question"`
		Digest         string                `json:"digest"`
		ProfileID      int64                 `json:"profileId"`
		Revision       int64                 `json:"revision"`
		Consent        bool                  `json:"consent"`
	}
	if !readStrictResultJSON(w, r, &in, 1024) {
		return
	}
	if !in.Consent || in.EngineRevision < 1 || in.ProfileID < 1 || in.Revision < 1 || len(in.Digest) != 64 {
		fail(w, 400, "请先核对统计范围，再确认本次模型辅助。")
		return
	}
	release, ok := s.classificationAISlot(w, r, ws.ID, u.ID)
	if !ok {
		return
	}
	defer release()
	current, e := s.store.DefenseBriefing(r.Context(), ws.ID, u.ID, in.Question)
	if e != nil {
		defenseFailure(w, e)
		return
	}
	if current.Digest != in.Digest {
		fail(w, 409, "统计已更新，请重新提问并核对要发送的数字。")
		return
	}
	stored, profile, ok := s.classificationRuntimeProfile(w, r, u, ws, in.ProfileID)
	if !ok {
		return
	}
	if stored.Revision != in.Revision {
		classificationAIFailure(w, store.ErrConflict)
		return
	}
	if !stored.Enabled || !stored.AllowMetadata {
		classificationAIFailure(w, store.ErrForbidden)
		return
	}
	if e = s.store.AuthorizeDefenseAdvice(r.Context(), ws.ID, u.ID, stored.ID, stored.Revision, in.EngineRevision, current); e != nil {
		defenseFailure(w, e)
		return
	}
	out, e := s.classificationAI.AdviseDefense(r.Context(), profile, current.Intent, current.Counts)
	if e != nil {
		fail(w, 502, "模型未返回可用的复核建议。可以继续查看本地证据。")
		return
	}
	latest, e := s.store.GetClassificationAIProfileSecret(r.Context(), ws.ID, u.ID, in.ProfileID)
	engine, engineErr := s.store.GetClassificationEngineSettings(r.Context(), ws.ID, u.ID)
	if e != nil || latest.Revision != stored.Revision || engineErr != nil || engine.Mode != "hybrid" || engine.Revision != in.EngineRevision {
		classificationAIFailure(w, store.ErrConflict)
		return
	}
	respond(w, 200, out)
}
