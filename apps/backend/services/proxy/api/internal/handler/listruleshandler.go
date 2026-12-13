// Code scaffolded by goctl. Safe to edit.
// goctl 1.11.0

package handler

import (
	"net/http"

	"github.com/Removel/Icarus/apps/backend/services/proxy/api/internal/logic"
	"github.com/Removel/Icarus/apps/backend/services/proxy/api/internal/svc"
	"github.com/zeromicro/go-zero/rest/httpx"
)

func ListRulesHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		l := logic.NewListRulesLogic(r.Context(), svcCtx)
		resp, err := l.ListRules()
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
		} else {
			httpx.OkJsonCtx(r.Context(), w, resp)
		}
	}
}
