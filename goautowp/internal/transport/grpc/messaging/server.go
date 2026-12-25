package messaging

import (
	"context"
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/autowp/goautowp/api/pb"
	authn "github.com/autowp/goautowp/internal/auth"
	"github.com/autowp/goautowp/internal/messaging"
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

const dialogFolder = "dialog"

const messageMessageField = "message"

type Server struct {
	pb.UnimplementedMessagingServer

	repository *messaging.Repository
	auth       *authn.Service
}

func NewServer(repository *messaging.Repository, auth *authn.Service) *Server {
	return &Server{
		repository: repository,
		auth:       auth,
	}
}

func (s *Server) GetMessagesNewCount(
	ctx context.Context,
	_ *emptypb.Empty,
) (*pb.MessageNewCount, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if userCtx.UserID == 0 {
		return nil, status.Errorf(codes.Unauthenticated, grpcerrors.UnauthenticatedMessage)
	}

	count, err := s.repository.GetUserNewMessagesCount(ctx, userCtx.UserID)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &pb.MessageNewCount{
		Count: count,
	}, nil
}

func (s *Server) GetMessagesSummary(
	ctx context.Context,
	_ *emptypb.Empty,
) (*pb.MessageSummary, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if userCtx.UserID == 0 {
		return nil, status.Errorf(codes.Unauthenticated, grpcerrors.UnauthenticatedMessage)
	}

	summary, err := s.repository.GetSummary(ctx, userCtx.UserID)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &pb.MessageSummary{
		InboxCount:     summary.InboxCount,
		InboxNewCount:  summary.InboxNewCount,
		SystemCount:    summary.SystemCount,
		SystemNewCount: summary.SystemNewCount,
		SentCount:      summary.SentCount,
	}, nil
}

func (s *Server) DeleteMessage(
	ctx context.Context,
	in *pb.MessagingDeleteMessage,
) (*emptypb.Empty, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if userCtx.UserID == 0 {
		return nil, status.Errorf(codes.Unauthenticated, grpcerrors.UnauthenticatedMessage)
	}

	if in.GetMessageId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	}

	ctx = messaging.WithOrigin(ctx, userCtx.UserID, in.GetClientId())

	err = s.repository.DeleteMessage(ctx, userCtx.UserID, in.GetMessageId())
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &emptypb.Empty{}, nil
}

func (s *Server) ClearFolder(
	ctx context.Context,
	in *pb.MessagingClearFolder,
) (*emptypb.Empty, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if userCtx.UserID == 0 {
		return nil, status.Errorf(codes.Unauthenticated, grpcerrors.UnauthenticatedMessage)
	}

	ctx = messaging.WithOrigin(ctx, userCtx.UserID, in.GetClientId())
	switch in.GetFolder() {
	case "sent":
		err = s.repository.ClearSent(ctx, userCtx.UserID)
		if err != nil {
			return nil, status.Error(codes.Internal, err.Error())
		}

	case "system":
		err = s.repository.ClearSystem(ctx, userCtx.UserID)
		if err != nil {
			return nil, status.Error(codes.Internal, err.Error())
		}
	default:
		return nil, status.Error(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	}

	return &emptypb.Empty{}, nil
}

func (s *Server) CreateMessage(
	ctx context.Context,
	in *pb.CreateMessageRequest,
) (*emptypb.Empty, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if userCtx.UserID == 0 {
		return nil, status.Errorf(codes.Unauthenticated, grpcerrors.UnauthenticatedMessage)
	}

	var (
		fvs      = make([]*errdetails.BadRequest_FieldViolation, 0)
		problems []string
	)

	message := in.GetMessage()
	messageText := message.GetText()

	messageInputFilter := validation.InputFilter{
		Filters:    []validation.FilterInterface{&validation.StringTrimFilter{}},
		Validators: []validation.ValidatorInterface{&validation.NotEmpty{}},
	}

	messageText, problems, err = messageInputFilter.IsValidString(messageText)
	if err != nil {
		return nil, fmt.Errorf("messaging.CreateMessage: IsValidString: %w", err)
	}

	if utf8.RuneCountInString(messageText) > messaging.MaxText {
		problems = append(problems, fmt.Sprintf(validation.StringLengthTooLong, messaging.MaxText))
	}

	for _, fv := range problems {
		fvs = append(fvs, &errdetails.BadRequest_FieldViolation{
			Field:       messageMessageField,
			Description: fv,
		})
	}

	if len(fvs) > 0 {
		return nil, grpcerrors.FieldViolations(fvs)
	}

	options := messaging.SendOptions{Admin: util.Contains(userCtx.Roles, users.RoleAdmin)}

	if raw := in.GetRequestId(); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil || id == uuid.Nil {
			return nil, status.Error(codes.InvalidArgument, "invalid request_id")
		}

		options.RequestID = id.String()
	}

	ctx = messaging.WithOrigin(ctx, userCtx.UserID, in.GetClientId())

	err = s.repository.Send(ctx, userCtx.UserID, message.GetToUserId(), messageText, options)
	if errors.Is(err, messaging.ErrSubmissionConflict) {
		return nil, status.Error(codes.AlreadyExists, err.Error())
	}

	if errors.Is(err, messaging.ErrParticipantNotFound) {
		return nil, status.Error(codes.NotFound, grpcerrors.NotFoundMessage)
	}

	if errors.Is(err, messaging.ErrSenderBlocked) {
		return nil, status.Error(codes.PermissionDenied, messaging.ErrSenderBlocked.Error())
	}

	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &emptypb.Empty{}, nil
}

func (s *Server) GetMessages(
	ctx context.Context,
	in *pb.MessagingGetMessagesRequest,
) (*pb.MessagingGetMessagesResponse, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if userCtx.UserID == 0 {
		return nil, status.Errorf(codes.Unauthenticated, grpcerrors.UnauthenticatedMessage)
	}

	if in.GetPage() < 0 || (in.GetFolder() == dialogFolder && in.GetUserId() <= 0) {
		return nil, status.Error(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	}

	ctx = messaging.WithOrigin(ctx, userCtx.UserID, in.GetClientId())

	var sendingBlocked bool

	admin := util.Contains(userCtx.Roles, users.RoleAdmin)
	if in.GetFolder() == dialogFolder {
		allowed, err := s.repository.CanSendTo(ctx, userCtx.UserID, in.GetUserId(), admin)
		if err != nil {
			return nil, status.Error(codes.Internal, err.Error())
		}

		sendingBlocked = !allowed
	}

	var (
		messages []messaging.Message
		pages    *util.Pages
	)

	switch in.GetFolder() {
	case "inbox":
		messages, pages, err = s.repository.GetInbox(
			ctx,
			userCtx.UserID,
			in.GetPage(),
			util.Contains(userCtx.Roles, users.RoleAdmin),
		)
	case "sent":
		messages, pages, err = s.repository.GetSentbox(ctx, userCtx.UserID, in.GetPage())
	case "system":
		messages, pages, err = s.repository.GetSystembox(ctx, userCtx.UserID, in.GetPage())
	case dialogFolder:
		messages, pages, err = s.repository.GetDialogbox(
			ctx,
			userCtx.UserID,
			in.GetUserId(),
			in.GetPage(),
		)
	default:
		return nil, status.Errorf(codes.InvalidArgument, "Unexpected folder value")
	}

	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	items := make([]*pb.Message, len(messages))

	for idx, msg := range messages {
		item := pb.Message{
			Id:              msg.ID,
			Text:            msg.Text,
			IsNew:           msg.IsNew,
			CanDelete:       msg.CanDelete,
			CanReply:        msg.CanReply && !sendingBlocked,
			CreateTime:      timestamppb.New(msg.Date),
			AllMessagesLink: msg.AllMessagesLink,
			DialogCount:     msg.DialogCount,
			ToUserId:        msg.ToUserID,
		}

		if msg.AuthorID != nil {
			item.AuthorId = *msg.AuthorID
		}

		if msg.DialogWithUserID != 0 {
			item.DialogWithUserId = msg.DialogWithUserID
		}

		items[idx] = &item
	}

	return &pb.MessagingGetMessagesResponse{
		Items: items,
		Paginator: &pb.Pages{
			PageCount:      pages.PageCount,
			Current:        pages.Current,
			TotalItemCount: pages.TotalItemCount,
		},
		SendingBlocked: sendingBlocked,
	}, nil
}
