package autowp

import (
	"context"
	"errors"
	"fmt"
	"net"

	"github.com/autowp/goautowp/api/pb"
	authn "github.com/autowp/goautowp/internal/auth"
	"github.com/autowp/goautowp/internal/comments"
	"github.com/autowp/goautowp/internal/compliance"
	"github.com/autowp/goautowp/internal/config"
	"github.com/autowp/goautowp/internal/contentreport"
	"github.com/autowp/goautowp/internal/feedback"
	"github.com/autowp/goautowp/internal/pictures"
	"github.com/autowp/goautowp/internal/statistics"
	"github.com/autowp/goautowp/internal/timezones"
	"github.com/autowp/goautowp/internal/transport/grpc/grpcerrors"
	"github.com/autowp/goautowp/internal/transport/grpc/ipextractor"
	"github.com/autowp/goautowp/internal/users"
	"github.com/autowp/goautowp/internal/util"
	"github.com/autowp/goautowp/internal/validation"
	"github.com/google/uuid"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
)

const (
	feedbackContactLimit = 255
	feedbackMessageLimit = 65536
	feedbackMessageField = "message"
	feedbackNameField    = "name"
)

type Server struct {
	pb.UnimplementedAutowpServer

	statistics *statistics.Repository

	auth                 *authn.Service
	reCaptchaConfig      config.RecaptchaConfig
	comments             *comments.Repository
	ipExtractor          *ipextractor.Extractor
	feedback             *feedback.Repository
	contentReports       *contentreport.Repository
	complianceRepository *compliance.Repository
	picturesRepository   *pictures.Repository
	captchaEnabled       bool
}

type ServerDependencies struct {
	Statistics           *statistics.Repository
	Auth                 *authn.Service
	RecaptchaConfig      config.RecaptchaConfig
	Comments             *comments.Repository
	IPExtractor          *ipextractor.Extractor
	Feedback             *feedback.Repository
	ContentReports       *contentreport.Repository
	ComplianceRepository *compliance.Repository
	PicturesRepository   *pictures.Repository
	CaptchaEnabled       bool
}

func NewServer(deps ServerDependencies) *Server {
	return &Server{
		statistics:           deps.Statistics,
		auth:                 deps.Auth,
		reCaptchaConfig:      deps.RecaptchaConfig,
		comments:             deps.Comments,
		ipExtractor:          deps.IPExtractor,
		feedback:             deps.Feedback,
		contentReports:       deps.ContentReports,
		complianceRepository: deps.ComplianceRepository,
		picturesRepository:   deps.PicturesRepository,
		captchaEnabled:       deps.CaptchaEnabled,
	}
}

func (s *Server) GetModerationSummary(
	ctx context.Context, _ *pb.GetModerationSummaryRequest,
) (*pb.GetModerationSummaryResponse, error) {
	user, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if !util.Contains(user.Roles, users.RoleModer) {
		return nil, status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	counts, err := s.statistics.ModerationSummary(ctx)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &pb.GetModerationSummaryResponse{
		Inbox:      counts.Inbox,
		Similar:    counts.Similar,
		Attention:  counts.Attention,
		Reports:    counts.Reports,
		Objections: counts.Objections,
	}, nil
}

func (s *Server) GetReCaptchaConfig(context.Context, *emptypb.Empty) (*pb.ReCaptchaConfig, error) {
	return &pb.ReCaptchaConfig{
		PublicKey: s.reCaptchaConfig.PublicKey,
		Enabled:   s.captchaEnabled,
	}, nil
}

func (s *Server) GetIP(ctx context.Context, in *pb.GetIPRequest) (*pb.IP, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	// An empty address means "my own IP" - what the Access denied page asks for to show a banned
	// visitor why. This method is exempt from the ban interceptor for the same reason.
	ip := userCtx.IP
	if in.GetIpAddress() != "" {
		ip = net.ParseIP(in.GetIpAddress())
	}

	if ip == nil {
		return nil, status.Errorf(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	}

	m := make(map[string]bool)
	for _, e := range in.GetFields() {
		m[e] = true
	}

	result, err := s.ipExtractor.Extract(ctx, ip, m, userCtx.UserID, userCtx.Roles)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return result, nil
}

func (s *Server) CreateFeedback(
	ctx context.Context,
	in *pb.CreateFeedbackRequest,
) (*emptypb.Empty, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	fb := in.GetFeedback()
	if fb == nil {
		return nil, grpcerrors.FieldViolations([]*errdetails.BadRequest_FieldViolation{
			{Field: "feedback", Description: validation.NotEmptyIsEmpty},
		})
	}

	fv, err := validateFeedback(fb)
	if err != nil {
		return nil, err
	}

	if len(fv) > 0 {
		return nil, grpcerrors.FieldViolations(fv)
	}

	requestID := in.GetRequestId()
	if requestID != "" {
		id, parseErr := uuid.Parse(requestID)
		if parseErr != nil {
			return nil, status.Error(codes.InvalidArgument, "invalid feedback request ID")
		}

		requestID = id.String()
	}

	opts := feedback.CreateFeedbackRequest{
		Name:       fb.GetName(),
		Email:      fb.GetEmail(),
		Message:    fb.GetMessage(),
		RequestID:  requestID,
		ReporterID: userCtx.UserID,
	}
	if s.captchaEnabled {
		if requestID != "" {
			accepted, lookupErr := s.feedback.Accepted(ctx, opts)
			if lookupErr != nil {
				return nil, status.Error(codes.Internal, lookupErr.Error())
			}

			if accepted {
				return &emptypb.Empty{}, nil
			}
		}

		if err := validateSubmissionCaptcha(fb.GetCaptcha(), userCtx.IP.String()); err != nil {
			return nil, err
		}
	}

	err = s.feedback.Create(ctx, opts)
	switch {
	case errors.Is(err, feedback.ErrPending):
		return nil, status.Error(codes.Aborted, err.Error())
	case errors.Is(err, feedback.ErrConflict):
		return nil, status.Error(codes.AlreadyExists, err.Error())
	case err != nil:
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &emptypb.Empty{}, nil
}

func (s *Server) GetTimezones(context.Context, *emptypb.Empty) (*pb.Timezones, error) {
	return &pb.Timezones{Timezones: timezones.List()}, nil
}

func validateFeedback(
	feedback *pb.Feedback,
) ([]*errdetails.BadRequest_FieldViolation, error) {
	var (
		result   = make([]*errdetails.BadRequest_FieldViolation, 0)
		problems []string
		err      error
	)

	nameInputFilter := validation.InputFilter{
		Filters: []validation.FilterInterface{&validation.StringTrimFilter{}},
		Validators: []validation.ValidatorInterface{
			&validation.NotEmpty{}, &validation.StringLength{Max: feedbackContactLimit},
		},
	}

	feedback.Name, problems, err = nameInputFilter.IsValidString(feedback.GetName())
	if err != nil {
		return nil, fmt.Errorf("autowp.validateFeedback: name: %w", err)
	}

	for _, fv := range problems {
		result = append(result, &errdetails.BadRequest_FieldViolation{
			Field:       feedbackNameField,
			Description: fv,
		})
	}

	emailInputFilter := validation.InputFilter{
		Filters: []validation.FilterInterface{&validation.StringTrimFilter{}},
		Validators: []validation.ValidatorInterface{
			&validation.NotEmpty{},
			&validation.StringLength{Max: feedbackContactLimit},
			&validation.EmailAddress{},
		},
	}

	feedback.Email, problems, err = emailInputFilter.IsValidString(feedback.GetEmail())
	if err != nil {
		return nil, fmt.Errorf("autowp.validateFeedback: email: %w", err)
	}

	for _, fv := range problems {
		result = append(result, &errdetails.BadRequest_FieldViolation{
			Field:       "email",
			Description: fv,
		})
	}

	messageInputFilter := validation.InputFilter{
		Filters: []validation.FilterInterface{&validation.StringTrimFilter{}},
		Validators: []validation.ValidatorInterface{
			&validation.NotEmpty{}, &validation.StringLength{Max: feedbackMessageLimit},
		},
	}

	feedback.Message, problems, err = messageInputFilter.IsValidString(feedback.GetMessage())
	if err != nil {
		return nil, fmt.Errorf("autowp.validateFeedback: message: %w", err)
	}

	for _, fv := range problems {
		result = append(result, &errdetails.BadRequest_FieldViolation{
			Field:       feedbackMessageField,
			Description: fv,
		})
	}

	return result, nil
}

func validateSubmissionCaptcha(token, ip string) error {
	filter := validation.InputFilter{
		Filters:    []validation.FilterInterface{&validation.StringTrimFilter{}},
		Validators: []validation.ValidatorInterface{&validation.NotEmpty{}, &validation.Recaptcha{ClientIP: ip}},
	}

	_, problems, err := filter.IsValidString(token)
	if err != nil {
		return status.Error(codes.Internal, err.Error())
	}

	if len(problems) == 0 {
		return nil
	}

	fields := make([]*errdetails.BadRequest_FieldViolation, 0, len(problems))
	for _, problem := range problems {
		fields = append(fields, &errdetails.BadRequest_FieldViolation{Field: "captcha", Description: problem})
	}

	return grpcerrors.FieldViolations(fields)
}
