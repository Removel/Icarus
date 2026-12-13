// Code scaffolded by goctl. Safe to edit.
// goctl 1.11.0

package handler

import (
	"net/http"

	"github.com/Removel/Icarus/apps/backend/services/proxy/api/internal/logic"
	"github.com/Removel/Icarus/apps/backend/services/proxy/api/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/proxy/api/internal/types"
	"github.com/zeromicro/go-zero/rest/httpx"
)

func UpdateRuleHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.UpdateRuleRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}

		l := logic.NewUpdateRuleLogic(r.Context(), svcCtx)
		resp, err := l.UpdateRule(&req)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
		} else {
			httpx.OkJsonCtx(r.Context(), w, resp)
		}
	}
}
