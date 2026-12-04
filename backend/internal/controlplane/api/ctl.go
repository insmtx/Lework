package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/insmtx/lework/backend/internal/controlplane/authz"
	"github.com/insmtx/lework/backend/pkg/ctlapi"
)

// ctlScopes 是节点凭证可用的作用域，与 authz.CtlAllowed 的白名单保持一致。
var ctlScopes = []string{
	string(authz.CtlNodeRead),
	string(authz.CtlProjectRead),
	string(authz.CtlScheduleRead),
	string(authz.CtlScheduleWrite),
	string(authz.CtlScheduleRun),
}

// ctlFeatures 是本次发布向 CLI 声明可用的功能集合。
var ctlFeatures = []string{
	ctlapi.FeatureSchedules,
	ctlapi.FeatureProjects,
	ctlapi.FeatureRun,
}

// RegisterCtl 挂载节点凭证认证的 ctl 路由。
//
// 由 Register 统一调用，生产与测试装配因此拿到同一组路由；ctl 路由不经
// 浏览器身份中间件，自行校验节点 Bearer 凭证。
func (a *API) RegisterCtl(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/ctl/v1/meta", a.ctl(a.handleCtlMeta))
}

// ctlBearer 只接受 Bearer；ctl 路由不使用 cookie 或 enrollment token。
func ctlBearer(r *http.Request) (string, bool) {
	raw, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	raw = strings.TrimSpace(raw)
	return raw, ok && raw != ""
}

// ctl 用节点凭证解析身份后再交给业务 handler；失败区分未认领与凭证无效。
func (a *API) ctl(fn func(http.ResponseWriter, *http.Request, authz.Principal)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		raw, ok := ctlBearer(r)
		if !ok {
			writeCtlError(w, http.StatusUnauthorized, ctlapi.CodeUnauthenticated, "node credential required")
			return
		}
		p, ok, err := authz.ResolveNodeCredential(r.Context(), a.store, raw)
		switch {
		case errors.Is(err, authz.ErrNodeUnclaimed):
			writeCtlError(w, http.StatusUnauthorized, ctlapi.CodeNodeUnclaimed, "node has no owner")
			return
		case err != nil:
			writeCtlError(w, http.StatusInternalServerError, ctlapi.CodeInternal, "internal error")
			return
		case !ok:
			writeCtlError(w, http.StatusUnauthorized, ctlapi.CodeUnauthenticated, "invalid credential")
			return
		}
		fn(w, r, p)
	}
}

// handleCtlMeta 汇报节点身份与可用能力。
func (a *API) handleCtlMeta(w http.ResponseWriter, _ *http.Request, p authz.Principal) {
	writeCtlData(w, ctlapi.Meta{
		APIVersion:    ctlapi.APIVersion,
		ServerVersion: a.authCfg.ServerVersion,
		NodeID:        p.NodeID,
		Owner:         p.UserID,
		Scopes:        ctlScopes,
		Features:      ctlFeatures,
		Warnings:      []string{},
	})
}

// writeCtlData 用统一信封写成功响应；载荷无法编码属于服务端错误。
func writeCtlData(w http.ResponseWriter, data any) {
	raw, err := json.Marshal(data)
	if err != nil {
		writeCtlError(w, http.StatusInternalServerError, ctlapi.CodeInternal, "internal error")
		return
	}
	writeJSON(w, http.StatusOK, ctlapi.Envelope{Schema: ctlapi.APIVersion, OK: true, Data: raw})
}

// writeCtlError 写出 ctl 统一的错误封套。
func writeCtlError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, ctlapi.Envelope{
		Schema: ctlapi.APIVersion,
		OK:     false,
		Error:  &ctlapi.Error{Code: code, Message: message},
	})
}
