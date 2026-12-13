package utils

import (
	"github.com/Removel/Icarus/apps/backend/services/access/api/internal/types"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/access"
)

// LoginResponse 将用户或 Agent 登录的 RPC 结果转换为 HTTP 响应。
func LoginResponse(res *access.LoginResponse, err error) (*types.LoginResponse, error) {
	if err != nil {
		return nil, err
	}
	if res.GetCode() != 0 {
		return &types.LoginResponse{ResponseMeta: types.ResponseMeta{Code: res.Code, Message: res.Message}}, nil
	}
	key := res.GetData().GetAccessKey()
	if key == "" {
		return &types.LoginResponse{ResponseMeta: types.ResponseMeta{Code: 900001, Message: "服务内部错误"}}, nil
	}
	return &types.LoginResponse{
		ResponseMeta: types.ResponseMeta{Message: "success"},
		Data:         &types.LoginResult{AccessKey: key},
	}, nil
}

// EmptyResponse 将退出或撤销登录的 RPC 结果转换为不含业务数据的 HTTP 响应。
func EmptyResponse(res *access.EmptyResponse, err error) (*types.EmptyResponse, error) {
	if err != nil {
		return nil, err
	}
	return &types.EmptyResponse{ResponseMeta: types.ResponseMeta{Code: res.Code, Message: res.Message}}, nil
}
