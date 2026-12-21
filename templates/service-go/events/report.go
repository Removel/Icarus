package events

import (
	"context"

	"github.com/Removel/Icarus/sdk/go/service"
)

// Report 由业务主动触发；成功仅表示事件已入队。
func Report(ctx context.Context, app *service.Service, content string) (string, error) {
	return app.ReportEvent(ctx, service.Event{
		Sender:   "示例服务",
		Content:  content,
		Priority: service.Normal,
	})
}
