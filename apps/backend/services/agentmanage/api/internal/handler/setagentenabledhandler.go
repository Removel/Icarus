// Code scaffolded by goctl. Safe to edit.
// goctl 1.11.0

package handler

import (
	"net/http"

	"github.com/Removel/Icarus/apps/backend/services/agentmanage/api/internal/logic"
	"github.com/Removel/Icarus/apps/backend/services/agentmanage/api/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/agentmanage/api/internal/types"
	"github.com/zeromicro/go-zero/rest/httpx"
)

func SetAgentEnabledHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.EnabledRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}

		l := logic.NewSetAgentEnabledLogic(r.Context(), svcCtx)
		resp, err := l.SetAgentEnabled(&req)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
		} else {
			httpx.OkJsonCtx(r.Context(), w, resp)
		}
	}
}
