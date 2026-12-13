package httpapi

import (
	"net/http"

	"github.com/hjh006/scarlet-plume/backend/internal/receipt"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

func (s *server) aiMonitor(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	w.Header().Set("Cache-Control", "no-store")
	if _, e := exactQuery(r); e != nil {
		operationsFailure(w, e)
		return
	}
	var monitor store.AIMonitor
	var err error
	switch r.Method {
	case http.MethodPut:
		if ws.Role != "owner" {
			operationsFailure(w, store.ErrForbidden)
			return
		}
		var in struct {
			Revision        *int64    `json:"revision"`
			Mode            *string   `json:"mode"`
			IntervalMinutes *int      `json:"intervalMinutes"`
			RenewalDays     *int      `json:"renewalDays"`
			ServiceMarkets  *[]string `json:"serviceMarkets"`
		}
		if !readStrictResultJSON(w, r, &in, 2048) {
			return
		}
		if in.Revision == nil || in.Mode == nil && in.IntervalMinutes == nil && in.RenewalDays == nil && in.ServiceMarkets == nil {
			fail(w, 400, "请提供当前配置版本，并指定至少一项要调整的参数。")
			return
		}
		current, e := s.store.AIMonitor(r.Context(), ws.ID, u.ID)
		if e != nil {
			operationsFailure(w, e)
			return
		}
		if current.Revision != *in.Revision {
			operationsFailure(w, store.ErrConflict)
			return
		}
		p := current.AIMonitorPolicy
		if in.Mode != nil {
			p.Mode = *in.Mode
		}
		if in.IntervalMinutes != nil {
			p.IntervalMinutes = *in.IntervalMinutes
		}
		if in.RenewalDays != nil {
			p.RenewalDays = *in.RenewalDays
		}
		if in.ServiceMarkets != nil {
			p.ServiceMarkets = *in.ServiceMarkets
		}
		monitor, err = s.store.SetAIMonitorPolicy(r.Context(), ws.ID, u.ID, p)
		if err == store.ErrInvalid {
			fail(w, 400, "模式可选 automatic、interval 或 manual。检查间隔为 5 至 1440 分钟，提前提醒天数为 1 至 90 天。服务市场须使用不重复的两位大写地区代码，空数组清除。")
			return
		}
	case http.MethodPost:
		var in struct{}
		if !readStrictResultJSON(w, r, &in, 128) {
			return
		}
		monitor, err = s.store.CheckAIMonitor(r.Context(), ws.ID, u.ID)
	default:
		monitor, err = s.store.AIMonitor(r.Context(), ws.ID, u.ID)
	}
	if err != nil {
		operationsFailure(w, err)
		return
	}
	respond(w, 200, monitor)
}
func aiSetupOwner(w http.ResponseWriter, r *http.Request, ws store.Workspace) bool {
	w.Header().Set("Cache-Control", "no-store")
	if ws.Role != "owner" {
		operationsFailure(w, store.ErrForbidden)
		return false
	}
	if _, err := exactQuery(r); err != nil {
		operationsFailure(w, store.ErrInvalid)
		return false
	}
	return true
}
func (s *server) aiSetup(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	if !aiSetupOwner(w, r, ws) {
		return
	}
	var in store.AIGatewaySetup
	if r.Method == http.MethodPost && !readStrictResultJSON(w, r, &in, 24<<10) {
		return
	}
	v, e := s.store.SetupAIGateway(r.Context(), ws.ID, u.ID, in)
	if e == store.ErrEvidenceRequired {
		fail(w, 422, "请先查看配置预览，补齐发布证据、双向授权和固定模型配置。")
		return
	}
	if e != nil {
		securityPlatformFailure(w, e)
		return
	}
	respond(w, 200, v)
}
func (s *server) aiPrepare(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	if !aiSetupOwner(w, r, ws) {
		return
	}
	var in store.AIPreparation
	if !readStrictResultJSON(w, r, &in, 384<<10) {
		return
	}
	v, e := s.store.PrepareAIControls(r.Context(), ws.ID, u.ID, in)
	if e == store.ErrEvidenceRequired {
		fail(w, 422, "扫描证明与固定模型、可信扫描器、签名或有效期不符。")
		return
	}
	if e == store.ErrConflict {
		fail(w, 409, "请重新预览并核对当前版本、测试包、已固定的摘要和受影响的审批数。")
		return
	}
	if e != nil {
		securityPlatformFailure(w, e)
		return
	}
	respond(w, 200, v)
}
func (s *server) registerAIIntake(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	if !aiSetupOwner(w, r, ws) {
		return
	}
	var in receipt.AIIntakeRegistration
	if !readStrictResultJSON(w, r, &in, 24<<10) {
		return
	}
	v, e := s.store.RegisterAIIntake(r.Context(), ws.ID, u.ID, in)
	if e != nil {
		securityPlatformFailure(w, e)
		return
	}
	respond(w, 200, v)
}
