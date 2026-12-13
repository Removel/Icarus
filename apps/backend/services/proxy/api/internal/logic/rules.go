package logic

import (
	"github.com/Removel/Icarus/apps/backend/services/proxy/api/internal/types"
	"github.com/Removel/Icarus/apps/backend/services/proxy/rpc/proxy"
)

func ruleRequest(action string, fields types.RuleFields) *proxy.Rule {
	return &proxy.Rule{
		Action: action, Target: fields.Target, Method: fields.Method, Path: fields.Path, Protocol: fields.Protocol,
		AllowUser: fields.AllowUser, AllowAgent: fields.AllowAgent, Enabled: fields.Enabled, Description: fields.Description,
	}
}

func ruleResponse(r *proxy.Rule) types.Rule {
	return types.Rule{Action: r.Action, RuleFields: types.RuleFields{
		Target: r.Target, Method: r.Method, Path: r.Path, Protocol: r.Protocol,
		AllowUser: r.AllowUser, AllowAgent: r.AllowAgent, Enabled: r.Enabled, Description: r.Description,
	}}
}

func emptyResponse(_ *proxy.Empty, err error) (*types.EmptyResponse, error) {
	if err != nil {
		return nil, err
	}
	return &types.EmptyResponse{ResponseMeta: types.ResponseMeta{Message: "success"}}, nil
}
