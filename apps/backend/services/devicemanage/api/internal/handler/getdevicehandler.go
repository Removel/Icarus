// Code scaffolded by goctl. Safe to edit.
// goctl 1.11.0

package handler

import (
	"net/http"

	"github.com/Removel/Icarus/apps/backend/services/devicemanage/api/internal/logic"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/api/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/api/internal/types"
	"github.com/zeromicro/go-zero/rest/httpx"
)

func GetDeviceHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.DeviceRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}

		l := logic.NewGetDeviceLogic(r.Context(), svcCtx)
		resp, err := l.GetDevice(&req)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
		} else {
			httpx.OkJsonCtx(r.Context(), w, resp)
		}
	}
}
