package tools

import (
	"context"
	"time"
	_ "time/tzdata" // 允许在没有系统时区库的环境运行

	"github.com/Removel/Icarus/sdk/go/service"
)

func Register(app *service.Service) error {
	return app.RegisterTool(service.Tool("get_time", "查询指定时区的当前时间", GetTime))
}

type TimeInput struct {
	Timezone string `json:"timezone" jsonschema:"description=IANA 时区名称，例如 Asia/Shanghai,minLength=1"`
}

func GetTime(_ context.Context, input TimeInput) (string, error) {
	loc, err := time.LoadLocation(input.Timezone)
	if err != nil {
		return "", service.PublicError("无法识别时区，请使用 Asia/Shanghai 等 IANA 时区名称")
	}
	return time.Now().In(loc).Format(time.RFC3339), nil
}
