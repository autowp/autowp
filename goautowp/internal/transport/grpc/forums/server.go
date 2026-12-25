package forums

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/autowp/goautowp/api/pb"
	authn "github.com/autowp/goautowp/internal/auth"
	"github.com/autowp/goautowp/internal/comments"
	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/forums"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/transport/grpc/commentextractor"
	"github.com/autowp/goautowp/internal/transport/grpc/grpcerrors"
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
	MaxTopicNameLength = 100

	topicNameField    = "name"
	topicMessageField = "message"
)

type Server struct {
	pb.UnimplementedForumsServer

	auth             *authn.Service
	forums           *forums.Repository
	messageExtractor *commentextractor.Extractor
}

func NewServer(
	auth *authn.Service,
	forums *forums.Repository,
	messageExtractor *commentextractor.Extractor,
) *Server {
	return &Server{
		auth:             auth,
		forums:           forums,
		messageExtractor: messageExtractor,
	}
}

func (s *Server) GetUserSummary(
	ctx context.Context,
	_ *emptypb.Empty,
) (*pb.ForumsUserSummary, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if userCtx.UserID == 0 {
		return nil, status.Errorf(codes.Unauthenticated, grpcerrors.UnauthenticatedMessage)
	}

	subscriptionsCount, err := util.CountResult32(
		s.forums.GetUserSummary(ctx, userCtx.UserID, util.Contains(userCtx.Roles, users.RoleForumsModer)),
	)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &pb.ForumsUserSummary{
		SubscriptionsCount: subscriptionsCount,
	}, nil
}

func (s *Server) CreateTopic(
	ctx context.Context,
	in *pb.CreateTopicRequest,
) (*pb.CreateTopicResponse, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if userCtx.UserID == 0 {
		return nil, status.Errorf(codes.Unauthenticated, grpcerrors.UnauthenticatedMessage)
	}

	if in.GetTopic().GetThemeId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	}

	InvalidParams, err := validateCreateTopicRequest(in)
	if err != nil {
		return nil, err
	}

	if len(InvalidParams) > 0 {
		return nil, grpcerrors.FieldViolations(InvalidParams)
	}

	topicID, err := s.forums.AddTopic(ctx, forums.NewTopic{
		ThemeID:   in.GetTopic().GetThemeId(),
		Name:      in.GetTopic().GetName(),
		Subscribe: in.GetTopic().GetSubscription(),
		Post: comments.AddOptions{
			CheckInterval:      true,
			RequestID:          in.GetRequestId(),
			UserID:             userCtx.UserID,
			Message:            in.GetMessage(),
			RemoteAddr:         userCtx.IP.String(),
			ModeratorAttention: in.GetModeratorAttention(),
		},
	})
	if errors.Is(err, comments.ErrTooOften) {
		return nil, grpcerrors.FieldViolations(
			[]*errdetails.BadRequest_FieldViolation{{Field: topicMessageField, Description: "Too often"}},
		)
	}

	if errors.Is(err, comments.ErrRequestID) {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}

	if errors.Is(err, comments.ErrSubmissionConflict) {
		return nil, status.Error(codes.AlreadyExists, err.Error())
	}

	if errors.Is(err, forums.ErrTopicsInThemeDisabled) {
		return nil, status.Error(codes.FailedPrecondition, err.Error())
	}

	if errors.Is(err, sql.ErrNoRows) {
		return nil, status.Error(codes.NotFound, grpcerrors.NotFoundMessage)
	}

	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &pb.CreateTopicResponse{
		Id: topicID,
	}, nil
}

func validateCreateTopicRequest(request *pb.CreateTopicRequest) ([]*errdetails.BadRequest_FieldViolation, error) {
	var (
		result   = make([]*errdetails.BadRequest_FieldViolation, 0)
		problems []string
		err      error
	)

	nameInputFilter := validation.InputFilter{
		Filters: []validation.FilterInterface{&validation.StringTrimFilter{}},
		Validators: []validation.ValidatorInterface{
			&validation.NotEmpty{},
			&validation.StringLength{Max: MaxTopicNameLength},
		},
	}

	if request.GetTopic() == nil {
		request.Topic = &pb.Topic{}
	}

	request.Topic.Name, problems, err = nameInputFilter.IsValidString(request.GetTopic().GetName())
	if err != nil {
		return nil, fmt.Errorf("forums.validateCreateTopicRequest: IsValidString: %w", err)
	}

	for _, fv := range problems {
		result = append(result, &errdetails.BadRequest_FieldViolation{
			Field:       topicNameField,
			Description: fv,
		})
	}

	msgInputFilter := validation.InputFilter{
		Filters: []validation.FilterInterface{&validation.StringTrimFilter{}},
		Validators: []validation.ValidatorInterface{
			&validation.NotEmpty{},
			&validation.StringLength{Max: comments.MaxMessageLength},
		},
	}

	request.Message, problems, err = msgInputFilter.IsValidString(request.GetMessage())
	if err != nil {
		return nil, fmt.Errorf("forums.validateCreateTopicRequest: IsValidString: %w", err)
	}

	for _, fv := range problems {
		result = append(result, &errdetails.BadRequest_FieldViolation{
			Field:       topicMessageField,
			Description: fv,
		})
	}

	return result, nil
}

func (s *Server) UpdateTopic(
	ctx context.Context,
	in *pb.UpdateTopicRequest,
) (*emptypb.Empty, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if userCtx.UserID == 0 {
		return nil, status.Errorf(codes.Unauthenticated, grpcerrors.UnauthenticatedMessage)
	}

	forumAdmin := util.Contains(userCtx.Roles, users.RoleForumsModer)
	if !forumAdmin {
		return nil, status.Errorf(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	values := in.GetTopic()
	if values.GetId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, "invalid topic id")
	}

	change, err := topicChange(in)
	if err != nil {
		return nil, err
	}

	if err := s.forums.UpdateTopic(ctx, values.GetId(), change); err != nil {
		if errors.Is(err, forums.ErrTopicChanged) {
			return nil, status.Error(codes.Aborted, err.Error())
		}

		if errors.Is(err, sql.ErrNoRows) {
			return nil, status.Error(codes.NotFound, grpcerrors.NotFoundMessage)
		}

		if errors.Is(err, forums.ErrTopicsInThemeDisabled) ||
			errors.Is(err, forums.ErrCantDeleteTopicWithModeratorAttention) {
			return nil, status.Error(codes.FailedPrecondition, err.Error())
		}

		return nil, status.Error(codes.Internal, err.Error())
	}

	return &emptypb.Empty{}, nil
}

func convertTheme(theme *schema.ForumsThemeRow) *pb.Theme {
	return &pb.Theme{
		Id:            theme.ID,
		Name:          theme.Name,
		TopicsCount:   theme.TopicsCount,
		MessagesCount: theme.MessagesCount,
		DisableTopics: theme.DisableTopics,
		Description:   theme.Description,
	}
}

func convertTopic(topic *schema.ForumsTopicRow) *pb.Topic {
	return &pb.Topic{
		Id:           topic.ID,
		Name:         topic.Name,
		Status:       topic.Status,
		OldMessages:  topic.Messages - topic.NewMessages,
		NewMessages:  topic.NewMessages,
		CreateTime:   timestamppb.New(topic.CreatedAt),
		UserId:       topic.UserID,
		ThemeId:      topic.ThemeID,
		Subscription: topic.Subscription, LastMessage: lastMessage(topic.ID, topic.ForumLastMessage),
	}
}

func (s *Server) GetTheme(
	ctx context.Context,
	in *pb.GetThemeRequest,
) (*pb.Theme, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if in.GetId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	}

	isModerator := util.Contains(userCtx.Roles, users.RoleForumsModer)

	theme, err := s.forums.Theme(ctx, in.GetId(), isModerator)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	if theme == nil {
		return nil, status.Error(codes.NotFound, "Theme not found")
	}

	return convertTheme(theme), nil
}

func (s *Server) ListThemes(
	ctx context.Context,
	in *pb.ListThemesRequest,
) (*pb.ListThemesResponse, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	isModerator := util.Contains(userCtx.Roles, users.RoleForumsModer)

	if err := s.validateThemeFilter(ctx, in.GetThemeId(), isModerator); err != nil {
		return nil, err
	}

	themes, err := s.forums.Themes(
		ctx,
		forums.ThemeOptions{
			ParentID:  in.GetThemeId(),
			Moderator: isModerator,
			Recursive: in.GetRecursive(),
			Summary:   in.GetIncludeSummary(),
		},
	)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	result := themeTree(themes, in)
	if in.GetIncludeSummary() {
		if err := s.summarize(ctx, result, isModerator); err != nil {
			return nil, status.Error(codes.Internal, err.Error())
		}
	}

	return &pb.ListThemesResponse{Items: result}, nil
}

func (s *Server) GetLastTopic(
	ctx context.Context,
	in *pb.GetThemeRequest,
) (*pb.Topic, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if in.GetId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	}

	isModerator := util.Contains(userCtx.Roles, users.RoleForumsModer)

	topic, err := s.forums.LastTopic(ctx, in.GetId(), userCtx.UserID, isModerator)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	if topic == nil {
		return nil, status.Error(codes.NotFound, "Topic not found")
	}

	return convertTopic(topic), nil
}

func (s *Server) GetLastMessage(
	ctx context.Context,
	in *pb.GetTopicRequest,
) (*pb.CommentMessage, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if in.GetId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	}

	isModerator := util.Contains(userCtx.Roles, users.RoleForumsModer)
	canViewIP := util.Contains(userCtx.Roles, users.RoleModer)

	row, err := s.forums.LastMessage(ctx, in.GetId(), isModerator, canViewIP)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	if row == nil {
		return nil, status.Error(codes.NotFound, "Message not found")
	}

	result, err := s.messageExtractor.Extract(
		ctx,
		row,
		userCtx.UserID,
		userCtx.Roles,
		canViewIP,
		&pb.CommentMessageFields{},
	)

	return result, errutil.Wrap(err, "forums.GetLastMessage: Extract")
}

func (s *Server) ListTopics(
	ctx context.Context,
	in *pb.ListTopicsRequest,
) (*pb.ListTopicsResponse, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	isModerator := util.Contains(userCtx.Roles, users.RoleForumsModer)

	if err := s.validateThemeFilter(ctx, in.GetThemeId(), isModerator); err != nil {
		return nil, err
	}

	topics, pages, err := s.forums.Topics(ctx, forums.TopicOptions{
		ThemeID:            in.GetThemeId(),
		UserID:             userCtx.UserID,
		Moderator:          isModerator,
		IncludeLastMessage: in.GetIncludeLastMessage(),
		Subscription:       in.GetSubscription(),
		Page:               in.GetPage(),
		Brief:              in.GetBrief(),
		OpenOnly:           in.GetOpenOnly(),
	})
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	result := make([]*pb.Topic, len(topics))
	for idx, topic := range topics {
		if in.GetBrief() {
			result[idx] = &pb.Topic{Id: topic.ID, Name: topic.Name}
		} else {
			result[idx] = convertTopic(topic)
		}
	}

	return &pb.ListTopicsResponse{
		Items: result,
		Paginator: &pb.Pages{
			PageCount:      pages.PageCount,
			Current:        pages.Current,
			TotalItemCount: pages.TotalItemCount,
		},
	}, nil
}

func (s *Server) GetTopic(
	ctx context.Context,
	in *pb.GetTopicRequest,
) (*pb.Topic, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if in.GetId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	}

	isModerator := util.Contains(userCtx.Roles, users.RoleForumsModer)

	topic, err := s.forums.Topic(ctx, in.GetId(), userCtx.UserID, isModerator)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	if topic == nil {
		return nil, status.Error(codes.NotFound, "Topic not found")
	}

	return convertTopic(topic), nil
}

func (s *Server) validateThemeFilter(ctx context.Context, id int64, moderator bool) error {
	if id < 0 {
		return status.Error(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	}

	if id == 0 {
		return nil
	}

	theme, err := s.forums.Theme(ctx, id, moderator)
	if err != nil {
		return status.Error(codes.Internal, err.Error())
	}

	if theme == nil {
		return status.Error(codes.NotFound, grpcerrors.NotFoundMessage)
	}

	return nil
}

func (s *Server) summarize(ctx context.Context, themes []*pb.Theme, moder bool) error {
	ids := make([]int64, 0, len(themes))

	byID := make(map[int64]*pb.Theme, len(themes))
	for _, theme := range themes {
		ids = append(ids, theme.GetId())
		byID[theme.GetId()] = theme
	}

	rows, err := s.forums.LastTopics(ctx, ids, moder)
	if err != nil {
		return fmt.Errorf("last topics: %w", err)
	}

	for _, row := range rows {
		byID[row.ParentID].LastTopic = &pb.Topic{
			Id:          row.ID,
			Name:        row.Name,
			LastMessage: lastMessage(row.ID, row.ForumLastMessage),
		}
	}

	return nil
}

func lastMessage(id int64, row schema.ForumLastMessage) *pb.CommentMessage {
	if !row.LastID.Valid {
		return nil
	}

	return &pb.CommentMessage{
		Id:         row.LastID.Int64,
		ItemId:     id,
		TypeId:     pb.CommentsType_FORUMS_TYPE_ID,
		AuthorId:   row.LastAuthor.Int64,
		CreateTime: timestamppb.New(row.LastTime.Time),
	}
}

// Build the visible hierarchy without walking it once per parent.
func themeTree(rows []*schema.ForumsThemeRow, in *pb.ListThemesRequest) []*pb.Theme {
	children := make(map[int64][]*pb.Theme)

	for _, row := range rows {
		parent := row.ParentID.Int64
		children[parent] = append(children[parent], convertTheme(row))
	}

	result := children[in.GetThemeId()]
	if in.GetRecursive() {
		for _, siblings := range children {
			for _, theme := range siblings {
				// Never link back into the requested root, even for malformed parent cycles.
				if theme.GetId() != in.GetThemeId() {
					theme.Subthemes = children[theme.GetId()]
				}
			}
		}
	} else if in.GetIncludeSummary() {
		for _, theme := range result {
			theme.Subthemes = children[theme.GetId()]
		}
	}

	return result
}

func topicChange(in *pb.UpdateTopicRequest) (forums.TopicUpdate, error) {
	change := forums.TopicUpdate{ExpectedThemeID: in.GetExpectedThemeId(), ExpectedStatus: in.GetExpectedStatus()}

	paths := in.GetUpdateMask().GetPaths()
	if len(paths) == 0 || change.ExpectedThemeID <= 0 ||
		(change.ExpectedStatus != "normal" && change.ExpectedStatus != "closed") {
		return change, status.Error(codes.InvalidArgument, "missing mask or original topic state")
	}

	for _, path := range paths {
		switch path {
		case "theme_id":
			theme := in.GetTopic().GetThemeId()
			if theme <= 0 {
				return change, status.Error(codes.InvalidArgument, "invalid theme")
			}

			change.ThemeID = &theme
		case "status":
			state := in.GetTopic().GetStatus()
			switch state {
			case string(schema.ForumsTopicStatusClosed),
				string(schema.ForumsTopicStatusNormal),
				string(schema.ForumsTopicStatusDeleted):
				change.Status = &state
			default:
				return change, status.Error(codes.InvalidArgument, "invalid topic status")
			}
		default:
			return change, status.Error(codes.InvalidArgument, "unsupported topic field")
		}
	}

	return change, nil
}
