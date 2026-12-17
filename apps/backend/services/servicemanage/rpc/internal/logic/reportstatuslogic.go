package logic

import (
	"context"
	"strings"

	"github.com/Removel/Icarus/apps/backend/common/serviceauth"
	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/svc"
	pb "github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type ReportStatusLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewReportStatusLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ReportStatusLogic {
	return &ReportStatusLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *ReportStatusLogic) ReportStatus(in *pb.ReportStatusRequest) (*pb.Empty, error) {
	id := serviceauth.FromContext(l.ctx).GetServiceId()
	if id == "" {
		return nil, status.Error(codes.Unauthenticated, "缺少服务身份")
	}
	caps := in.GetCapabilities()
	if err := validateCapabilities(caps); err != nil {
		return nil, err
	}
	if err := l.svcCtx.Statuses.Report(l.ctx, id, caps); err != nil {
		return nil, serviceError(err)
	}
	return &pb.Empty{}, nil
}

func validateCapabilities(caps []*pb.Capability) error {
	names := make(map[string]struct{}, len(caps))
	for i, capability := range caps {
		name := strings.TrimSpace(capability.GetName())
		if name == "" || strings.TrimSpace(capability.GetDescription()) == "" {
			return status.Errorf(codes.InvalidArgument, "第 %d 项能力名称和描述不能为空", i+1)
		}
		if _, exists := names[name]; exists {
			return status.Errorf(codes.InvalidArgument, "第 %d 项能力名称重复", i+1)
		}
		names[name] = struct{}{}
		if _, err := compileParameters(capability.Parameters); err != nil {
			return status.Errorf(codes.InvalidArgument, "第 %d 项能力的参数不是有效的独立 JSON Schema", i+1)
		}
	}
	return nil
}

func compileParameters(parameters string) (*jsonschema.Schema, error) {
	doc, err := jsonschema.UnmarshalJSON(strings.NewReader(parameters))
	if err != nil {
		return nil, err
	}
	const resource = "urn:icarus:tool-parameters"
	compiler := jsonschema.NewCompiler()
	// 能力声明须自包含，允许内部引用，但不从文件或网络加载外部文档。
	compiler.UseLoader(nil)
	if err := compiler.AddResource(resource, doc); err != nil {
		return nil, err
	}
	return compiler.Compile(resource)
}
