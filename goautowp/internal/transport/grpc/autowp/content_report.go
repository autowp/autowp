package autowp

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/autowp/goautowp/api/pb"
	"github.com/autowp/goautowp/internal/contentreport"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/transport/grpc/grpcerrors"
	"github.com/autowp/goautowp/internal/users"
	"github.com/autowp/goautowp/internal/util"
	"github.com/autowp/goautowp/internal/validation"
	"github.com/google/uuid"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const contentReportMessageMaxLength = 2000

func reportEntityTypeFromGRPC(t pb.ContentReportEntityType) (schema.ContentReportEntityType, bool) {
	switch t {
	case pb.ContentReportEntityType_CONTENT_REPORT_ENTITY_TYPE_PICTURE:
		return schema.ContentReportEntityTypePicture, true
	case pb.ContentReportEntityType_CONTENT_REPORT_ENTITY_TYPE_COMMENT:
		return schema.ContentReportEntityTypeComment, true
	case pb.ContentReportEntityType_CONTENT_REPORT_ENTITY_TYPE_OTHER:
		return schema.ContentReportEntityTypeOther, true
	case pb.ContentReportEntityType_CONTENT_REPORT_ENTITY_TYPE_UNSPECIFIED:
		return 0, false
	default:
		return 0, false
	}
}

func reportReasonFromGRPC(in *pb.CreateContentReportRequest) (schema.ContentReportReason, bool) {
	if notice := in.GetNotice(); notice != nil {
		if !notice.GetAppeal() {
			switch notice.GetKind() {
			case "copyright":
				return schema.ContentReportReasonCopyright, true
			case "privacy":
				return schema.ContentReportReasonPrivacy, true
			}
		}

		return schema.ContentReportReasonOther, true
	}

	switch in.GetReason() {
	case pb.ContentReportReason_CONTENT_REPORT_REASON_COPYRIGHT:
		return schema.ContentReportReasonCopyright, true
	case pb.ContentReportReason_CONTENT_REPORT_REASON_ILLEGAL:
		return schema.ContentReportReasonIllegal, true
	case pb.ContentReportReason_CONTENT_REPORT_REASON_SPAM:
		return schema.ContentReportReasonSpam, true
	case pb.ContentReportReason_CONTENT_REPORT_REASON_PRIVACY:
		return schema.ContentReportReasonPrivacy, true
	case pb.ContentReportReason_CONTENT_REPORT_REASON_OTHER:
		return schema.ContentReportReasonOther, true
	case pb.ContentReportReason_CONTENT_REPORT_REASON_UNSPECIFIED:
		return 0, false
	default:
		return 0, false
	}
}

func (s *Server) CreateContentReport(
	ctx context.Context, in *pb.CreateContentReportRequest,
) (*emptypb.Empty, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	entityType, ok := reportEntityTypeFromGRPC(in.GetEntityType())
	if !ok {
		return nil, status.Error(codes.InvalidArgument, "invalid entity")
	}

	if in.GetEntityId() < 0 || (entityType != schema.ContentReportEntityTypeOther && in.GetEntityId() == 0) {
		return nil, status.Error(codes.InvalidArgument, "invalid entity")
	}

	reason, ok := reportReasonFromGRPC(in)
	if !ok {
		return nil, status.Error(codes.InvalidArgument, "invalid reason")
	}

	requestID := in.GetRequestId()
	if requestID != "" {
		id, parseErr := uuid.Parse(requestID)
		if parseErr != nil {
			return nil, status.Error(codes.InvalidArgument, "invalid report request ID")
		}

		requestID = id.String()
	}

	message, err := contentReportMessage(in, entityType)
	if err != nil {
		return nil, err
	}

	reporterID := sql.NullInt64{}
	if userCtx.UserID != 0 {
		reporterID = sql.NullInt64{Int64: userCtx.UserID, Valid: true}
	}

	reporterIP := ""
	if userCtx.IP != nil {
		reporterIP = userCtx.IP.String()
	}

	opts := contentreport.CreateOptions{
		RequestID:  requestID,
		EntityType: entityType,
		EntityID:   in.GetEntityId(),
		Reason:     reason,
		Message:    message,
		ReporterID: reporterID,
		ReporterIP: reporterIP,
	}

	return s.submitContentReport(ctx, opts, in.GetCaptcha())
}

func (s *Server) GetContentReports(
	ctx context.Context, in *pb.ContentReportsRequest,
) (*pb.ContentReportsResponse, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if !util.Contains(userCtx.Roles, users.RoleModer) {
		return nil, status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	filters, err := reportFilters(in)
	if err != nil {
		return nil, err
	}

	rows, pages, err := s.contentReports.List(ctx, filters)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	items := make([]*pb.ContentReport, 0, len(rows))
	for _, row := range rows {
		items = append(items, contentReportRowToGRPC(row))
	}

	return &pb.ContentReportsResponse{
		Items: items,
		Paginator: &pb.Pages{
			PageCount:      pages.PageCount,
			Current:        pages.Current,
			TotalItemCount: pages.TotalItemCount,
		},
	}, nil
}

func (s *Server) ResolveContentReport(
	ctx context.Context, in *pb.ResolveContentReportRequest,
) (*emptypb.Empty, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if !util.Contains(userCtx.Roles, users.RoleModer) {
		return nil, status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	if in.GetId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, invalidIDMessage)
	}

	resolution := strings.TrimSpace(in.GetResolution())
	if err := validateResolution(resolution); err != nil {
		return nil, err
	}

	_, ok, err := s.contentReports.Resolve(
		ctx, in.GetId(), userCtx.UserID, in.GetAccepted(), resolution,
	)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	if !ok {
		return nil, status.Error(codes.FailedPrecondition, "report not open")
	}

	return &emptypb.Empty{}, nil
}

func (s *Server) submitContentReport(
	ctx context.Context,
	opts contentreport.CreateOptions,
	captcha string,
) (*emptypb.Empty, error) {
	if !opts.ReporterID.Valid && s.captchaEnabled {
		if opts.RequestID != "" {
			accepted, lookupErr := s.contentReports.Accepted(ctx, opts)
			if lookupErr != nil {
				return nil, status.Error(codes.Internal, lookupErr.Error())
			}

			if accepted {
				return &emptypb.Empty{}, nil
			}
		}

		if err := validateSubmissionCaptcha(captcha, opts.ReporterIP); err != nil {
			return nil, err
		}
	}

	_, err := s.contentReports.Create(ctx, opts)
	if errors.Is(err, contentreport.ErrReportAlreadyOpen) {
		return nil, status.Error(codes.FailedPrecondition, err.Error())
	}

	if errors.Is(err, contentreport.ErrRequestConflict) {
		return nil, status.Error(codes.AlreadyExists, err.Error())
	}

	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &emptypb.Empty{}, nil
}

func contentReportMessage(
	in *pb.CreateContentReportRequest,
	entityType schema.ContentReportEntityType,
) (string, error) {
	rawMessage := in.GetMessage()
	if notice := in.GetNotice(); notice != nil {
		if entityType != schema.ContentReportEntityTypeOther || in.GetEntityId() != 0 || in.GetRequestId() == "" {
			return "", status.Error(codes.InvalidArgument, "invalid notice target or request ID")
		}

		var fields []*errdetails.BadRequest_FieldViolation

		rawMessage, fields = copyrightMessage(notice)
		if len(fields) != 0 {
			return "", grpcerrors.FieldViolations(fields)
		}
	}

	messageFilter := validation.InputFilter{
		Filters: []validation.FilterInterface{&validation.StringTrimFilter{}},
		Validators: []validation.ValidatorInterface{
			&validation.NotEmpty{},
			&validation.StringLength{Min: 0, Max: contentReportMessageMaxLength},
		},
	}

	message, problems, err := messageFilter.IsValidString(rawMessage)
	if err != nil {
		return "", status.Error(codes.Internal, err.Error())
	}

	fv := make([]*errdetails.BadRequest_FieldViolation, 0)
	for _, p := range problems {
		fv = append(fv, &errdetails.BadRequest_FieldViolation{Field: "message", Description: p})
	}

	if len(fv) > 0 {
		return "", grpcerrors.FieldViolations(fv)
	}

	return message, nil
}

func validateResolution(resolution string) error {
	validator := validation.StringLength{Max: contentReportMessageMaxLength}

	problems, err := validator.IsValidString(resolution)
	if err != nil {
		return status.Error(codes.Internal, err.Error())
	}

	if len(problems) > 0 {
		return grpcerrors.FieldViolations(
			[]*errdetails.BadRequest_FieldViolation{{Field: "resolution", Description: problems[0]}},
		)
	}

	return nil
}

func contentReportRowToGRPC(row schema.ContentReportRow) *pb.ContentReport {
	out := &pb.ContentReport{
		Id:         row.ID,
		EntityType: pb.ContentReportEntityType(row.EntityType),
		EntityId:   row.EntityID,
		Reason:     pb.ContentReportReason(row.Reason),
		Message:    row.Message,
		Status:     pb.ContentReportStatus(row.Status),
		CreateTime: timestamppb.New(row.CreatedAt),
		Resolution: row.Resolution,
	}

	if row.ReporterID.Valid {
		out.ReporterId = row.ReporterID.Int64
	}

	if row.ResolvedBy.Valid {
		out.ResolvedBy = row.ResolvedBy.Int64
	}

	if row.ResolvedAt.Valid {
		out.ResolveTime = timestamppb.New(row.ResolvedAt.Time)
	}

	return out
}

func reportFilters(in *pb.ContentReportsRequest) (contentreport.ListOptions, error) {
	var statusFilter schema.ContentReportStatus

	switch in.GetStatus() {
	case pb.ContentReportStatus_CONTENT_REPORT_STATUS_OPEN:
		statusFilter = schema.ContentReportStatusOpen
	case pb.ContentReportStatus_CONTENT_REPORT_STATUS_ACCEPTED:
		statusFilter = schema.ContentReportStatusAccepted
	case pb.ContentReportStatus_CONTENT_REPORT_STATUS_REJECTED:
		statusFilter = schema.ContentReportStatusRejected
	case pb.ContentReportStatus_CONTENT_REPORT_STATUS_UNSPECIFIED:
	default:
		return contentreport.ListOptions{}, status.Error(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	}

	entityTypeFilter, valid := reportEntityTypeFromGRPC(in.GetEntityType())
	if !valid && in.GetEntityType() != pb.ContentReportEntityType_CONTENT_REPORT_ENTITY_TYPE_UNSPECIFIED {
		return contentreport.ListOptions{}, status.Error(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	}

	return contentreport.ListOptions{Status: statusFilter, EntityType: entityTypeFilter, Page: in.GetPage()}, nil
}
