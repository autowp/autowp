package comments

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/autowp/goautowp/api/pb"
	authn "github.com/autowp/goautowp/internal/auth"
	"github.com/autowp/goautowp/internal/comments"
	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/transport/grpc/commentextractor"
	"github.com/autowp/goautowp/internal/transport/grpc/commentmapper"
	"github.com/autowp/goautowp/internal/transport/grpc/grpcerrors"
	"github.com/autowp/goautowp/internal/transport/grpc/userextractor"
	"github.com/autowp/goautowp/internal/users"
	"github.com/autowp/goautowp/internal/util"
	"github.com/autowp/goautowp/internal/validation"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	commentMessageField = "message"
	maxMessageIDs       = 500
	defaultMessageLimit = 50
)

type Server struct {
	pb.UnimplementedCommentsServer

	broker string

	auth             *authn.Service
	repository       *comments.Repository
	usersRepository  *users.Repository
	messageExtractor *commentextractor.Extractor
	userExtractor    *userextractor.Extractor
}

func NewServer(
	auth *authn.Service,
	commentsRepository *comments.Repository,
	usersRepository *users.Repository,
	messageExtractor *commentextractor.Extractor,
	userExtractor *userextractor.Extractor,
	broker string,
) *Server {
	return &Server{
		broker:           broker,
		auth:             auth,
		repository:       commentsRepository,
		usersRepository:  usersRepository,
		messageExtractor: messageExtractor,
		userExtractor:    userExtractor,
	}
}

func (s *Server) GetCommentVotes(
	ctx context.Context,
	in *pb.GetCommentVotesRequest,
) (*pb.CommentVoteItems, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if in.GetCommentId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	}

	votes, err := s.repository.GetVotes(ctx, in.GetCommentId())
	if errors.Is(err, sql.ErrNoRows) {
		return nil, status.Error(codes.NotFound, grpcerrors.NotFoundMessage)
	}

	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	rows := make([]schema.UsersRow, 0, len(votes.PositiveVotes)+len(votes.NegativeVotes))
	rows = append(rows, votes.PositiveVotes...)
	rows = append(rows, votes.NegativeVotes...)

	extractedUsers, err := s.userExtractor.ExtractRows(ctx, rows, nil, userCtx.UserID, userCtx.Roles)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	result := make([]*pb.CommentVote, 0, len(extractedUsers))
	for idx, extracted := range extractedUsers {
		value := pb.CommentVote_POSITIVE
		if idx >= len(votes.PositiveVotes) {
			value = pb.CommentVote_NEGATIVE
		}

		result = append(result, &pb.CommentVote{
			Value: value,
			User:  extracted,
		})
	}

	return &pb.CommentVoteItems{
		Items: result,
	}, nil
}

func (s *Server) Subscribe(ctx context.Context, in *pb.CommentsSubscribeRequest) (*emptypb.Empty, error) {
	return s.topicAction(ctx, in, s.repository.Subscribe)
}

func (s *Server) UnSubscribe(ctx context.Context, in *pb.CommentsUnSubscribeRequest) (*emptypb.Empty, error) {
	return s.topicAction(ctx, in, s.repository.UnSubscribe)
}

func (s *Server) View(ctx context.Context, in *pb.CommentsViewRequest) (*emptypb.Empty, error) {
	return s.topicAction(
		ctx,
		in,
		func(ctx context.Context, userID int64, kind schema.CommentMessageType, itemID int64) error {
			return s.repository.View(ctx, userID, kind, itemID, in.GetThroughMessageId())
		},
	)
}

func (s *Server) UpdateComment(ctx context.Context, in *pb.UpdateCommentRequest) (*pb.UpdateCommentResponse, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if userCtx.UserID == 0 {
		return nil, status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	comment := in.GetComment()
	if comment.GetId() <= 0 {
		return nil, status.Errorf(codes.InvalidArgument, "id is zero")
	}

	paths := in.GetUpdateMask().GetPaths()
	if len(paths) != 1 {
		return nil, status.Error(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	}

	if paths[0] == "deleted" {
		return s.updateDeletion(ctx, in, userCtx.UserID, util.Contains(userCtx.Roles, users.RoleCommentsModer))
	}

	if paths[0] != "text" {
		return nil, status.Error(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	}

	message, problems, err := commentMessageInputFilter.IsValidString(comment.GetText())
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	if len(problems) > 0 {
		fvs := make([]*errdetails.BadRequest_FieldViolation, 0, len(problems))
		for _, problem := range problems {
			fvs = append(fvs, &errdetails.BadRequest_FieldViolation{
				Field:       commentMessageField,
				Description: problem,
			})
		}

		return nil, grpcerrors.FieldViolations(fvs)
	}

	revision := in.GetExpectedTextRevision()
	if revision == "" {
		revision = util.TextRevision(in.GetExpectedText())
	} else if in.GetExpectedText() != "" {
		return nil, status.Error(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	}

	updated, err := s.repository.UpdateMessage(ctx, comment.GetId(), userCtx.UserID, message, revision)
	if err != nil {
		return nil, commentWriteError(err)
	}

	response := &pb.UpdateCommentResponse{Text: message}
	if updated.Valid {
		response.UpdateTime = timestamppb.New(updated.Time)
	}

	return response, nil
}

func commentWriteError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, comments.ErrMessageNotFound):
		return status.Error(codes.NotFound, err.Error())
	case errors.Is(err, comments.ErrMessageChanged):
		return status.Error(codes.Aborted, err.Error())
	case errors.Is(err, comments.ErrNotMessageAuthor):
		return status.Error(codes.PermissionDenied, err.Error())
	case errors.Is(err, comments.ErrMessageLocked), errors.Is(err, comments.ErrMessageIsDeleted):
		return status.Error(codes.FailedPrecondition, err.Error())
	default:
		return status.Error(codes.Internal, err.Error())
	}
}

func (s *Server) MoveComment(
	ctx context.Context,
	in *pb.CommentsMoveCommentRequest,
) (*emptypb.Empty, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if userCtx.UserID == 0 {
		return nil, status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	if !util.Contains(userCtx.Roles, users.RoleForumsModer) {
		return nil, status.Errorf(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	kind, err := commentmapper.TypeFromProto(in.GetTypeId())
	if err != nil || kind == 0 || in.GetExpectedTopicId() <= 0 || in.GetCommentId() <= 0 || in.GetItemId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	}

	err = s.repository.MoveMessage(ctx, in.GetCommentId(), in.GetExpectedTopicId(), kind, in.GetItemId())
	switch {
	case errors.Is(err, comments.ErrMessageNotFound), errors.Is(err, sql.ErrNoRows):
		return nil, status.Error(codes.NotFound, grpcerrors.NotFoundMessage)
	case errors.Is(err, comments.ErrMessageChanged):
		return nil, commentWriteError(err)
	case errors.Is(err, comments.ErrNonForumMessage):
		return nil, status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	case errors.Is(err, comments.ErrForumsTopicClosed), errors.Is(err, comments.ErrPictureRemoved):
		return nil, status.Error(codes.FailedPrecondition, err.Error())
	case err != nil:
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &emptypb.Empty{}, nil
}

func (s *Server) VoteComment(
	ctx context.Context,
	in *pb.CommentsVoteCommentRequest,
) (*pb.CommentsVoteCommentResponse, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if userCtx.UserID == 0 {
		return nil, status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	votes, err := s.repository.VoteComment(ctx, userCtx.UserID, in.GetCommentId(), in.GetVote())
	if errors.Is(err, comments.ErrInvalidVote) {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}

	if errors.Is(err, sql.ErrNoRows) {
		return nil, status.Error(codes.NotFound, grpcerrors.NotFoundMessage)
	}

	if errors.Is(err, comments.ErrSelfVote) || errors.Is(err, comments.ErrVoteLimit) {
		return nil, status.Error(codes.PermissionDenied, err.Error())
	}

	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &pb.CommentsVoteCommentResponse{
		Votes: votes,
	}, nil
}

// commentMessageInputFilter trims and length-checks a comment body. Shared by Add and
// UpdateComment so both enforce the same rules.
var commentMessageInputFilter = validation.InputFilter{
	Filters: []validation.FilterInterface{&validation.StringTrimFilter{}},
	Validators: []validation.ValidatorInterface{
		&validation.NotEmpty{},
		&validation.StringLength{Min: 0, Max: comments.MaxMessageLength},
	},
}

func validateAddCommentRequest(request *pb.AddCommentRequest) ([]*errdetails.BadRequest_FieldViolation, error) {
	var (
		result   = make([]*errdetails.BadRequest_FieldViolation, 0)
		problems []string
		err      error
	)

	request.Message, problems, err = commentMessageInputFilter.IsValidString(request.GetMessage())
	if err != nil {
		return nil, fmt.Errorf("comments.validateAddCommentRequest: IsValidString: %w", err)
	}

	for _, fv := range problems {
		result = append(result, &errdetails.BadRequest_FieldViolation{
			Field:       commentMessageField,
			Description: fv,
		})
	}

	return result, nil
}

func (s *Server) Add(
	ctx context.Context,
	in *pb.AddCommentRequest,
) (*pb.AddCommentResponse, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if userCtx.UserID == 0 {
		return nil, status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	InvalidParams, err := validateAddCommentRequest(in)
	if err != nil {
		return nil, err
	}

	if len(InvalidParams) > 0 {
		return nil, grpcerrors.FieldViolations(InvalidParams)
	}

	commentsType, err := commentmapper.TypeFromProto(in.GetTypeId())
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}

	if in.GetResolve() && !util.Contains(userCtx.Roles, users.RoleModer) {
		return nil, status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	if (in.GetResolve() && in.GetParentId() == 0) || in.GetParentId() < 0 || in.GetItemId() <= 0 || commentsType == 0 {
		return nil, status.Error(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	}

	messageID, err := s.repository.Add(ctx, comments.AddOptions{
		CheckInterval:      true,
		RequestID:          in.GetRequestId(),
		TypeID:             commentsType,
		ItemID:             in.GetItemId(),
		ParentID:           in.GetParentId(),
		UserID:             userCtx.UserID,
		Message:            in.GetMessage(),
		RemoteAddr:         userCtx.IP.String(),
		ModeratorAttention: in.GetModeratorAttention(),
		ResolveParent:      in.GetResolve(),
		RecordActivity:     true,
		Notify:             true,
	})
	if errors.Is(err, comments.ErrTooOften) {
		return nil, grpcerrors.FieldViolations(
			[]*errdetails.BadRequest_FieldViolation{{Field: commentMessageField, Description: "Too often"}},
		)
	}

	if errors.Is(err, comments.ErrRequestID) {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}

	if errors.Is(err, comments.ErrSubmissionConflict) {
		return nil, status.Error(codes.AlreadyExists, err.Error())
	}

	if errors.Is(err, comments.ErrForumsTopicClosed) {
		return nil, status.Error(codes.FailedPrecondition, err.Error())
	}

	if errors.Is(err, comments.ErrPictureRemoved) || errors.Is(err, sql.ErrNoRows) {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}

	if err != nil {
		return nil, commentWriteError(err)
	}

	if messageID == 0 {
		return nil, status.Errorf(codes.Internal, "Message add failed")
	}

	return &pb.AddCommentResponse{
		Id: messageID,
	}, nil
}

func (s *Server) GetMessagePage(
	ctx context.Context, in *pb.GetMessagePageRequest,
) (*pb.CommentMessagePage, error) {
	itemID, typeID, page, err := s.repository.MessagePage(ctx, in.GetMessageId(), in.GetPerPage())
	if errors.Is(err, comments.ErrInvalidPageSize) {
		return nil, status.Error(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	}

	if errors.Is(err, comments.ErrMessageNotFound) {
		return nil, status.Error(codes.NotFound, grpcerrors.NotFoundMessage)
	}

	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	convertedTypeID, err := commentmapper.TypeToProto(typeID)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &pb.CommentMessagePage{
		TypeId: convertedTypeID,
		ItemId: itemID,
		Page:   page,
	}, nil
}

func (s *Server) GetMessage(
	ctx context.Context,
	in *pb.GetMessageRequest,
) (*pb.CommentMessage, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if in.GetId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	}

	canViewIP := util.Contains(userCtx.Roles, users.RoleModer)

	fields := in.GetFields()
	if fields == nil {
		fields = &pb.CommentMessageFields{}
	}

	row, err := s.repository.Message(
		ctx,
		in.GetId(),
		fields.GetPreview() || fields.GetText(),
		fields.GetVote(),
		canViewIP,
	)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	if row == nil {
		return nil, status.Errorf(codes.NotFound, grpcerrors.NotFoundMessage)
	}

	result, err := s.messageExtractor.Extract(
		ctx,
		row,
		userCtx.UserID,
		userCtx.Roles,
		canViewIP,
		fields,
	)

	return result, errutil.Wrap(err, "comments.GetMessage: Extract")
}

func (s *Server) GetMessages(
	ctx context.Context,
	in *pb.GetMessagesRequest,
) (*pb.CommentMessages, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if invalidMessageQuery(in) {
		return nil, status.Error(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	}

	isModer := util.Contains(userCtx.Roles, users.RoleModer)
	canViewIP := isModer

	typeID, err := commentmapper.TypeFromProto(in.GetTypeId())
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}

	fields := in.GetFields()
	if fields == nil {
		fields = &pb.CommentMessageFields{}
	}

	options := comments.Request{
		IDs:            in.GetIds(),
		SkipPaginator:  in.GetSkipPaginator(),
		ExcludeDeleted: in.GetExcludeDeleted(),
		ItemID:         in.GetItemId(),
		TypeID:         typeID,
		ParentID:       in.GetParentId(),
		NoParents:      in.GetNoParents(),
		UserID:         in.GetUserId(),
		OrderBy:        comments.OrderByDateAsc,
		FetchMessage:   fields.GetPreview() || fields.GetText(),
		FetchVote:      fields.GetVote(),
		FetchIP:        canViewIP,
		Page:           in.GetPage(),
	}

	switch in.GetOrder() {
	case pb.GetMessagesRequest_VOTE_DESC:
		options.OrderBy = comments.OrderByVoteDesc
	case pb.GetMessagesRequest_VOTE_ASC:
		options.OrderBy = comments.OrderByVoteAsc
	case pb.GetMessagesRequest_DATE_DESC:
		options.OrderBy = comments.OrderByDateDesc
	case pb.GetMessagesRequest_DATE_ASC, pb.GetMessagesRequest_DEFAULT:
		options.OrderBy = comments.OrderByDateAsc
	}

	if isModer {
		if err := s.applyModeratorFilters(ctx, in, &options); err != nil {
			return nil, err
		}

		if in.GetUserIdentity() != "" && options.UserID == 0 {
			return &pb.CommentMessages{Paginator: &pb.Pages{}}, nil
		}
	} else if in.GetItemId() == 0 && in.GetUserId() == 0 {
		return nil, status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	options.PerPage = in.GetLimit()
	if options.PerPage == 0 {
		options.PerPage = defaultMessageLimit
		if len(in.GetIds()) > defaultMessageLimit {
			options.PerPage = maxMessageIDs
		}
	}

	rows, pages, err := s.repository.Messages(ctx, options)
	if err != nil {
		return nil, fmt.Errorf("comments.GetMessages: Messages: %w", err)
	}

	msgs, err := s.messageExtractor.ExtractRows(ctx, rows, userCtx.UserID, userCtx.Roles, canViewIP, fields)
	if err != nil {
		return nil, fmt.Errorf("comments.GetMessages: ExtractRows: %w", err)
	}

	return &pb.CommentMessages{
		Items: msgs,
		Paginator: &pb.Pages{
			PageCount:      pages.PageCount,
			Current:        pages.Current,
			TotalItemCount: pages.TotalItemCount,
		},
	}, nil
}

type topicRequest interface {
	GetTypeId() pb.CommentsType
	GetItemId() int64
}

func (s *Server) topicAction(
	ctx context.Context,
	in topicRequest,
	action func(context.Context, int64, schema.CommentMessageType, int64) error,
) (*emptypb.Empty, error) {
	user, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if user.UserID == 0 {
		return nil, status.Error(codes.Unauthenticated, grpcerrors.UnauthenticatedMessage)
	}

	if view, ok := in.(*pb.CommentsViewRequest); ok &&
		view.GetThroughMessageId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	}

	kind, err := commentmapper.TypeFromProto(in.GetTypeId())
	if err != nil || kind == 0 || in.GetItemId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	}

	err = s.repository.AssertItem(ctx, kind, in.GetItemId())
	if errors.Is(err, sql.ErrNoRows) || errors.Is(err, comments.ErrPictureRemoved) {
		return nil, status.Error(codes.NotFound, grpcerrors.NotFoundMessage)
	}

	if err != nil && !errors.Is(err, comments.ErrForumsTopicClosed) {
		return nil, status.Error(codes.Internal, err.Error())
	}

	if err = action(ctx, user.UserID, kind, in.GetItemId()); err != nil {
		return nil, commentWriteError(err)
	}

	return &emptypb.Empty{}, nil
}

func (s *Server) applyModeratorFilters(
	ctx context.Context,
	in *pb.GetMessagesRequest,
	options *comments.Request,
) error {
	var err error

	if len(in.GetUserIdentity()) > 0 {
		options.UserID, err = s.usersRepository.UserIDByIdentity(ctx, in.GetUserIdentity())
		if err != nil {
			return status.Errorf(codes.Internal, "%v", err)
		}
	}

	if in.GetModeratorAttention() != pb.ModeratorAttention_NONE {
		ma, err := commentmapper.ModeratorAttentionFromProto(in.GetModeratorAttention())
		if err != nil {
			return status.Errorf(codes.InvalidArgument, "%v", err)
		}

		options.ModeratorAttention = ma
	}

	if in.GetPicturesOfItemId() > 0 {
		options.PicturesOfItemID = in.GetPicturesOfItemId()
	}

	return nil
}

func invalidMessageQuery(in *pb.GetMessagesRequest) bool {
	return in.GetLimit() > maxMessageIDs || in.GetLimit() < 0 || in.GetPage() < 0 ||
		(in.GetSkipPaginator() && (in.GetPage() > 1 || in.GetLimit() == 0)) ||
		!validMessageIDs(in.GetIds()) ||
		in.GetItemId() < 0 || in.GetUserId() < 0 ||
		in.GetParentId() < 0 ||
		in.GetPicturesOfItemId() < 0
}

func validMessageIDs(ids []int64) bool {
	if len(ids) > maxMessageIDs {
		return false
	}

	for _, id := range ids {
		if id <= 0 {
			return false
		}
	}

	return true
}

func (s *Server) updateDeletion(
	ctx context.Context,
	in *pb.UpdateCommentRequest,
	userID int64,
	isModer bool,
) (*pb.UpdateCommentResponse, error) {
	var err error

	result := &pb.UpdateCommentResponse{}

	comment := in.GetComment()
	if comment.GetDeleted() {
		// An author may delete their own comment; only a moderator can delete anyone's (with a
		// reason and a notification - see QueueDeleteMessage).
		if isModer {
			var at time.Time

			at, err = s.repository.QueueDeleteMessage(ctx, comment.GetId(), userID, in.GetDeleteReason(), s.broker)
			if !at.IsZero() {
				result.DeletedAt = timestamppb.New(at)
			}
		} else {
			var deletion comments.Deletion

			deletion, err = s.repository.DeleteMessageByAuthor(ctx, comment.GetId(), userID)
			result.Removed = deletion.Removed
			result.TopicDeleted = deletion.TopicDeleted
		}
	} else {
		if !isModer {
			return nil, status.Errorf(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
		}

		var expected time.Time

		if at := in.GetExpectedDeletedAt(); at != nil {
			if !at.IsValid() {
				return nil, status.Error(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
			}

			expected = at.AsTime()
		}

		err = s.repository.RestoreMessage(ctx, comment.GetId(), expected)
	}

	if err != nil {
		return nil, commentWriteError(err)
	}

	return result, nil
}
