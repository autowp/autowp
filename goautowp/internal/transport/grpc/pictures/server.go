package pictures

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"cloud.google.com/go/civil"
	"github.com/autowp/goautowp/api/pb"
	"github.com/autowp/goautowp/internal/audit"
	authn "github.com/autowp/goautowp/internal/auth"
	"github.com/autowp/goautowp/internal/catalogue"
	"github.com/autowp/goautowp/internal/comments"
	"github.com/autowp/goautowp/internal/compliance"
	"github.com/autowp/goautowp/internal/daypictures"
	"github.com/autowp/goautowp/internal/duplicatefinder"
	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/frontend"
	"github.com/autowp/goautowp/internal/hosts"
	"github.com/autowp/goautowp/internal/image/sampler"
	"github.com/autowp/goautowp/internal/inboxbrands"
	"github.com/autowp/goautowp/internal/itemofdaycache"
	"github.com/autowp/goautowp/internal/items"
	"github.com/autowp/goautowp/internal/messaging"
	"github.com/autowp/goautowp/internal/pictures"
	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/telegram"
	"github.com/autowp/goautowp/internal/textstorage"
	"github.com/autowp/goautowp/internal/transport/grpc/grpcerrors"
	"github.com/autowp/goautowp/internal/transport/grpc/itemextractor"
	"github.com/autowp/goautowp/internal/transport/grpc/itemmapper"
	"github.com/autowp/goautowp/internal/transport/grpc/pictureextractor"
	"github.com/autowp/goautowp/internal/transport/grpc/pictureitemextractor"
	"github.com/autowp/goautowp/internal/transport/grpc/picturemapper"
	"github.com/autowp/goautowp/internal/transport/grpc/querymapper"
	"github.com/autowp/goautowp/internal/transport/picturevalidation"
	"github.com/autowp/goautowp/internal/users"
	"github.com/autowp/goautowp/internal/util"
	"github.com/autowp/goautowp/internal/validation"
	"github.com/paulmach/orb"
	"golang.org/x/sync/errgroup"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/genproto/googleapis/type/latlng"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
)

const (
	refreshPicturesCountErrorPrefix = "RefreshPicturesCount error: "
	newboxPicturesPerPage           = 60
	newboxPicturesPerLine           = 6
	newboxGroupTypeItem             = "item"
	newboxGroupTypePicture          = "picture"
	newboxGroupTypePictures         = "pictures"

	galleryItemsPerPage = 10

	acceptReplaceMessageModeratorURL          = "ModeratorURL"
	messagePictureURL                         = "PictureURL"
	acceptReplaceMessageReplacementPictureURL = "ReplacementPictureURL"

	pictureModerVoteTemplateMessageField = "message"
)

type Server struct {
	pb.UnimplementedPicturesServer

	repository            *pictures.Repository
	auth                  *authn.Service
	events                *audit.Recorder
	hostManager           *hosts.Manager
	messagingRepository   *messaging.Repository
	userRepository        *users.Repository
	duplicateFinder       *duplicatefinder.Finder
	textStorageRepository *textstorage.Repository
	telegramService       *telegram.Service
	itemRepository        *items.Repository
	commentRepository     *comments.Repository
	locations             map[string]*time.Location
	locationsMutex        sync.Mutex
	pictureExtractor      *pictureextractor.Extractor
	pictureItemExtractor  *pictureitemextractor.Extractor
	itemExtractor         *itemextractor.Extractor
	catalogue             *catalogue.Service
	itemOfDayCached       *itemofdaycache.Cache
	inboxBrandsCached     *inboxbrands.Cache
	complianceRepository  *compliance.Repository
}

type ServerDependencies struct {
	Repository            *pictures.Repository
	Auth                  *authn.Service
	Events                *audit.Recorder
	HostManager           *hosts.Manager
	MessagingRepository   *messaging.Repository
	UserRepository        *users.Repository
	DuplicateFinder       *duplicatefinder.Finder
	TextStorageRepository *textstorage.Repository
	TelegramService       *telegram.Service
	ItemRepository        *items.Repository
	CommentRepository     *comments.Repository
	PictureExtractor      *pictureextractor.Extractor
	PictureItemExtractor  *pictureitemextractor.Extractor
	ItemExtractor         *itemextractor.Extractor
	Catalogue             *catalogue.Service
	ItemOfDayCached       *itemofdaycache.Cache
	InboxBrandsCached     *inboxbrands.Cache
	ComplianceRepository  *compliance.Repository
}

func NewServer(deps ServerDependencies) *Server {
	return &Server{
		repository:            deps.Repository,
		auth:                  deps.Auth,
		events:                deps.Events,
		hostManager:           deps.HostManager,
		messagingRepository:   deps.MessagingRepository,
		userRepository:        deps.UserRepository,
		duplicateFinder:       deps.DuplicateFinder,
		textStorageRepository: deps.TextStorageRepository,
		telegramService:       deps.TelegramService,
		itemRepository:        deps.ItemRepository,
		commentRepository:     deps.CommentRepository,
		locations:             make(map[string]*time.Location),
		locationsMutex:        sync.Mutex{},
		pictureExtractor:      deps.PictureExtractor,
		pictureItemExtractor:  deps.PictureItemExtractor,
		itemExtractor:         deps.ItemExtractor,
		catalogue:             deps.Catalogue,
		itemOfDayCached:       deps.ItemOfDayCached,
		inboxBrandsCached:     deps.InboxBrandsCached,
		complianceRepository:  deps.ComplianceRepository,
	}
}

func (s *Server) View(
	ctx context.Context,
	in *pb.PicturesViewRequest,
) (*emptypb.Empty, error) {
	err := s.repository.IncView(ctx, in.GetPictureId())
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &emptypb.Empty{}, nil
}

func (s *Server) Vote(
	ctx context.Context,
	in *pb.PicturesVoteRequest,
) (*pb.PicturesVoteSummary, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if userCtx.UserID == 0 {
		return nil, status.Errorf(codes.Unauthenticated, grpcerrors.UnauthenticatedMessage)
	}

	err = s.repository.Vote(ctx, in.GetPictureId(), in.GetValue(), userCtx.UserID)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	vote, err := s.repository.GetVote(ctx, in.GetPictureId(), userCtx.UserID)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &pb.PicturesVoteSummary{
		Value:    vote.Value,
		Positive: vote.Positive,
		Negative: vote.Negative,
	}, nil
}

func validateModerVoteTemplate(
	tpl *pb.ModerVoteTemplate,
) ([]*errdetails.BadRequest_FieldViolation, error) {
	result := make([]*errdetails.BadRequest_FieldViolation, 0)

	var (
		problems []string
		err      error
	)

	messageInputFilter := validation.InputFilter{
		Filters: []validation.FilterInterface{&validation.StringTrimFilter{}},
		Validators: []validation.ValidatorInterface{
			&validation.NotEmpty{},
			&validation.StringLength{Max: schema.ModerVoteTemplateMessageMaxLength},
		},
	}

	tpl.Message, problems, err = messageInputFilter.IsValidString(tpl.GetMessage())
	if err != nil {
		return nil, fmt.Errorf("pictures.validateModerVoteTemplate: IsValidString: %w", err)
	}

	for _, fv := range problems {
		result = append(result, &errdetails.BadRequest_FieldViolation{
			Field:       pictureModerVoteTemplateMessageField,
			Description: fv,
		})
	}

	return result, nil
}

func (s *Server) CreateModerVoteTemplate(
	ctx context.Context,
	in *pb.ModerVoteTemplate,
) (*pb.ModerVoteTemplate, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if userCtx.UserID == 0 {
		return nil, status.Errorf(codes.Unauthenticated, grpcerrors.UnauthenticatedMessage)
	}

	if !util.Contains(userCtx.Roles, users.RoleModer) {
		return nil, status.Errorf(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	fvs, err := validateModerVoteTemplate(in)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	vote, violation := moderVote(in.GetVote())
	if violation != nil {
		fvs = append(fvs, violation)
	}

	if len(fvs) > 0 {
		return nil, grpcerrors.FieldViolations(fvs)
	}

	tpl := schema.PictureModerVoteTemplateRow{
		UserID:  userCtx.UserID,
		Message: in.GetMessage(),
		Vote:    vote,
	}

	tpl, err = s.repository.CreateModerVoteTemplate(ctx, tpl)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return picturemapper.ModerVoteTemplateToProto(&tpl), nil
}

func (s *Server) DeleteModerVoteTemplate(
	ctx context.Context,
	in *pb.DeleteModerVoteTemplateRequest,
) (*emptypb.Empty, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if userCtx.UserID == 0 {
		return nil, status.Errorf(codes.Unauthenticated, grpcerrors.UnauthenticatedMessage)
	}

	if !util.Contains(userCtx.Roles, users.RoleModer) {
		return nil, status.Errorf(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	err = s.repository.DeleteModerVoteTemplate(ctx, in.GetId(), userCtx.UserID)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &emptypb.Empty{}, nil
}

func (s *Server) GetModerVoteTemplates(
	ctx context.Context,
	_ *emptypb.Empty,
) (*pb.ModerVoteTemplates, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if userCtx.UserID == 0 {
		return nil, status.Errorf(codes.Unauthenticated, grpcerrors.UnauthenticatedMessage)
	}

	if !util.Contains(userCtx.Roles, users.RoleModer) {
		return nil, status.Errorf(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	rows, err := s.repository.GetModerVoteTemplates(ctx, userCtx.UserID)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	result := make([]*pb.ModerVoteTemplate, len(rows))
	for idx, item := range rows {
		result[idx] = picturemapper.ModerVoteTemplateToProto(&item)
	}

	return &pb.ModerVoteTemplates{
		Items: result,
	}, nil
}

func (s *Server) DeleteModerVote(
	ctx context.Context,
	in *pb.DeleteModerVoteRequest,
) (*emptypb.Empty, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if userCtx.UserID == 0 {
		return nil, status.Errorf(codes.Unauthenticated, grpcerrors.UnauthenticatedMessage)
	}

	if !util.Contains(userCtx.Roles, users.RoleModer) {
		return nil, status.Errorf(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	pictureID := in.GetPictureId()

	ctx = context.WithoutCancel(ctx)

	success, err := s.repository.DeleteModerVote(ctx, pictureID, userCtx.UserID)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	if success {
		err = s.events.Add(ctx, audit.Event{
			UserID:   userCtx.UserID,
			Message:  fmt.Sprintf("Отменена заявка на принятие/удаление картинки %d", pictureID),
			Pictures: []int64{pictureID},
		})
		if err != nil {
			return nil, status.Error(codes.Internal, err.Error())
		}
	}

	return &emptypb.Empty{}, nil
}

func (s *Server) UpdateModerVote(
	ctx context.Context,
	in *pb.UpdateModerVoteRequest,
) (*emptypb.Empty, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if userCtx.UserID == 0 {
		return nil, status.Errorf(codes.Unauthenticated, grpcerrors.UnauthenticatedMessage)
	}

	if !util.Contains(userCtx.Roles, users.RolePicturesModer) {
		return nil, status.Errorf(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	InvalidParams, err := validateUpdateModerVoteRequest(in)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	templateVote, violation := moderVote(in.GetVote())
	if violation != nil {
		InvalidParams = append(InvalidParams, violation)
	}

	if len(InvalidParams) > 0 {
		return nil, grpcerrors.FieldViolations(InvalidParams)
	}

	pictureID := in.GetPictureId()
	reason := in.GetReason()

	var vote uint8
	if templateVote > 0 {
		vote = 1
	}

	ctx = context.WithoutCancel(ctx)

	success, err := s.repository.CreateModerVote(ctx, pictureID, userCtx.UserID, vote, reason)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	if !success {
		return &emptypb.Empty{}, nil
	}

	currentStatus, err := s.repository.Status(ctx, pictureID)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	if vote > 0 && currentStatus == schema.PictureStatusRemoving {
		err = s.restoreFromRemoving(ctx, pictureID, userCtx.UserID)
		if err != nil {
			return nil, status.Error(codes.Internal, err.Error())
		}
	}

	if (vote == 0) && currentStatus == schema.PictureStatusAccepted {
		err = s.unaccept(ctx, pictureID, userCtx.UserID)
		if err != nil {
			return nil, status.Error(codes.Internal, err.Error())
		}
	}

	if in.GetSave() {
		exists, err := s.repository.IsModerVoteTemplateExists(ctx, userCtx.UserID, reason)
		if err != nil {
			return nil, status.Error(codes.Internal, err.Error())
		}

		if !exists {
			tpl := schema.PictureModerVoteTemplateRow{
				UserID:  userCtx.UserID,
				Message: reason,
				Vote:    templateVote,
			}

			_, err = s.repository.CreateModerVoteTemplate(ctx, tpl)
			if err != nil {
				return nil, status.Error(codes.Internal, err.Error())
			}
		}
	}

	msgTemplate := "Подана заявка на удаление картинки %d"
	if vote > 0 {
		msgTemplate = "Подана заявка на принятие картинки %d"
	}

	err = s.events.Add(ctx, audit.Event{
		UserID:   userCtx.UserID,
		Message:  fmt.Sprintf(msgTemplate, pictureID),
		Pictures: []int64{pictureID},
	})
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	err = s.notifyVote(ctx, pictureID, vote, reason, userCtx.UserID)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	err = s.itemOfDayCached.FlushItemOfDayCacheByPictureID(ctx, pictureID)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &emptypb.Empty{}, nil
}

func validateUpdateModerVoteRequest(
	request *pb.UpdateModerVoteRequest,
) ([]*errdetails.BadRequest_FieldViolation, error) {
	var (
		result   = make([]*errdetails.BadRequest_FieldViolation, 0)
		problems []string
		err      error
	)

	reasonInputFilter := validation.InputFilter{
		Filters: []validation.FilterInterface{&validation.StringTrimFilter{}},
		Validators: []validation.ValidatorInterface{
			&validation.NotEmpty{},
		},
	}

	request.Reason, problems, err = reasonInputFilter.IsValidString(request.GetReason())
	if err != nil {
		return nil, fmt.Errorf("pictures.validateUpdateModerVoteRequest: IsValidString: %w", err)
	}

	for _, fv := range problems {
		result = append(result, &errdetails.BadRequest_FieldViolation{
			Field:       "reason",
			Description: fv,
		})
	}

	return result, nil
}

func (s *Server) GetUserSummary(
	ctx context.Context,
	_ *emptypb.Empty,
) (*pb.PicturesUserSummary, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if userCtx.UserID == 0 {
		return nil, status.Errorf(codes.Unauthenticated, grpcerrors.UnauthenticatedMessage)
	}

	var acceptedCount, inboxCount int32

	group, countCtx := errgroup.WithContext(ctx)

	group.Go(func() error {
		var err error

		acceptedCount, err = util.CountResult32(s.repository.Count(countCtx, &query.PictureListOptions{
			Status:  schema.PictureStatusAccepted,
			OwnerID: userCtx.UserID,
		}))

		return errutil.Wrap(err, "pictures.GetUserSummary: CountResult32")
	})

	group.Go(func() error {
		var err error

		inboxCount, err = util.CountResult32(s.repository.Count(countCtx, &query.PictureListOptions{
			Status:  schema.PictureStatusInbox,
			OwnerID: userCtx.UserID,
		}))

		return errutil.Wrap(err, "pictures.GetUserSummary: CountResult32")
	})

	if err := group.Wait(); err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &pb.PicturesUserSummary{
		AcceptedCount: acceptedCount,
		InboxCount:    inboxCount,
	}, nil
}

func (s *Server) Normalize(
	ctx context.Context,
	in *pb.PictureIDRequest,
) (*emptypb.Empty, error) {
	pictureID := in.GetId()

	userID, err := s.enforcePictureImageOperation(ctx, pictureID)
	if err != nil {
		return nil, err
	}

	ctx = context.WithoutCancel(ctx)

	err = s.repository.Normalize(ctx, pictureID)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	err = s.events.Add(ctx, audit.Event{
		UserID:   userID,
		Message:  fmt.Sprintf("К картинке %d применён normalize", pictureID),
		Pictures: []int64{pictureID},
	})
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &emptypb.Empty{}, nil
}

func (s *Server) Flop(
	ctx context.Context,
	in *pb.PictureIDRequest,
) (*emptypb.Empty, error) {
	pictureID := in.GetId()

	userID, err := s.enforcePictureImageOperation(ctx, pictureID)
	if err != nil {
		return nil, err
	}

	ctx = context.WithoutCancel(ctx)

	err = s.repository.Flop(ctx, pictureID)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	err = s.events.Add(ctx, audit.Event{
		UserID:   userID,
		Message:  fmt.Sprintf("К картинке %d применён flop", pictureID),
		Pictures: []int64{pictureID},
	})
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &emptypb.Empty{}, nil
}

func (s *Server) DeleteSimilar(
	ctx context.Context,
	in *pb.DeleteSimilarRequest,
) (*emptypb.Empty, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if userCtx.UserID == 0 {
		return nil, status.Errorf(codes.Unauthenticated, grpcerrors.UnauthenticatedMessage)
	}

	if !util.Contains(userCtx.Roles, users.RoleModer) {
		return nil, status.Errorf(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	if in.GetId() == 0 || in.GetSimilarPictureId() == 0 {
		return nil, status.Errorf(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	}

	ctx = context.WithoutCancel(ctx)

	if err = s.duplicateFinder.HideSimilar(ctx, in.GetId(), in.GetSimilarPictureId()); err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	err = s.events.Add(ctx, audit.Event{
		UserID:   userCtx.UserID,
		Message:  "Отменёно предупреждение о повторе",
		Pictures: []int64{in.GetId(), in.GetSimilarPictureId()},
	})
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &emptypb.Empty{}, nil
}

func (s *Server) Repair(
	ctx context.Context,
	in *pb.PictureIDRequest,
) (*emptypb.Empty, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if userCtx.UserID == 0 {
		return nil, status.Errorf(codes.Unauthenticated, grpcerrors.UnauthenticatedMessage)
	}

	if !util.Contains(userCtx.Roles, users.RoleModer) {
		return nil, status.Errorf(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	err = s.repository.Repair(ctx, in.GetId())
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	err = s.itemOfDayCached.FlushItemOfDayCacheByPictureID(ctx, in.GetId())
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &emptypb.Empty{}, nil
}

func (s *Server) UpdatePictureItem(
	ctx context.Context, in *pb.UpdatePictureItemRequest,
) (*emptypb.Empty, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if userCtx.UserID == 0 {
		return nil, status.Errorf(codes.Unauthenticated, grpcerrors.UnauthenticatedMessage)
	}

	values := in.GetPictureItem()
	maskPaths := in.GetUpdateMask().GetPaths()

	ctx = context.WithoutCancel(ctx)

	if util.Contains(maskPaths, "crop") {
		err = s.setPictureItemArea(ctx, values, userCtx)
		if err != nil {
			return nil, err
		}
	}

	if util.Contains(maskPaths, "perspective_id") {
		err = s.setPictureItemPerspective(ctx, values, userCtx)
		if err != nil {
			return nil, err
		}
	}

	return &emptypb.Empty{}, nil
}

func (s *Server) SetPictureItemItemID(
	ctx context.Context, in *pb.SetPictureItemItemIDRequest,
) (*emptypb.Empty, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if userCtx.UserID == 0 {
		return nil, status.Errorf(codes.Unauthenticated, grpcerrors.UnauthenticatedMessage)
	}

	if !util.Contains(userCtx.Roles, users.RolePicturesModer) {
		return nil, status.Errorf(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	pictureItemType := picturemapper.ItemTypeFromProto(in.GetType())
	ctx = context.WithoutCancel(ctx)

	err = s.repository.SetPictureItemItemID(
		ctx, in.GetPictureId(), in.GetItemId(), pictureItemType, in.GetNewItemId(), userCtx.UserID,
	)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	err = s.events.Add(ctx, audit.Event{
		UserID: userCtx.UserID,
		Message: fmt.Sprintf(
			"Картинка %d перемещена из %d в %d",
			in.GetPictureId(), in.GetItemId(), in.GetNewItemId(),
		),
		Pictures: []int64{in.GetPictureId()},
		Items:    []int64{in.GetItemId(), in.GetNewItemId()},
	})
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	err = s.itemOfDayCached.FlushItemOfDayCache(ctx, in.GetItemId())
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	err = s.itemOfDayCached.FlushItemOfDayCache(ctx, in.GetNewItemId())
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &emptypb.Empty{}, nil
}

func (s *Server) DeletePictureItem(
	ctx context.Context, in *pb.DeletePictureItemRequest,
) (*emptypb.Empty, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if userCtx.UserID == 0 {
		return nil, status.Errorf(codes.Unauthenticated, grpcerrors.UnauthenticatedMessage)
	}

	allowed, err := s.canManagePictureItem(ctx, userCtx, in.GetType(), in.GetPictureId())
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	if !allowed {
		return nil, status.Errorf(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	pictureItemType := picturemapper.ItemTypeFromProto(in.GetType())
	ctx = context.WithoutCancel(ctx)

	success, err := s.repository.DeletePictureItem(
		ctx,
		in.GetPictureId(),
		in.GetItemId(),
		pictureItemType,
	)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	if !success {
		return nil, status.Errorf(codes.NotFound, grpcerrors.NotFoundMessage)
	}

	err = s.events.Add(ctx, audit.Event{
		UserID:   userCtx.UserID,
		Message:  fmt.Sprintf("Картинка %d отвязана от %d", in.GetPictureId(), in.GetItemId()),
		Pictures: []int64{in.GetPictureId()},
		Items:    []int64{in.GetItemId()},
	})
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	err = s.itemOfDayCached.FlushItemOfDayCache(ctx, in.GetItemId())
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &emptypb.Empty{}, nil
}

func (s *Server) CreatePictureItem(
	ctx context.Context, in *pb.CreatePictureItemRequest,
) (*emptypb.Empty, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if userCtx.UserID == 0 {
		return nil, status.Errorf(codes.Unauthenticated, grpcerrors.UnauthenticatedMessage)
	}

	allowed, err := s.canManagePictureItem(ctx, userCtx, in.GetType(), in.GetPictureId())
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	if !allowed {
		return nil, status.Errorf(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	pictureItemType := picturemapper.ItemTypeFromProto(in.GetType())
	ctx = context.WithoutCancel(ctx)

	if pictureItemType == schema.PictureItemTypeAuthor {
		suppressed, suppErr := s.repository.PictureAuthorSuppressed(ctx, in.GetPictureId())
		if suppErr != nil {
			return nil, status.Error(codes.Internal, suppErr.Error())
		}

		if suppressed {
			return nil, status.Error(
				codes.FailedPrecondition,
				"author info for this picture was withheld under a GDPR request and cannot be re-added",
			)
		}
	}

	success, err := s.repository.CreatePictureItem(
		ctx, in.GetPictureId(), in.GetItemId(), pictureItemType, in.GetPerspectiveId(), userCtx.UserID,
	)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	if success {
		err = s.events.Add(ctx, audit.Event{
			UserID: userCtx.UserID,
			Message: fmt.Sprintf(
				"Картинка %d связана с %d",
				in.GetPictureId(), in.GetItemId(),
			),
			Pictures: []int64{in.GetPictureId()},
			Items:    []int64{in.GetItemId()},
		})
		if err != nil {
			return nil, status.Error(codes.Internal, err.Error())
		}

		if pictureItemType == schema.PictureItemTypeAuthor {
			item, itemErr := s.itemRepository.Item(
				ctx,
				&query.ItemListOptions{ItemID: in.GetItemId(), Language: audit.DefaultLanguage},
				&items.ItemFields{NameOnly: true},
			)
			if itemErr != nil {
				return nil, status.Error(codes.Internal, itemErr.Error())
			}

			if err = s.complianceRepository.RecordNameHitIfMatched(ctx, item.NameOnly); err != nil {
				return nil, status.Error(codes.Internal, err.Error())
			}
		}
	}

	err = s.itemOfDayCached.FlushItemOfDayCache(ctx, in.GetItemId())
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &emptypb.Empty{}, nil
}

func (s *Server) ClearReplacePicture(
	ctx context.Context,
	in *pb.PictureIDRequest,
) (*emptypb.Empty, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if userCtx.UserID == 0 {
		return nil, status.Errorf(codes.Unauthenticated, grpcerrors.UnauthenticatedMessage)
	}

	if !util.Contains(userCtx.Roles, users.RolePicturesModer) {
		return nil, status.Errorf(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	ctx = context.WithoutCancel(ctx)

	success, err := s.repository.ClearReplacePicture(ctx, in.GetId())
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	if success {
		err = s.events.Add(ctx, audit.Event{
			UserID:   userCtx.UserID,
			Message:  fmt.Sprintf("Замена для %d отклонена", in.GetId()),
			Pictures: []int64{in.GetId()},
		})
		if err != nil {
			return nil, status.Error(codes.Internal, err.Error())
		}
	}

	return &emptypb.Empty{}, nil
}

func (s *Server) AcceptReplacePicture(
	ctx context.Context,
	in *pb.PictureIDRequest,
) (*emptypb.Empty, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if userCtx.UserID == 0 {
		return nil, status.Errorf(codes.Unauthenticated, grpcerrors.UnauthenticatedMessage)
	}

	if !util.Contains(userCtx.Roles, users.RoleModer) {
		return nil, status.Errorf(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	pictureID := in.GetId()
	if pictureID == 0 {
		return nil, status.Errorf(codes.NotFound, grpcerrors.NotFoundMessage)
	}

	pic, err := s.repository.Picture(
		ctx, &query.PictureListOptions{ID: pictureID}, nil, pictures.OrderByNone,
	)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	if !pic.ReplacePictureID.Valid {
		return nil, status.Errorf(codes.NotFound, grpcerrors.NotFoundMessage)
	}

	replacePicture, err := s.repository.Picture(
		ctx, &query.PictureListOptions{ID: pic.ReplacePictureID.Int64}, nil, pictures.OrderByNone,
	)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	if !s.canReplace(pic, replacePicture, userCtx.Roles) {
		return nil, status.Errorf(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	ctx = context.WithoutCancel(ctx)

	// GDPR: a suppressed author's slot must stay suppressed across a replace - the outgoing
	// picture is about to be queued for removal, taking its author_suppression_id (and the public
	// "author withheld" notice) with it, so the incoming one inherits it. The independent
	// EXIF/link-time checks (processEXIF, CreatePictureItem) still protect the new file on its own
	// upload, but only when its own EXIF or a moderator's typed name actually matches - this keeps
	// the flag itself, and thus the public notice, continuous even when it doesn't.
	if replacePicture.AuthorSuppressionID.Valid {
		err = s.repository.SetAuthorSuppression(
			ctx, []int64{pic.ID}, int64(replacePicture.AuthorSuppressionID.Int32),
		)
		if err != nil {
			return nil, status.Error(codes.Internal, err.Error())
		}
	}

	// statuses
	if err := s.updateReplacementStatuses(ctx, userCtx, pic, replacePicture); err != nil {
		return nil, err
	}

	// comments
	err = s.commentRepository.MoveMessages(ctx,
		schema.CommentMessageTypeIDPictures, replacePicture.ID,
		schema.CommentMessageTypeIDPictures, pic.ID,
	)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	// pms
	recipients := make(map[int64]sql.NullInt64)

	if pic.OwnerID.Valid {
		recipients[pic.OwnerID.Int64] = pic.OwnerID
	}

	if replacePicture.OwnerID.Valid {
		recipients[replacePicture.OwnerID.Int64] = replacePicture.OwnerID
	}

	user, err := s.userRepository.User(
		ctx,
		&query.UserListOptions{ID: userCtx.UserID},
		users.UserFields{},
		users.OrderByNone,
	)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	for _, recipient := range recipients {
		err = s.sendLocalizedMessage(
			ctx, userCtx.UserID, recipient, "pm/user-%s-accept-replace-%s-%s",
			func(lang string) (map[string]any, error) {
				uri, err := s.hostManager.URIByLanguage(lang)
				if err != nil {
					return nil, fmt.Errorf("pictures.AcceptReplacePicture: URIByLanguage: %w", err)
				}

				return map[string]any{
					acceptReplaceMessageModeratorURL:          frontend.UserURL(uri, userCtx.UserID, user.Identity),
					messagePictureURL:                         frontend.PictureURL(uri, replacePicture.Identity),
					acceptReplaceMessageReplacementPictureURL: frontend.PictureURL(uri, pic.Identity),
				}, nil
			})
		if err != nil {
			return nil, status.Error(codes.Internal, err.Error())
		}
	}

	// log
	err = s.events.Add(ctx, audit.Event{
		UserID:   userCtx.UserID,
		Message:  fmt.Sprintf("Замена %d на %d", replacePicture.ID, pic.ID),
		Pictures: []int64{replacePicture.ID, pic.ID},
	})
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	err = s.itemOfDayCached.FlushItemOfDayCacheByPictureID(ctx, replacePicture.ID)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	err = s.itemOfDayCached.FlushItemOfDayCacheByPictureID(ctx, pic.ID)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &emptypb.Empty{}, nil
}

// moderOnlyUpdatePictureFields are UpdatePictureRequest mask paths that require RoleModer regardless of ownership.
var moderOnlyUpdatePictureFields = []string{"special_name", "taken_date", "status", "copyrights", "point"}

func (s *Server) UpdatePicture(
	ctx context.Context,
	in *pb.UpdatePictureRequest,
) (*emptypb.Empty, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if userCtx.UserID == 0 {
		return nil, status.Errorf(codes.Unauthenticated, grpcerrors.UnauthenticatedMessage)
	}

	values := in.GetPicture()

	pictureID := values.GetId()
	if pictureID == 0 {
		return nil, status.Errorf(codes.InvalidArgument, "id is zero")
	}

	maskPaths := in.GetUpdateMask().GetPaths()

	isModer := util.Contains(userCtx.Roles, users.RoleModer)
	if !isModer && hasModeratorField(maskPaths) {
		return nil, status.Errorf(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	var inDate takenDate
	if util.Contains(maskPaths, "taken_date") {
		inDate, err = parseTakenDate(values.GetTakenDate())
		if err != nil {
			return nil, err
		}
	}

	if util.Contains(maskPaths, "license") && !picturevalidation.ValidLicense(values.GetLicense()) {
		return nil, status.Error(codes.InvalidArgument, "unknown license")
	}

	ctx = context.WithoutCancel(ctx)

	success, err := s.repository.UpdatePicture(
		ctx, pictureID, values.GetSpecialName(),
		inDate.year, inDate.month, inDate.day,
		maskPaths,
	)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	if success {
		err = s.events.Add(ctx, audit.Event{
			UserID:   userCtx.UserID,
			Message:  "Редактирование изображения (дата, особое название)",
			Pictures: []int64{pictureID},
		})
		if err != nil {
			return nil, status.Error(codes.Internal, err.Error())
		}
	}

	if util.Contains(maskPaths, "status") {
		err = s.setPictureStatus(ctx, pictureID, values.GetStatus(), userCtx)
		if err != nil {
			return nil, err
		}
	}

	if util.Contains(maskPaths, "copyrights") {
		err = s.setPictureCopyrights(ctx, pictureID, values.GetCopyrights(), userCtx)
		if err != nil {
			return nil, err
		}
	}

	if util.Contains(maskPaths, "point") {
		err = s.setPicturePoint(ctx, pictureID, values.GetPoint(), userCtx)
		if err != nil {
			return nil, err
		}
	}

	if util.Contains(maskPaths, "crop") {
		err = s.setPictureCrop(ctx, pictureID, values.GetCrop(), userCtx)
		if err != nil {
			return nil, err
		}
	}

	if err := s.updatePictureLicense(ctx, pictureID, values, maskPaths, userCtx); err != nil {
		return nil, err
	}

	err = s.itemOfDayCached.FlushItemOfDayCacheByPictureID(ctx, pictureID)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &emptypb.Empty{}, nil
}

func hasModeratorField(paths []string) bool {
	for _, field := range moderOnlyUpdatePictureFields {
		if util.Contains(paths, field) {
			return true
		}
	}

	return false
}

func (s *Server) NotifyInboxed(
	ctx context.Context,
	pic *schema.PictureRow,
	userID int64,
) error {
	if !pic.ChangeStatusUserID.Valid || pic.ChangeStatusUserID.Int64 == userID {
		return nil
	}

	return s.sendMessage(ctx, userID, pic.ChangeStatusUserID, func(lang string) (string, error) {
		pictureURL, err := s.pictureURL(pic.Identity, lang)
		if err != nil {
			return "", err
		}

		return fmt.Sprintf(
			`С картинки %s снят статус "принято"`,
			pictureURL,
		), nil
	})
}

func (s *Server) GetPictureItem(
	ctx context.Context,
	in *pb.PictureItemsRequest,
) (*pb.PictureItem, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if userCtx.UserID == 0 {
		return nil, status.Errorf(codes.Unauthenticated, grpcerrors.UnauthenticatedMessage)
	}

	isModer := util.Contains(userCtx.Roles, users.RoleModer)
	if !isModer {
		return nil, status.Errorf(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	options, err := querymapper.PictureItemListOptionsFromProto(in.GetOptions())
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	row, err := s.repository.PictureItem(ctx, options)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	result, err := s.pictureItemExtractor.Extract(
		ctx,
		row,
		in.GetFields(),
		in.GetLanguage(),
		userCtx,
	)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return result, nil
}

func (s *Server) GetPictureItems(
	ctx context.Context,
	in *pb.PictureItemsRequest,
) (*pb.PictureItems, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	inOptions := in.GetOptions()

	if inOptions.GetPictureId() == 0 && inOptions.GetItemId() == 0 {
		return nil, status.Errorf(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	options, err := querymapper.PictureItemListOptionsFromProto(inOptions)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	order := picturemapper.ItemsOrderFromProto(in.GetOrder())

	rows, err := s.repository.PictureItems(ctx, options, order, 0)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	res, err := s.pictureItemExtractor.ExtractRows(
		ctx,
		rows,
		in.GetFields(),
		in.GetLanguage(),
		userCtx,
	)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &pb.PictureItems{
		Items: res,
	}, nil
}

func (s *Server) GetPicture(
	ctx context.Context,
	in *pb.PicturesRequest,
) (*pb.Picture, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	isModer := util.Contains(userCtx.Roles, users.RoleModer)

	err = s.isRestricted(in, isModer, userCtx.UserID)
	if err != nil {
		return nil, err
	}

	options, err := querymapper.PictureListOptionsFromProto(in.GetOptions())
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	if options == nil {
		options = &query.PictureListOptions{}
	}

	restrictPictureListOptionsToModer(options, isModer)

	options.Limit = in.GetLimit()
	options.Page = in.GetPage()

	fields := picturemapper.FieldsFromProto(in.GetFields())

	row, err := s.repository.Picture(ctx, options, fields, picturemapper.OrderFromProto(in.GetOrder()))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, status.Error(codes.NotFound, err.Error())
		}

		return nil, status.Error(codes.Internal, err.Error())
	}

	if !canViewPictureStatus(row, isModer, userCtx.UserID) {
		return nil, status.Error(codes.NotFound, sql.ErrNoRows.Error())
	}

	result, err := s.pictureExtractor.Extract(ctx, row, in.GetFields(), in.GetLanguage(), userCtx)

	return result, errutil.Wrap(err, "pictures.GetPicture: Extract")
}

// canViewPictureStatus reports whether a caller may see a picture that isn't yet public
// (i.e. not accepted), regardless of which query filters were used to reach it: inbox
// pictures are a public moderation queue visible to anyone, including anonymous callers -
// notably including an anonymous SSR render, which never carries the visitor's own
// credentials - but only moderators and the picture's own owner may see removing/removed
// pictures.
func canViewPictureStatus(row *schema.PictureRow, isModer bool, userID int64) bool {
	if isModer || row.Status == schema.PictureStatusAccepted || row.Status == schema.PictureStatusInbox {
		return true
	}

	return userID != 0 && row.OwnerID.Valid && row.OwnerID.Int64 == userID
}

func (s *Server) LoadLocation(timezone string) (*time.Location, error) {
	s.locationsMutex.Lock()
	defer s.locationsMutex.Unlock()

	var err error

	loc, ok := s.locations[timezone]

	if !ok {
		loc, err = time.LoadLocation(timezone)
		if err != nil {
			return nil, fmt.Errorf("pictures.LoadLocation: %w", err)
		}

		s.locations[timezone] = loc
	}

	return loc, nil
}

func (s *Server) GetPictures(
	ctx context.Context,
	in *pb.PicturesRequest,
) (*pb.PicturesList, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	inOptions := in.GetOptions()
	order := picturemapper.OrderFromProto(in.GetOrder())

	isModer := util.Contains(userCtx.Roles, users.RoleModer)
	// && options.ExactItemID == 0 && options.Status == "" && !options.identity
	err = s.isRestricted(in, isModer, userCtx.UserID)
	if err != nil {
		return nil, err
	}

	options, err := querymapper.PictureListOptionsFromProto(inOptions)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	if options == nil {
		options = &query.PictureListOptions{}
	}

	restrictPictureListOptionsToModer(options, isModer)

	options.Limit = in.GetLimit()
	options.Page = in.GetPage()

	if options.CreatedAt != nil || options.AcceptDate != nil || options.AddedFrom != nil {
		options.Timezone, err = s.resolveTimezone(ctx, userCtx.UserID, in.GetLanguage())
		if err != nil {
			return nil, status.Error(codes.Internal, err.Error())
		}
	}

	fields := picturemapper.FieldsFromProto(in.GetFields())

	rows, pages, err := s.repository.Pictures(ctx, options, fields, order, in.GetPaginator())
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	visibleRows := rows[:0]

	for _, row := range rows {
		if canViewPictureStatus(row, isModer, userCtx.UserID) {
			visibleRows = append(visibleRows, row)
		}
	}

	rows = visibleRows

	res, err := s.pictureExtractor.ExtractRows(ctx, rows, in.GetFields(), in.GetLanguage(), userCtx)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	var paginator *pb.Pages
	if pages != nil {
		paginator = &pb.Pages{
			PageCount:      pages.PageCount,
			Current:        pages.Current,
			TotalItemCount: pages.TotalItemCount,
		}
	}

	return &pb.PicturesList{
		Items:     res,
		Paginator: paginator,
	}, nil
}

func (s *Server) GetPicturesPaginator(
	ctx context.Context,
	in *pb.PicturesRequest,
) (*pb.Pages, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	inOptions := in.GetOptions()
	isModer := util.Contains(userCtx.Roles, users.RoleModer)

	err = s.isRestricted(in, isModer, userCtx.UserID)
	if err != nil {
		return nil, err
	}

	options, err := querymapper.PictureListOptionsFromProto(inOptions)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	if options == nil {
		options = &query.PictureListOptions{}
	}

	restrictPictureListOptionsToModer(options, isModer)

	options.Limit = in.GetLimit()
	options.Page = in.GetPage()

	if options.CreatedAt != nil || options.AcceptDate != nil || options.AddedFrom != nil {
		options.Timezone, err = s.resolveTimezone(ctx, userCtx.UserID, in.GetLanguage())
		if err != nil {
			return nil, status.Error(codes.Internal, err.Error())
		}
	}

	paginator, err := s.repository.PicturesPaginator(options, nil, pictures.OrderByNone)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	pages, err := paginator.GetPages(ctx)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &pb.Pages{
		PageCount:      pages.PageCount,
		Current:        pages.Current,
		TotalItemCount: pages.TotalItemCount,
	}, nil
}

func (s *Server) GetInbox(ctx context.Context, in *pb.InboxRequest) (*pb.Inbox, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if userCtx.UserID == 0 {
		return nil, status.Errorf(codes.Unauthenticated, grpcerrors.UnauthenticatedMessage)
	}

	listOptions := query.PictureListOptions{
		Status: schema.PictureStatusInbox,
	}

	if in.GetBrandId() > 0 {
		listOptions.PictureItem = &query.PictureItemListOptions{
			ItemParentCacheAncestor: &query.ItemParentCacheListOptions{
				ParentID: in.GetBrandId(),
			},
		}
	}

	timezone, err := s.resolveTimezone(ctx, userCtx.UserID, in.GetLanguage())
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	inCurrentDate := util.GrpcDateToDate(in.GetDate())
	if inCurrentDate == nil {
		inCurrentDate = &civil.Date{}
	}

	service, err := daypictures.New(
		s.repository, schema.PictureTableCreatedAtColName, timezone, &listOptions, *inCurrentDate,
	)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	err = service.SetCurrentDateToLastIfEmptyDate(ctx)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	currentDate := service.CurrentDate()

	// The prev/next date lookups and the three day counts are independent once the current date
	// is fixed - run them concurrently. Within a task the date lookup precedes its count because
	// the count needs that date; DayPictures memoizes the date so the second call is just the
	// count query. Each task touches a disjoint part of the service (prevDate / nextDate / none).
	var (
		prevDate, nextDate                 civil.Date
		prevCount, currentCount, nextCount int32
	)

	dayGroup, dayCtx := errgroup.WithContext(ctx)

	dayGroup.Go(func() error {
		var err error

		prevDate, err = service.PrevDate(dayCtx)
		if err != nil {
			return fmt.Errorf("pictures.GetInbox: PrevDate: %w", err)
		}

		prevCount, err = service.PrevDateCount(dayCtx)

		return errutil.Wrap(err, "pictures.GetInbox: PrevDateCount")
	})

	dayGroup.Go(func() error {
		var err error

		nextDate, err = service.NextDate(dayCtx)
		if err != nil {
			return fmt.Errorf("pictures.GetInbox: NextDate: %w", err)
		}

		nextCount, err = service.NextDateCount(dayCtx)

		return errutil.Wrap(err, "pictures.GetInbox: NextDateCount")
	})

	dayGroup.Go(func() error {
		var err error

		currentCount, err = service.CurrentDateCount(dayCtx)

		return errutil.Wrap(err, "pictures.GetInbox: CurrentDateCount")
	})

	if err = dayGroup.Wait(); err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	brands, err := s.inboxBrands(ctx, in.GetLanguage())
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &pb.Inbox{
		Brands:       brands,
		PrevDate:     util.DateToGrpcDate(prevDate),
		PrevCount:    prevCount,
		CurrentDate:  util.DateToGrpcDate(currentDate),
		CurrentCount: currentCount,
		NextDate:     util.DateToGrpcDate(nextDate),
		NextCount:    nextCount,
	}, nil
}

func (s *Server) GetNewbox(ctx context.Context, in *pb.NewboxRequest) (*pb.Newbox, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	listOptions := query.PictureListOptions{
		Status: schema.PictureStatusAccepted,
	}

	timezone, err := s.resolveTimezone(ctx, userCtx.UserID, in.GetLanguage())
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	inCurrentDate := util.GrpcDateToDate(in.GetDate())
	if inCurrentDate == nil {
		inCurrentDate = &civil.Date{}
	}

	service, err := daypictures.New(
		s.repository,
		schema.PictureTableAcceptDatetimeColName,
		timezone,
		&listOptions,
		*inCurrentDate,
	)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	err = service.SetCurrentDateToLastIfEmptyDate(ctx)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	currentDate := service.CurrentDate()

	// The prev/next date lookups and the three day counts are independent once the current date
	// is fixed - run them concurrently. Within a task the date lookup precedes its count because
	// the count needs that date; DayPictures memoizes the date so the second call is just the
	// count query. Each task touches a disjoint part of the service (prevDate / nextDate / none).
	var (
		prevDate, nextDate                 civil.Date
		prevCount, currentCount, nextCount int32
	)

	dayGroup, dayCtx := errgroup.WithContext(ctx)

	dayGroup.Go(func() error {
		var err error

		prevDate, err = service.PrevDate(dayCtx)
		if err != nil {
			return fmt.Errorf("pictures.GetNewbox: PrevDate: %w", err)
		}

		prevCount, err = service.PrevDateCount(dayCtx)

		return errutil.Wrap(err, "pictures.GetNewbox: PrevDateCount")
	})

	dayGroup.Go(func() error {
		var err error

		nextDate, err = service.NextDate(dayCtx)
		if err != nil {
			return fmt.Errorf("pictures.GetNewbox: NextDate: %w", err)
		}

		nextCount, err = service.NextDateCount(dayCtx)

		return errutil.Wrap(err, "pictures.GetNewbox: NextDateCount")
	})

	dayGroup.Go(func() error {
		var err error

		currentCount, err = service.CurrentDateCount(dayCtx)

		return errutil.Wrap(err, "pictures.GetNewbox: CurrentDateCount")
	})

	if err = dayGroup.Wait(); err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	groups, pages, err := s.newboxGroups(
		ctx,
		service.CurrentDate(),
		in.GetPage(),
		timezone,
		in.GetLanguage(),
		userCtx,
	)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &pb.Newbox{
		Groups:       groups,
		PrevDate:     util.DateToGrpcDate(prevDate),
		PrevCount:    prevCount,
		CurrentDate:  util.DateToGrpcDate(currentDate),
		CurrentCount: currentCount,
		NextDate:     util.DateToGrpcDate(nextDate),
		NextCount:    nextCount,
		Paginator: &pb.Pages{
			PageCount:      pages.PageCount,
			Current:        pages.Current,
			TotalItemCount: pages.TotalItemCount,
		},
	}, nil
}

type NewboxGroupDraft struct {
	Type     string
	Picture  *schema.PictureRow
	ItemID   int64
	Pictures []*schema.PictureRow
}

func (s *Server) GetCanonicalRoute(
	ctx context.Context, in *pb.CanonicalRouteRequest,
) (*pb.CanonicalRoute, error) {
	identity := in.GetIdentity()
	if identity == "" {
		return nil, status.Errorf(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	}

	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	picture, err := s.repository.Picture(ctx, &query.PictureListOptions{
		Identity: identity,
	}, nil, pictures.OrderByNone)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, status.Error(codes.NotFound, err.Error())
		}

		return nil, status.Error(codes.Internal, err.Error())
	}

	// Don't hand out the canonical (public) URL of a picture the caller can't view: for a
	// removing/removed picture an anonymous caller - which every SSR render is - would be
	// redirected to a catalogue path that then 404s, leaving a blank page. Fall through to a
	// plain NOT_FOUND instead; the frontend guard turns that into the normal 404.
	if !canViewPictureStatus(picture, util.Contains(userCtx.Roles, users.RoleModer), userCtx.UserID) {
		return nil, status.Error(codes.NotFound, sql.ErrNoRows.Error())
	}

	var route []string

	pictureItems, err := s.repository.PictureItems(ctx, &query.PictureItemListOptions{
		PictureID: picture.ID,
		TypeID:    schema.PictureItemTypeContent,
		Item: &query.ItemListOptions{
			TypeID: []schema.ItemTableItemTypeID{
				schema.ItemTableItemTypeIDBrand,
				schema.ItemTableItemTypeIDVehicle,
				schema.ItemTableItemTypeIDEngine,
				schema.ItemTableItemTypeIDPerson,
			},
		},
	}, pictures.OrderByNone, 0)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	if len(pictureItems) > 0 {
		pictureItem := pictureItems[0]

		paths, err := s.itemRepository.CataloguePaths(
			ctx,
			pictureItem.ItemID,
			items.CataloguePathOptions{
				BreakOnFirst: true,
				StockFirst:   true,
			},
		)
		if err != nil {
			return nil, status.Error(codes.Internal, err.Error())
		}

		if len(paths) > 0 {
			path := paths[0]

			switch path.Type {
			case items.CataloguePathResultTypeBrand:
				if len(path.CarCatname) > 0 {
					route = frontend.BrandItemPathPicturesPictureRoute(
						path.BrandCatname,
						path.CarCatname,
						path.Path,
						picture.Identity,
					)
				} else {
					action := brandPictureAction(pictureItem)

					route = frontend.BrandGroupPictureRoute(path.BrandCatname, action, picture.Identity)
				}
			case items.CataloguePathResultTypeBrandItem:
				route = frontend.BrandItemPathPicturesPictureRoute(
					path.BrandCatname,
					path.CarCatname,
					path.Path,
					picture.Identity,
				)
			case items.CataloguePathResultTypeCategory:
				route = frontend.CategoryPictureRoute(path.CategoryCatname, picture.Identity)
			case items.CataloguePathResultTypePerson:
				route = frontend.PersonPictureRoute(path.ID, picture.Identity)
			}
		}
	}

	return &pb.CanonicalRoute{
		Route: route,
	}, nil
}

func brandPictureAction(pictureItem *schema.PictureItemRow) string {
	action := frontend.BrandOther

	if pictureItem.PerspectiveID.Valid {
		switch pictureItem.PerspectiveID.Int32 {
		case schema.PerspectiveLogo:
			action = frontend.BrandLogotypes
		case schema.PerspectiveMixed:
			action = frontend.BrandMixed
		}
	}

	return action
}

func (s *Server) CorrectFileNames(
	ctx context.Context,
	in *pb.PictureIDRequest,
) (*emptypb.Empty, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if !util.Contains(userCtx.Roles, users.RoleModer) {
		return nil, status.Errorf(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	id := in.GetId()
	if id == 0 {
		return nil, status.Errorf(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	}

	err = s.repository.CorrectFileNames(ctx, id)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	err = s.itemOfDayCached.FlushItemOfDayCacheByPictureID(ctx, id)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &emptypb.Empty{}, nil
}

func (s *Server) GetGallery(
	ctx context.Context,
	in *pb.GalleryRequest,
) (*pb.GalleryResponse, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	isModer := util.Contains(userCtx.Roles, users.RoleModer)
	pictureIdentity := in.GetPictureIdentity()
	request := in.GetRequest()

	if len(pictureIdentity) == 0 {
		err = s.isRestricted(request, isModer, userCtx.UserID)
		if err != nil {
			return nil, err
		}
	}

	options := request.GetOptions()

	repoOptions, err := querymapper.PictureListOptionsFromProto(options)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	if repoOptions == nil {
		repoOptions = &query.PictureListOptions{}
	}

	restrictPictureListOptionsToModer(repoOptions, isModer)

	repoOptions.Limit = galleryItemsPerPage
	repoOptions.Page = request.GetPage()
	order := picturemapper.OrderFromProto(request.GetOrder())

	itemSpecified := options.GetPictureItem().GetItemParentCacheAncestor().GetParentId() != 0 ||
		options.GetPictureItem().GetItemId() != 0

	if len(pictureIdentity) > 0 {
		if !itemSpecified {
			repoOptions.Identity = pictureIdentity
		}

		// look for page of that picture
		filterCopy := *repoOptions
		filterCopy.Status = schema.PictureStatusUnknown
		filterCopy.Identity = pictureIdentity

		row, err := s.repository.Picture(ctx, &filterCopy, nil, pictures.OrderByNone)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, status.Errorf(codes.NotFound, grpcerrors.NotFoundMessage)
			}

			return nil, status.Error(codes.Internal, err.Error())
		}

		repoOptions.Status = row.Status
		repoOptions.Page = 0

		if itemSpecified {
			page, err := s.getPicturePage(ctx, repoOptions, pictureIdentity, order)
			if err != nil {
				return nil, status.Error(codes.Internal, err.Error())
			}

			repoOptions.Page = page
		}
	}

	lang := request.GetLanguage()
	fields := request.GetFields()

	repoFields := picturemapper.FieldsFromProto(fields)

	rows, pages, err := s.repository.Pictures(ctx, repoOptions, repoFields, order, true)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	gallery, err := s.pictureExtractor.ExtractRows(ctx, rows, fields, lang, userCtx)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &pb.GalleryResponse{
		Page:   pages.Current,
		Pages:  pages.PageCount,
		Count:  pages.TotalItemCount,
		Items:  gallery,
		Status: picturemapper.StatusToProto(repoOptions.Status),
	}, nil
}

func (s *Server) GetPerspectives(
	ctx context.Context,
	_ *emptypb.Empty,
) (*pb.PerspectivesItems, error) {
	res, err := s.catalogue.Perspectives(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("pictures.GetPerspectives: Perspectives: %w", err)
	}

	return &pb.PerspectivesItems{
		Items: res,
	}, nil
}

func (s *Server) GetPerspectivePages(
	ctx context.Context,
	_ *emptypb.Empty,
) (*pb.PerspectivePagesItems, error) {
	res, err := s.catalogue.PerspectivePages(ctx)
	if err != nil {
		return nil, fmt.Errorf("pictures.GetPerspectivePages: PerspectivePages: %w", err)
	}

	return &pb.PerspectivePagesItems{
		Items: res,
	}, nil
}

// canManagePictureItem reports whether the caller may create/delete the given picture-item.
// Picture moderators may manage any of them; a regular signed-in user may manage only the AUTHOR
// link of their own picture while it is still in the inbox (so they can credit a photographer on
// upload and fix our EXIF auto-detection).
func (s *Server) canManagePictureItem(
	ctx context.Context, userCtx authn.User, pictureItemType pb.PictureItemType, pictureID int64,
) (bool, error) {
	if util.Contains(userCtx.Roles, users.RolePicturesModer) {
		return true, nil
	}

	if pictureItemType != pb.PictureItemType_PICTURE_ITEM_AUTHOR || userCtx.UserID == 0 || pictureID == 0 {
		return false, nil
	}

	ownerID, pictureStatus, found, err := s.repository.PictureOwnerAndStatus(ctx, pictureID)
	if err != nil || !found {
		return false, errutil.Wrap(err, "pictures.canManagePictureItem: PictureOwnerAndStatus")
	}

	return ownerID == userCtx.UserID && pictureStatus == schema.PictureStatusInbox, nil
}

func (s *Server) setPictureStatus(
	ctx context.Context, pictureID int64, targetStatus pb.PictureStatus, userCtx authn.User,
) error {
	pic, err := s.repository.Picture(
		ctx, &query.PictureListOptions{ID: pictureID}, nil, pictures.OrderByNone,
	)
	if err != nil {
		return status.Error(codes.Internal, err.Error())
	}

	switch targetStatus {
	case pb.PictureStatus_PICTURE_STATUS_ACCEPTED:
		return s.acceptPicture(ctx, pic, userCtx)
	case pb.PictureStatus_PICTURE_STATUS_INBOX:
		switch pic.Status {
		case schema.PictureStatusRemoving:
			canRestore := util.Contains(userCtx.Roles, users.RoleAdmin)
			if !canRestore {
				return status.Errorf(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
			}

			err = s.restoreFromRemoving(ctx, pic.ID, userCtx.UserID)
			if err != nil {
				return status.Error(codes.Internal, err.Error())
			}
		case schema.PictureStatusAccepted:
			canUnaccept := util.Contains(userCtx.Roles, users.RolePicturesModer)
			if !canUnaccept {
				return status.Errorf(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
			}

			err = s.unaccept(ctx, pic.ID, userCtx.UserID)
			if err != nil {
				return status.Error(codes.Internal, err.Error())
			}
		case schema.PictureStatusUnknown, schema.PictureStatusRemoved, schema.PictureStatusInbox:
		}
	case pb.PictureStatus_PICTURE_STATUS_REMOVING:
		canDelete, err := s.pictureCanDelete(ctx, pic, userCtx.Roles, userCtx.UserID)
		if err != nil {
			return status.Error(codes.Internal, err.Error())
		}

		if !canDelete {
			return status.Errorf(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
		}

		success, err := s.repository.QueueRemove(ctx, pic.ID, userCtx.UserID)
		if err != nil {
			return status.Error(codes.Internal, err.Error())
		}

		if success {
			err = s.notifyRemoving(ctx, pic, userCtx.UserID)
			if err != nil {
				return status.Error(codes.Internal, err.Error())
			}

			err = s.events.Add(ctx, audit.Event{
				UserID:   userCtx.UserID,
				Message:  fmt.Sprintf("Картинка `%d` поставлена в очередь на удаление", pic.ID),
				Pictures: []int64{pic.ID},
			})
			if err != nil {
				return status.Error(codes.Internal, err.Error())
			}
		}

	case pb.PictureStatus_PICTURE_STATUS_REMOVED:
		return status.Errorf(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)

	case pb.PictureStatus_PICTURE_STATUS_UNKNOWN:
		return status.Errorf(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	}

	return nil
}

func (s *Server) setPictureCopyrights(
	ctx context.Context, pictureID int64, copyrights string, userCtx authn.User,
) error {
	success, textID, err := s.repository.SetPictureCopyrights(ctx, pictureID, copyrights, userCtx.UserID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return status.Errorf(codes.NotFound, grpcerrors.NotFoundMessage)
		}

		return status.Error(codes.Internal, err.Error())
	}

	if success {
		err = s.events.Add(ctx, audit.Event{
			UserID:   userCtx.UserID,
			Message:  "Редактирование текста копирайтов изображения",
			Pictures: []int64{pictureID},
		})
		if err != nil {
			return status.Error(codes.Internal, err.Error())
		}

		err = s.notifyCopyrightsEdited(ctx, pictureID, textID, userCtx.UserID)
		if err != nil {
			return status.Error(codes.Internal, err.Error())
		}

		if err = recordGdprObjectionTextHitIfMatched(ctx, s.complianceRepository, pictureID, copyrights); err != nil {
			return status.Error(codes.Internal, err.Error())
		}
	}

	return nil
}

// recordGdprObjectionTextHitIfMatched is compliance.Repository.RecordNameHitIfMatched's counterpart for
// freeform text rather than a bare name field: a moderator (or anyone with edit rights) hand-typing
// a suppressed name into a picture's copyrights text is exactly the kind of silent reappearance the
// suppression list exists to catch, so every edit - not just the one-time sweep SuppressAuthor
// kicks off - is checked. Never blocks the save, for the same namesake reason
// RecordNameHitIfMatched doesn't: it bumps the hit counter and files the picture as a
// cleanup candidate for a human to look at, exactly like the async post-suppression text scan does.
func recordGdprObjectionTextHitIfMatched(
	ctx context.Context, complianceRepository *compliance.Repository, pictureID int64, text string,
) error {
	objection, matched, err := complianceRepository.FindInText(ctx, text)
	if err != nil || !matched {
		return errutil.Wrap(err, "pictures.recordGdprObjectionTextHitIfMatched: FindInText")
	}

	if err = complianceRepository.RecordHit(ctx, objection.ID); err != nil {
		return fmt.Errorf("pictures.recordGdprObjectionTextHitIfMatched: RecordHit: %w", err)
	}

	return errutil.Wrap(complianceRepository.AddCleanupCandidates(
		ctx, objection.ID, schema.GdprObjectionCleanupCandidateEntityTypeCopyrightsTextPicture, []int64{pictureID},
	), "pictures.recordGdprObjectionTextHitIfMatched: AddCleanupCandidates")
}

func (s *Server) setPicturePoint(
	ctx context.Context, pictureID int64, point *latlng.LatLng, userCtx authn.User,
) error {
	var orbPoint *orb.Point

	if point.GetLatitude() != 0 || point.GetLongitude() != 0 {
		orbPoint = &orb.Point{point.GetLongitude(), point.GetLatitude()}
	}

	success, err := s.repository.SetPicturePoint(ctx, pictureID, orbPoint)
	if err != nil {
		return status.Error(codes.Internal, err.Error())
	}

	if success {
		err = s.events.Add(ctx, audit.Event{
			UserID:   userCtx.UserID,
			Message:  "Изменена точка для изображения",
			Pictures: []int64{pictureID},
		})
		if err != nil {
			return status.Error(codes.Internal, err.Error())
		}
	}

	return nil
}

// requirePictureOwnerOrModer fetches the picture and allows the call through when the caller has
// RolePicturesModer, or is the picture's owner while it's still in their inbox. Used by edits an
// uploader is allowed to make before moderation (crop, licence, source URL), but a moderator may
// always make.
//
// When allowAcceptedIfEmpty is true, an owner is also let through on an already-accepted picture
// (in addition to inbox) - callers that pass true are expected to separately check that the
// specific field being set is still empty, since this only gates ownership/status, not per-field
// state (see setPictureLicense/setPictureSourceURL).
func (s *Server) requirePictureOwnerOrModer(
	ctx context.Context, pictureID int64, userCtx authn.User, allowAcceptedIfEmpty bool,
) (*schema.PictureRow, error) {
	pic, err := s.repository.Picture(
		ctx, &query.PictureListOptions{ID: pictureID}, nil, pictures.OrderByNone,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, status.Errorf(codes.NotFound, grpcerrors.NotFoundMessage)
		}

		return nil, status.Error(codes.Internal, err.Error())
	}

	if !util.Contains(userCtx.Roles, users.RolePicturesModer) {
		isOwner := pic.OwnerID.Valid && pic.OwnerID.Int64 == userCtx.UserID
		statusOK := pic.Status == schema.PictureStatusInbox ||
			(allowAcceptedIfEmpty && pic.Status == schema.PictureStatusAccepted)

		if !isOwner || !statusOK {
			return nil, status.Errorf(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
		}
	}

	return pic, nil
}

func (s *Server) setPictureCrop(
	ctx context.Context, pictureID int64, crop *pb.PictureCrop, userCtx authn.User,
) error {
	_, err := s.requirePictureOwnerOrModer(ctx, pictureID, userCtx, false)
	if err != nil {
		return err
	}

	err = s.repository.SetPictureCrop(
		ctx, pictureID, sampler.Crop{
			Left:   int(crop.GetLeft()),
			Top:    int(crop.GetTop()),
			Width:  int(crop.GetWidth()),
			Height: int(crop.GetHeight()),
		},
	)
	if err != nil {
		return status.Error(codes.Internal, err.Error())
	}

	err = s.events.Add(ctx, audit.Event{
		UserID:   userCtx.UserID,
		Message:  "Выделение области на картинке",
		Pictures: []int64{pictureID},
	})
	if err != nil {
		return status.Error(codes.Internal, err.Error())
	}

	return nil
}

func (s *Server) setPictureLicense(
	ctx context.Context, pictureID int64, license pb.PictureLicense, userCtx authn.User,
) error {
	pic, err := s.requirePictureOwnerOrModer(ctx, pictureID, userCtx, true)
	if err != nil {
		return err
	}

	isModer := util.Contains(userCtx.Roles, users.RolePicturesModer)

	if !isModer && pic.Status == schema.PictureStatusAccepted && pic.LicenseID != schema.PictureLicenseUnknown {
		return status.Errorf(codes.PermissionDenied, "licence is already set")
	}

	if picturevalidation.LicenseRequiresSourceURL(license) && pic.SourceURL.String == "" {
		return status.Errorf(
			codes.InvalidArgument,
			"source_url is required for a %s licence claim", license.String(),
		)
	}

	newLicense := picturemapper.LicenseFromProto(license)

	err = s.repository.SetPictureLicense(ctx, pictureID, newLicense)
	if err != nil {
		return status.Error(codes.Internal, err.Error())
	}

	err = s.events.Add(ctx, audit.Event{
		UserID: userCtx.UserID,
		Message: fmt.Sprintf(
			"Изменение лицензии изображения: %s → %s",
			picturemapper.LicenseToProto(pic.LicenseID).String(), license.String(),
		),
		Pictures: []int64{pictureID},
	})
	if err != nil {
		return status.Error(codes.Internal, err.Error())
	}

	return nil
}

func (s *Server) setPictureSourceURL(
	ctx context.Context, pictureID int64, sourceURL string, userCtx authn.User,
) error {
	pic, err := s.requirePictureOwnerOrModer(ctx, pictureID, userCtx, true)
	if err != nil {
		return err
	}

	if !util.Contains(userCtx.Roles, users.RolePicturesModer) &&
		pic.Status == schema.PictureStatusAccepted && pic.SourceURL.String != "" {
		return status.Errorf(codes.PermissionDenied, "source_url is already set")
	}

	sourceURL, problems, err := picturevalidation.ValidateSourceURL(sourceURL)
	if err != nil {
		return status.Error(codes.Internal, err.Error())
	}

	if len(problems) > 0 {
		return status.Errorf(codes.InvalidArgument, "%s", strings.Join(problems, ", "))
	}

	err = s.repository.SetPictureSourceURL(ctx, pictureID, sourceURL, userCtx.UserID)
	if err != nil {
		return status.Error(codes.Internal, err.Error())
	}

	err = s.events.Add(ctx, audit.Event{
		UserID: userCtx.UserID,
		Message: fmt.Sprintf(
			"Изменение источника изображения: %q → %q",
			pic.SourceURL.String, sourceURL,
		),
		Pictures: []int64{pictureID},
	})
	if err != nil {
		return status.Error(codes.Internal, err.Error())
	}

	return nil
}

func (s *Server) setPictureItemArea(
	ctx context.Context, values *pb.PictureItem, userCtx authn.User,
) error {
	if !util.Contains(userCtx.Roles, users.RoleModer) {
		return status.Errorf(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	pictureItemType := picturemapper.ItemTypeFromProto(values.GetType())

	area, err := pictureItemArea(values)
	if err != nil {
		return err
	}

	err = s.repository.SetPictureItemArea(ctx, values.GetPictureId(), values.GetItemId(), pictureItemType, area)
	if err != nil {
		return status.Error(codes.Internal, err.Error())
	}

	err = s.events.Add(ctx, audit.Event{
		UserID:   userCtx.UserID,
		Message:  "Выделение области на картинке",
		Pictures: []int64{values.GetPictureId()},
		Items:    []int64{values.GetItemId()},
	})
	if err != nil {
		return status.Error(codes.Internal, err.Error())
	}

	err = s.itemOfDayCached.FlushItemOfDayCache(ctx, values.GetItemId())
	if err != nil {
		return status.Error(codes.Internal, err.Error())
	}

	return nil
}

func (s *Server) setPictureItemPerspective(
	ctx context.Context, values *pb.PictureItem, userCtx authn.User,
) error {
	if !util.Contains(userCtx.Roles, users.RoleModer) {
		pictureID := values.GetPictureId()
		if pictureID == 0 {
			return status.Error(codes.NotFound, grpcerrors.NotFoundMessage)
		}

		pic, err := s.repository.Picture(
			ctx, &query.PictureListOptions{ID: pictureID}, nil, pictures.OrderByNone,
		)
		if err != nil {
			return status.Error(codes.Internal, err.Error())
		}

		if !pic.OwnerID.Valid || pic.OwnerID.Int64 != userCtx.UserID ||
			pic.Status != schema.PictureStatusInbox {
			return status.Errorf(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
		}
	}

	pictureItemType := picturemapper.ItemTypeFromProto(values.GetType())

	err := s.repository.SetPictureItemPerspective(
		ctx, values.GetPictureId(), values.GetItemId(), pictureItemType, values.GetPerspectiveId(), userCtx.UserID,
	)
	if err != nil {
		return status.Error(codes.Internal, err.Error())
	}

	err = s.events.Add(ctx, audit.Event{
		UserID:   userCtx.UserID,
		Message:  "Установка ракурса картинки",
		Pictures: []int64{values.GetPictureId()},
		Items:    []int64{values.GetItemId()},
	})
	if err != nil {
		return status.Error(codes.Internal, err.Error())
	}

	err = s.itemOfDayCached.FlushItemOfDayCache(ctx, values.GetItemId())
	if err != nil {
		return status.Error(codes.Internal, err.Error())
	}

	return nil
}

func (s *Server) restoreFromRemoving(
	ctx context.Context,
	pictureID, userID int64,
) error {
	if pictureID == 0 {
		return sql.ErrNoRows
	}

	pic, err := s.repository.Picture(
		ctx, &query.PictureListOptions{ID: pictureID}, nil, pictures.OrderByNone,
	)
	if err != nil {
		return fmt.Errorf("pictures.restoreFromRemoving: Picture: %w", err)
	}

	ctx = context.WithoutCancel(ctx)

	err = s.repository.SetStatus(ctx, pic.ID, schema.PictureStatusInbox, userID)
	if err != nil {
		return fmt.Errorf("pictures.restoreFromRemoving: SetStatus: %w", err)
	}

	err = s.events.Add(ctx, audit.Event{
		UserID:   userID,
		Message:  fmt.Sprintf("Картинки `%d` восстановлена из очереди удаления", pic.ID),
		Pictures: []int64{pic.ID},
	})
	if err != nil {
		return fmt.Errorf("pictures.restoreFromRemoving: Add: %w", err)
	}

	if pic.OwnerID.Valid {
		err = s.userRepository.RefreshPicturesCount(ctx, pic.OwnerID.Int64)
		if err != nil {
			return fmt.Errorf("pictures.restoreFromRemoving: RefreshPicturesCount: %w", err)
		}
	}

	return nil
}

func (s *Server) unaccept(ctx context.Context, pictureID, userID int64) error {
	if pictureID == 0 {
		return sql.ErrNoRows
	}

	picture, err := s.repository.Picture(
		ctx, &query.PictureListOptions{ID: pictureID}, nil, pictures.OrderByNone,
	)
	if err != nil {
		return fmt.Errorf("pictures.unaccept: Picture: %w", err)
	}

	ctx = context.WithoutCancel(ctx)

	err = s.repository.SetStatus(ctx, pictureID, schema.PictureStatusInbox, userID)
	if err != nil {
		return fmt.Errorf("pictures.unaccept: SetStatus: %w", err)
	}

	err = s.events.Add(ctx, audit.Event{
		UserID:   userID,
		Message:  fmt.Sprintf(`С картинки %d снят статус "принято"`, pictureID),
		Pictures: []int64{pictureID},
	})
	if err != nil {
		return fmt.Errorf("pictures.unaccept: Add: %w", err)
	}

	if picture.OwnerID.Valid {
		err = s.userRepository.RefreshPicturesCount(ctx, picture.OwnerID.Int64)
		if err != nil {
			return fmt.Errorf("pictures.unaccept: RefreshPicturesCount: %w", err)
		}
	}

	return s.NotifyInboxed(ctx, picture, userID)
}

func (s *Server) notifyVote(
	ctx context.Context, pictureID int64, vote uint8, reason string, userID int64,
) error {
	if pictureID == 0 {
		return sql.ErrNoRows
	}

	picture, err := s.repository.Picture(
		ctx, &query.PictureListOptions{ID: pictureID}, nil, pictures.OrderByNone,
	)
	if err != nil {
		return fmt.Errorf("pictures.notifyVote: Picture: %w", err)
	}

	if !picture.OwnerID.Valid || picture.OwnerID.Int64 == userID {
		return nil
	}

	tpl := "pm/new-picture-%s-vote-%s/delete"
	send := s.sendLocalizedModerationMessage

	if vote > 0 {
		tpl = "pm/new-picture-%s-vote-%s/accept"
		send = s.sendLocalizedMessage
	}

	return send(
		ctx, userID, picture.OwnerID, tpl,
		func(lang string) (map[string]any, error) {
			uri, err := s.hostManager.URIByLanguage(lang)
			if err != nil {
				return nil, fmt.Errorf("pictures.notifyVote: URIByLanguage: %w", err)
			}

			return map[string]any{
				"Picture": frontend.PictureURL(uri, picture.Identity),
				"Reason":  reason,
			}, nil
		})
}

func (s *Server) enforcePictureImageOperation(
	ctx context.Context,
	pictureID int64,
) (int64, error) {
	if pictureID == 0 {
		return 0, status.Error(codes.NotFound, grpcerrors.NotFoundMessage)
	}

	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return 0, grpcerrors.Authentication(err)
	}

	if userCtx.UserID == 0 {
		return 0, status.Errorf(codes.Unauthenticated, grpcerrors.UnauthenticatedMessage)
	}

	if !util.Contains(userCtx.Roles, users.RoleModer) {
		return 0, status.Errorf(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	pic, err := s.repository.Picture(
		ctx, &query.PictureListOptions{ID: pictureID}, nil, pictures.OrderByNone,
	)
	if err != nil {
		return 0, status.Error(codes.Internal, err.Error())
	}

	if pic == nil {
		return 0, status.Errorf(codes.NotFound, grpcerrors.NotFoundMessage)
	}

	canNormalize := pic.Status == schema.PictureStatusInbox &&
		util.Contains(userCtx.Roles, users.RolePicturesModer)
	if !canNormalize {
		return 0, status.Errorf(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	return userCtx.UserID, nil
}

func (s *Server) notifyCopyrightsEdited(
	ctx context.Context, pictureID int64, textID int32, userID int64,
) error {
	revUserIDs, err := s.textStorageRepository.TextUserIDs(ctx, textID)
	if err != nil {
		return fmt.Errorf("pictures.notifyCopyrightsEdited: TextUserIDs: %w", err)
	}

	revUserIDs = util.RemoveValueFromArray(revUserIDs, userID)
	if len(revUserIDs) == 0 {
		return nil
	}

	userRows, _, err := s.userRepository.Users(
		ctx, &query.UserListOptions{IDs: revUserIDs}, users.UserFields{}, users.OrderByNone,
	)
	if err != nil {
		return fmt.Errorf("pictures.notifyCopyrightsEdited: Users: %w", err)
	}

	if pictureID == 0 {
		return nil
	}

	picture, err := s.repository.Picture(
		ctx, &query.PictureListOptions{ID: pictureID}, nil, pictures.OrderByNone,
	)
	if err != nil {
		return fmt.Errorf("pictures.notifyCopyrightsEdited: Picture: %w", err)
	}

	editorRow, err := s.userRepository.User(
		ctx, &query.UserListOptions{ID: userID}, users.UserFields{}, users.OrderByNone,
	)
	if err != nil {
		return fmt.Errorf("pictures.notifyCopyrightsEdited: User: %w", err)
	}

	for _, userRow := range userRows {
		pictureURL, err := s.pictureURL(picture.Identity, userRow.Language)
		if err != nil {
			return err
		}

		editorURL, err := s.userURL(editorRow.ID, editorRow.Identity, userRow.Language)
		if err != nil {
			return err
		}

		err = s.messagingRepository.CreateMessageFromTemplate(
			ctx, 0, userRow.ID, "pm/user-%s-edited-picture-copyrights-%s-%s",
			map[string]any{
				"User":            editorURL,
				messagePictureURL: pictureURL,
			},
			userRow.Language,
		)
		if err != nil {
			return fmt.Errorf("pictures.notifyCopyrightsEdited: CreateMessageFromTemplate: %w", err)
		}
	}

	return nil
}

func (s *Server) userURL(userID int64, identity *string, lang string) (string, error) {
	userURL, err := s.hostManager.URIByLanguage(lang)
	if err != nil {
		return "", fmt.Errorf("pictures.userURL: URIByLanguage: %w", err)
	}

	userURL.Path = frontend.UserPath(userID, identity)

	return userURL.String(), nil
}

func (s *Server) pictureURL(identity, lang string) (string, error) {
	pictureURL, err := s.hostManager.URIByLanguage(lang)
	if err != nil {
		return "", fmt.Errorf("pictures.pictureURL: URIByLanguage: %w", err)
	}

	return frontend.PictureURL(pictureURL, identity), nil
}

func (s *Server) sendMessage(
	ctx context.Context,
	userID int64,
	receiverID sql.NullInt64,
	messageFunc func(lang string) (string, error),
) error {
	if !receiverID.Valid || (receiverID.Int64 == userID) {
		return nil
	}

	notDeleted := false

	receiver, err := s.userRepository.User(
		ctx,
		&query.UserListOptions{ID: receiverID.Int64, Deleted: &notDeleted},
		users.UserFields{},
		users.OrderByNone,
	)
	if err != nil && !errors.Is(err, users.ErrUserNotFound) {
		return fmt.Errorf("pictures.sendMessage: User: %w", err)
	}

	if receiver == nil {
		return nil
	}

	message, err := messageFunc(receiver.Language)
	if err != nil {
		return err
	}

	return errutil.Wrap(
		s.messagingRepository.CreateMessage(ctx, 0, receiver.ID, message),
		"pictures.sendMessage: CreateMessage",
	)
}

func (s *Server) sendLocalizedMessage(
	ctx context.Context, userID int64, receiverID sql.NullInt64, messageID string,
	templateDataFunc func(lang string) (map[string]any, error),
) error {
	return s.sendLocalizedMessageVia(
		ctx, userID, receiverID, messageID, templateDataFunc, s.messagingRepository.CreateMessageFromTemplate,
	)
}

// sendLocalizedModerationMessage is sendLocalizedMessage for a moderator decision: the rendered
// message also gets the standard {{.Appeal}} line (DSA Art. 17 statement of reasons).
func (s *Server) sendLocalizedModerationMessage(
	ctx context.Context, userID int64, receiverID sql.NullInt64, messageID string,
	templateDataFunc func(lang string) (map[string]any, error),
) error {
	return s.sendLocalizedMessageVia(
		ctx, userID, receiverID, messageID, templateDataFunc, s.messagingRepository.CreateModerationMessageFromTemplate,
	)
}

func (s *Server) sendLocalizedMessageVia(
	ctx context.Context, userID int64, receiverID sql.NullInt64, messageID string,
	templateDataFunc func(lang string) (map[string]any, error),
	send func(context.Context, int64, int64, string, map[string]any, string) error,
) error {
	if !receiverID.Valid || (receiverID.Int64 == userID) {
		return nil
	}

	notDeleted := false

	receiver, err := s.userRepository.User(
		ctx,
		&query.UserListOptions{ID: receiverID.Int64, Deleted: &notDeleted},
		users.UserFields{},
		users.OrderByNone,
	)
	if err != nil && !errors.Is(err, users.ErrUserNotFound) {
		return fmt.Errorf("pictures.sendLocalizedMessageVia: User: %w", err)
	}

	if receiver == nil {
		return nil
	}

	templateData, err := templateDataFunc(receiver.Language)
	if err != nil {
		return err
	}

	return send(ctx, 0, receiver.ID, messageID, templateData, receiver.Language)
}

func (s *Server) notifyAccepted(
	ctx context.Context, pic *schema.PictureRow, userID int64, isFirstTimeAccepted bool,
) error {
	ctx = context.WithoutCancel(ctx)

	if isFirstTimeAccepted {
		err := s.sendLocalizedMessage(
			ctx, userID, pic.OwnerID, "pm/your-picture-accepted-%s",
			func(lang string) (map[string]any, error) {
				pictureURL, err := s.pictureURL(pic.Identity, lang)
				if err != nil {
					return nil, err
				}

				return map[string]any{
					messagePictureURL: pictureURL,
				}, nil
			})
		if err != nil {
			return fmt.Errorf("sendLocalizedMessage: %w", err)
		}

		err = s.telegramService.NotifyPicture(ctx, pic, s.itemRepository)
		if err != nil {
			return fmt.Errorf("NotifyPicture: %w", err)
		}
	}

	err := s.sendMessage(
		ctx, userID, pic.ChangeStatusUserID, func(lang string) (string, error) {
			pictureURL, err := s.pictureURL(pic.Identity, lang)
			if err != nil {
				return "", err
			}

			return "Принята картинка " + pictureURL, nil
		})
	if err != nil {
		return fmt.Errorf("sendMessage: %w", err)
	}

	return nil
}

func (s *Server) notifyRemoving(
	ctx context.Context,
	pic *schema.PictureRow,
	userID int64,
) error {
	ctx = context.WithoutCancel(ctx)

	return s.sendLocalizedModerationMessage(
		ctx, userID, pic.OwnerID, "pm/your-picture-%s-enqueued-to-remove-%s",
		func(lang string) (map[string]any, error) {
			deleteRequests, err := s.repository.NegativeVotes(ctx, pic.ID)
			if err != nil {
				return nil, fmt.Errorf("pictures.notifyRemoving: NegativeVotes: %w", err)
			}

			reasons := make([]string, 0, len(deleteRequests))

			for _, request := range deleteRequests {
				user, err := s.userRepository.User(
					ctx,
					&query.UserListOptions{ID: request.UserID},
					users.UserFields{},
					users.OrderByNone,
				)
				if err != nil {
					return nil, fmt.Errorf("pictures.notifyRemoving: User: %w", err)
				}

				userURL, err := s.userURL(user.ID, user.Identity, user.Language)
				if err != nil {
					return nil, err
				}

				reasons = append(reasons, userURL+" : "+request.Reason)
			}

			pictureURL, err := s.pictureURL(pic.Identity, lang)
			if err != nil {
				return nil, err
			}

			return map[string]any{
				messagePictureURL: pictureURL,
				"Reasons":         strings.Join(reasons, "\n"),
			}, nil
		})
}

func (s *Server) canAccept(
	ctx context.Context,
	picture *schema.PictureRow,
	roles []string,
) (bool, error) {
	if !util.Contains(roles, users.RolePicturesModer) {
		return false, nil
	}

	result, err := s.repository.CanAccept(ctx, picture)

	return result, errutil.Wrap(err, "pictures.canAccept: CanAccept")
}

func (s *Server) pictureCanDelete(
	ctx context.Context, picture *schema.PictureRow, roles []string, userID int64,
) (bool, error) {
	canDelete, err := s.repository.CanDelete(ctx, picture)
	if err != nil {
		return false, fmt.Errorf("pictures.pictureCanDelete: CanDelete: %w", err)
	}

	if !canDelete {
		return false, nil
	}

	if util.Contains(roles, users.RolePicturesModer) {
		hasVote, err := s.repository.HasVote(ctx, picture.ID, userID)
		if err != nil {
			return false, fmt.Errorf("pictures.pictureCanDelete: HasVote: %w", err)
		}

		if hasVote {
			acceptVotes, err := s.repository.PositiveVotesCount(ctx, picture.ID)
			if err != nil {
				return false, fmt.Errorf("pictures.pictureCanDelete: PositiveVotesCount: %w", err)
			}

			deleteVotes, err := s.repository.NegativeVotesCount(ctx, picture.ID)
			if err != nil {
				return false, fmt.Errorf("pictures.pictureCanDelete: NegativeVotesCount: %w", err)
			}

			return deleteVotes > acceptVotes, nil
		}
	}

	return false, nil
}

func (s *Server) canReplace(
	picture, replacedPicture *schema.PictureRow,
	roles []string,
) bool {
	return (picture.Status == schema.PictureStatusAccepted ||
		picture.Status == schema.PictureStatusInbox) &&
		(replacedPicture.Status == schema.PictureStatusRemoving ||
			replacedPicture.Status == schema.PictureStatusInbox ||
			replacedPicture.Status == schema.PictureStatusAccepted) &&
		util.Contains(roles, users.RolePicturesModer)
}

func (s *Server) resolveTimezone(
	ctx context.Context,
	userID int64,
	lang string,
) (*time.Location, error) {
	var (
		err      error
		timezone = ""
	)

	if userID > 0 {
		user, err := s.userRepository.User(
			ctx,
			&query.UserListOptions{ID: userID},
			users.UserFields{Timezone: true},
			users.OrderByNone,
		)
		if err != nil {
			return nil, fmt.Errorf("pictures.resolveTimezone: User: %w", err)
		}

		timezone = user.Timezone
	}

	if timezone == "" {
		timezone, err = s.hostManager.TimezoneByLanguage(lang)
		if err != nil {
			return nil, fmt.Errorf("pictures.resolveTimezone: TimezoneByLanguage: %w", err)
		}
	}

	loc, err := s.LoadLocation(timezone)
	if err != nil {
		return nil, err
	}

	return loc, nil
}

func (s *Server) isRestricted(in *pb.PicturesRequest, isModer bool, userID int64) error {
	if isModer {
		return nil
	}

	const acceptedInDaysMax = 3

	inOptions := in.GetOptions()
	fields := in.GetFields()

	if inOptions.GetStatus() == pb.PictureStatus_PICTURE_STATUS_INBOX && userID == 0 {
		return status.Error(codes.PermissionDenied, "inbox is only available to registered users")
	}

	restricted := inOptions.GetPictureItem().GetItemId() == 0 &&
		inOptions.GetPictureItem().GetItemParentCacheAncestor().GetItemId() == 0 &&
		inOptions.GetPictureItem().GetItemParentCacheAncestor().GetParentId() == 0 &&
		inOptions.GetPictureItem().GetPerspectiveId() == 0 &&
		inOptions.GetOwnerId() == 0 && inOptions.GetAcceptedInDays() < acceptedInDaysMax &&
		inOptions.GetCreateDate() == nil && inOptions.GetId() == 0 && inOptions.GetIdentity() == ""
	if restricted {
		return status.Error(
			codes.PermissionDenied,
			"PictureItem.ItemParentCacheAncestor.ItemID or OwnerID is required",
		)
	}

	if hasModeratorFilters(inOptions) {
		return status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	if fields.GetAcceptedCount() || fields.GetExif() || fields.GetIsLast() ||
		fields.GetSpecialName() || fields.GetSiblings() != nil {
		return status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	return nil
}

// restrictPictureListOptionsToModer silently drops filters that are only allowed for moderators,
// instead of rejecting the request, so that non-moder callers just get the unfiltered result.
func restrictPictureListOptionsToModer(options *query.PictureListOptions, isModer bool) {
	if isModer {
		return
	}

	options.HasCopyrights = false
	options.HasNoCopyrights = false
}

func (s *Server) inboxBrands(ctx context.Context, lang string) ([]*pb.InboxBrand, error) {
	result, err := s.inboxBrandsCached.Get(ctx, lang)

	return result, errutil.Wrap(err, "pictures.inboxBrands: Get")
}

func (s *Server) newboxGroups(
	ctx context.Context,
	acceptDate civil.Date,
	page uint32,
	timezone *time.Location,
	lang string,
	userCtx authn.User,
) ([]*pb.NewboxGroup, *util.Pages, error) {
	pictureFields := pb.PictureFields{
		ThumbMedium:   true,
		NameText:      true,
		NameHtml:      true,
		Votes:         true,
		Views:         true,
		CommentsCount: true,
	}
	repoPictureFields := picturemapper.FieldsFromProto(&pictureFields)

	itemPictureFields := pb.PictureFields{
		ThumbMedium: true,
		NameText:    true,
		NameHtml:    true,
	}

	itemFields := pb.ItemFields{
		NameHtml:    true,
		NameDefault: true,
		Description: true,
		Design:      true,
		SpecsRoute:  true,
		Categories: &pb.ItemsRequest{
			Fields: &pb.ItemFields{NameHtml: true},
		},
		Twins: &pb.ItemsRequest{},
	}
	repoItemFields := itemmapper.FieldsFromProto(&itemFields)

	rows, pages, err := s.repository.Pictures(ctx, &query.PictureListOptions{
		Status:     schema.PictureStatusAccepted,
		Limit:      newboxPicturesPerPage,
		Page:       page,
		AcceptDate: &acceptDate,
		Timezone:   timezone,
	}, repoPictureFields, pictures.OrderByAcceptDatetimeDesc, true)
	if err != nil {
		return nil, nil, fmt.Errorf("repository.Pictures(): %w", err)
	}

	groupsData, err := s.splitPictures(ctx, rows)
	if err != nil {
		return nil, nil, err
	}

	// Per-item content counts for every item group in one grouped query, instead of a Count()
	// inside the loop below.
	itemGroupIDs := make([]int64, 0, len(groupsData))

	for _, groupData := range groupsData {
		if groupData.Type == newboxGroupTypeItem {
			itemGroupIDs = append(itemGroupIDs, groupData.ItemID)
		}
	}

	totalPicturesByItemID, err := s.repository.AcceptedContentCountByItemID(
		ctx, itemGroupIDs, acceptDate, timezone,
	)
	if err != nil {
		return nil, nil, fmt.Errorf("pictures.newboxGroups: AcceptedContentCountByItemID: %w", err)
	}

	// Extract every item group's item in one batch instead of a fetch + Extract per group:
	// ItemExtractor.ExtractRows shares its parent/category/twin graph preloads across the whole
	// set, and each group just picks its item out of the map below.
	itemsByID := make(map[int64]*pb.Item, len(itemGroupIDs))

	if len(itemGroupIDs) > 0 {
		itemRows, _, err := s.itemRepository.List(
			ctx,
			&query.ItemListOptions{ItemIDs: itemGroupIDs},
			repoItemFields,
			items.OrderByNone,
			false,
		)
		if err != nil {
			return nil, nil, fmt.Errorf("pictures.newboxGroups: List: %w", err)
		}

		extractedItems, err := s.itemExtractor.ExtractRows(ctx, itemRows, &itemFields, lang, userCtx)
		if err != nil {
			return nil, nil, fmt.Errorf("pictures.newboxGroups: ExtractRows: %w", err)
		}

		for _, item := range extractedItems {
			itemsByID[item.GetId()] = item
		}
	}

	extractedPictures, err := s.extractNewboxPictures(
		ctx,
		groupsData,
		&pictureFields,
		&itemPictureFields,
		lang,
		userCtx,
	)
	if err != nil {
		return nil, nil, err
	}

	groups := make([]*pb.NewboxGroup, len(groupsData))
	for index, groupData := range groupsData {
		group := &pb.NewboxGroup{Type: groupData.Type, Pictures: extractedPictures[int64(index)]}
		if groupData.Type == newboxGroupTypeItem {
			item, found := itemsByID[groupData.ItemID]
			if !found {
				return nil, nil, fmt.Errorf("%w: newbox group item %d", items.ErrItemNotFound, groupData.ItemID)
			}

			group.Item = item
			group.TotalPictures = totalPicturesByItemID[groupData.ItemID]
		}

		groups[index] = group
	}

	return groups, pages, nil
}

func (s *Server) splitPictures(
	ctx context.Context, pictureRows []*schema.PictureRow,
) ([]*NewboxGroupDraft, error) {
	res := make([]*NewboxGroupDraft, 0)

	pictureIDs := make([]int64, 0, len(pictureRows))
	for _, pictureRow := range pictureRows {
		pictureIDs = append(pictureIDs, pictureRow.ID)
	}

	// One query for the whole page instead of one per picture: fetch every CONTENT picture-item
	// for these pictures and bucket them by picture id.
	contentItemIDs := make(map[int64][]int64, len(pictureIDs))

	if len(pictureIDs) > 0 {
		pictureItems, err := s.repository.PictureItems(ctx, &query.PictureItemListOptions{
			PictureIDs: pictureIDs,
			TypeID:     schema.PictureItemTypeContent,
		}, pictures.PictureItemOrderByNone, 0)
		if err != nil {
			return nil, fmt.Errorf("pictures.splitPictures: PictureItems: %w", err)
		}

		for _, pictureItem := range pictureItems {
			contentItemIDs[pictureItem.PictureID] = append(
				contentItemIDs[pictureItem.PictureID], pictureItem.ItemID,
			)
		}
	}

	for _, pictureRow := range pictureRows {
		itemIDs := contentItemIDs[pictureRow.ID]

		if len(itemIDs) != 1 {
			res = append(res, &NewboxGroupDraft{
				Type:    newboxGroupTypePicture,
				Picture: pictureRow,
			})

			continue
		}

		itemID := itemIDs[0]

		found := false

		for idx := range res {
			if res[idx].Type == newboxGroupTypeItem && res[idx].ItemID == itemID {
				res[idx].Pictures = append(res[idx].Pictures, pictureRow)
				found = true

				break
			}
		}

		if !found {
			res = append(res, &NewboxGroupDraft{
				ItemID:   itemID,
				Type:     newboxGroupTypeItem,
				Pictures: []*schema.PictureRow{pictureRow},
			})
		}
	}

	// convert single picture items to picture record
	// merge sibling single items
	return s.mergeSiblings(s.expandSmallItems(res)), nil
}

func (s *Server) mergeSiblings(groups []*NewboxGroupDraft) []*NewboxGroupDraft {
	result := make([]*NewboxGroupDraft, 0)
	picturesBuffer := make([]*schema.PictureRow, 0)

	for _, item := range groups {
		if item.Type == newboxGroupTypeItem {
			if len(picturesBuffer) > 0 {
				result = append(result, &NewboxGroupDraft{
					Type:     newboxGroupTypePictures,
					Pictures: picturesBuffer,
				})
				picturesBuffer = make([]*schema.PictureRow, 0)
			}

			result = append(result, item)
		} else {
			picturesBuffer = append(picturesBuffer, item.Picture)
		}
	}

	if len(picturesBuffer) > 0 {
		result = append(result, &NewboxGroupDraft{
			Type:     newboxGroupTypePictures,
			Pictures: picturesBuffer,
		})
	}

	return result
}

func (s *Server) expandSmallItems(items []*NewboxGroupDraft) []*NewboxGroupDraft {
	result := make([]*NewboxGroupDraft, 0)

	for _, item := range items {
		if item.Type != newboxGroupTypeItem {
			result = append(result, item)

			continue
		}

		if len(item.Pictures) <= 2 {
			for _, picture := range item.Pictures {
				result = append(result, &NewboxGroupDraft{
					Type:    newboxGroupTypePicture,
					Picture: picture,
				})
			}
		} else {
			result = append(result, item)
		}
	}

	return result
}

func (s *Server) getPicturePage(
	ctx context.Context, filter *query.PictureListOptions, identity string, order pictures.OrderBy,
) (uint32, error) {
	filterCopy := *filter
	filterCopy.Identity = ""
	filterCopy.Limit = 0
	filterCopy.Page = 0

	rows, _, err := s.repository.Pictures(ctx, &filterCopy, nil, order, false)
	if err != nil {
		return 0, fmt.Errorf("pictures.getPicturePage: Pictures: %w", err)
	}

	for index, row := range rows {
		if row.Identity == identity {
			page := index/galleryItemsPerPage + 1
			if page < 1 || page > math.MaxInt32 {
				return 0, util.ErrInvalidPagination
			}

			return uint32(page), nil
		}
	}

	return 1, nil
}

func (s *Server) acceptPicture(ctx context.Context, pic *schema.PictureRow, userCtx authn.User) error {
	canAccept, err := s.canAccept(ctx, pic, userCtx.Roles)
	if err != nil {
		return status.Errorf(codes.Internal, "%v", err)
	}

	if !canAccept {
		return status.Errorf(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	isFirstTimeAccepted, success, err := s.repository.Accept(ctx, pic.ID, userCtx.UserID)
	if err != nil {
		return status.Errorf(codes.Internal, "Accept error: %v", err)
	}

	if success {
		err = s.events.Add(ctx, audit.Event{
			UserID:   userCtx.UserID,
			Message:  fmt.Sprintf("Картинка `%d` принята", pic.ID),
			Pictures: []int64{pic.ID},
		})
		if err != nil {
			return status.Errorf(codes.Internal, "%v", err)
		}

		if pic.OwnerID.Valid {
			err = s.userRepository.RefreshPicturesCount(ctx, pic.OwnerID.Int64)
			if err != nil {
				return status.Errorf(
					codes.Internal,
					"%s%s", refreshPicturesCountErrorPrefix, err,
				)
			}
		}

		err = s.notifyAccepted(ctx, pic, userCtx.UserID, isFirstTimeAccepted)
		if err != nil {
			return status.Errorf(codes.Internal, "notifyAccepted error: %v", err)
		}
	}

	return nil
}

func (s *Server) updateReplacementStatuses(
	ctx context.Context,
	userCtx authn.User,
	pic, replacePicture *schema.PictureRow,
) error {
	if pic.Status != schema.PictureStatusAccepted {
		_, success, err := s.repository.Accept(ctx, pic.ID, userCtx.UserID)
		if err != nil {
			return status.Errorf(codes.Internal, "Accept error: %v", err)
		}

		if success && pic.OwnerID.Valid {
			err = s.userRepository.RefreshPicturesCount(ctx, pic.OwnerID.Int64)
			if err != nil {
				return status.Errorf(codes.Internal, "%s%v", refreshPicturesCountErrorPrefix, err)
			}
		}
	}

	if replacePicture.Status != schema.PictureStatusRemoving &&
		replacePicture.Status != schema.PictureStatusRemoved {
		success, err := s.repository.QueueRemove(ctx, replacePicture.ID, userCtx.UserID)
		if err != nil {
			return status.Errorf(codes.Internal, "QueueRemove error: %v", err)
		}

		if success && replacePicture.OwnerID.Valid {
			err = s.userRepository.RefreshPicturesCount(ctx, replacePicture.OwnerID.Int64)
			if err != nil {
				return status.Errorf(codes.Internal, "%s%v", refreshPicturesCountErrorPrefix, err)
			}
		}
	}

	return nil
}

func hasModeratorFilters(inOptions *pb.PictureListOptions) bool {
	return inOptions.GetHasNoComments() || inOptions.GetCommentTopic() != nil ||
		inOptions.GetPictureItem().GetItemVehicleType() != nil || inOptions.GetHasSpecialName() ||
		inOptions.GetDfDistance() != nil || inOptions.GetPictureModerVote() != nil ||
		inOptions.GetHasNoPictureModerVote() || inOptions.GetHasNoReplacePicture() ||
		inOptions.GetReplacePicture() != nil || inOptions.GetHasNoPictureItem() || inOptions.GetHasNoPoint() ||
		inOptions.GetAddedFrom() != nil || inOptions.GetPictureItem().GetExcludeAncestorOrSelfId() != 0 ||
		len(inOptions.GetLicenses()) > 0
}

func (s *Server) updatePictureLicense(
	ctx context.Context, pictureID int64, values *pb.Picture, maskPaths []string, userCtx authn.User,
) error {
	// source_url before license: a claimed CC/PD license requires a source URL (see
	// picturevalidation.LicenseRequiresSourceURL), and setPictureLicense checks the picture's current
	// (post-update) source URL - so a source_url set in the same request must land first.
	if util.Contains(maskPaths, "source_url") {
		err := s.setPictureSourceURL(ctx, pictureID, values.GetSourceUrl(), userCtx)
		if err != nil {
			return err
		}
	}

	if util.Contains(maskPaths, "license") {
		err := s.setPictureLicense(ctx, pictureID, values.GetLicense(), userCtx)
		if err != nil {
			return err
		}
	}

	return nil
}
