package pictures

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"cloud.google.com/go/civil"
	"github.com/autowp/goautowp/api/pb"
	"github.com/autowp/goautowp/internal/audit"
	authn "github.com/autowp/goautowp/internal/auth"
	"github.com/autowp/goautowp/internal/catalogue"
	"github.com/autowp/goautowp/internal/daypictures"
	"github.com/autowp/goautowp/internal/duplicatefinder"
	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/frontend"
	"github.com/autowp/goautowp/internal/hosts"
	"github.com/autowp/goautowp/internal/image/sampler"
	"github.com/autowp/goautowp/internal/inboxbrands"
	"github.com/autowp/goautowp/internal/itemofdaycache"
	"github.com/autowp/goautowp/internal/items"
	"github.com/autowp/goautowp/internal/logging"
	"github.com/autowp/goautowp/internal/messaging"
	"github.com/autowp/goautowp/internal/pictures"
	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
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
	"google.golang.org/genproto/googleapis/type/date"
	"google.golang.org/genproto/googleapis/type/latlng"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/emptypb"
)

const (
	pictureTakenDateField   = "taken_date"
	picturePointField       = "point"
	pictureStatusField      = "status"
	pictureCropField        = "crop"
	pictureCopyrightsField  = "copyrights"
	pictureLicenseField     = "license"
	moderationTimeout       = 30 * time.Second
	newboxPicturesPerPage   = 60
	newboxPicturesPerLine   = 6
	newboxGroupTypeItem     = "item"
	newboxGroupTypePicture  = "picture"
	newboxGroupTypePictures = "pictures"

	galleryItemsPerPage = 10

	acceptReplaceMessageModeratorURL          = "ModeratorURL"
	messagePictureURL                         = "PictureURL"
	acceptReplaceMessageReplacementPictureURL = "ReplacementPictureURL"

	pictureModerVoteTemplateMessageField = "message"
)

type Server struct {
	pb.UnimplementedPicturesServer

	repository           *pictures.Repository
	auth                 *authn.Service
	events               *audit.Recorder
	hostManager          *hosts.Manager
	messagingRepository  *messaging.Repository
	userRepository       *users.Repository
	duplicateFinder      *duplicatefinder.Finder
	itemRepository       *items.Repository
	locations            map[string]*time.Location
	locationsMutex       sync.Mutex
	pictureExtractor     *pictureextractor.Extractor
	pictureItemExtractor *pictureitemextractor.Extractor
	itemExtractor        *itemextractor.Extractor
	catalogue            *catalogue.Service
	itemOfDayCached      *itemofdaycache.Cache
	inboxBrandsCached    *inboxbrands.Cache
}

type ServerDependencies struct {
	Repository           *pictures.Repository
	Auth                 *authn.Service
	Events               *audit.Recorder
	HostManager          *hosts.Manager
	MessagingRepository  *messaging.Repository
	UserRepository       *users.Repository
	DuplicateFinder      *duplicatefinder.Finder
	ItemRepository       *items.Repository
	PictureExtractor     *pictureextractor.Extractor
	PictureItemExtractor *pictureitemextractor.Extractor
	ItemExtractor        *itemextractor.Extractor
	Catalogue            *catalogue.Service
	ItemOfDayCached      *itemofdaycache.Cache
	InboxBrandsCached    *inboxbrands.Cache
}

func NewServer(deps ServerDependencies) *Server {
	return &Server{
		repository:           deps.Repository,
		auth:                 deps.Auth,
		events:               deps.Events,
		hostManager:          deps.HostManager,
		messagingRepository:  deps.MessagingRepository,
		userRepository:       deps.UserRepository,
		duplicateFinder:      deps.DuplicateFinder,
		itemRepository:       deps.ItemRepository,
		locations:            make(map[string]*time.Location),
		locationsMutex:       sync.Mutex{},
		pictureExtractor:     deps.PictureExtractor,
		pictureItemExtractor: deps.PictureItemExtractor,
		itemExtractor:        deps.ItemExtractor,
		catalogue:            deps.Catalogue,
		itemOfDayCached:      deps.ItemOfDayCached,
		inboxBrandsCached:    deps.InboxBrandsCached,
	}
}

func (s *Server) View(
	ctx context.Context,
	in *pb.PicturesViewRequest,
) (*emptypb.Empty, error) {
	if in.GetPictureId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	}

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

	vote, err := s.repository.Vote(ctx, in.GetPictureId(), in.GetValue(), userCtx.UserID)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	followup, cancel := context.WithTimeout(context.WithoutCancel(ctx), moderationTimeout)
	defer cancel()

	if err := s.itemOfDayCached.FlushItemOfDayCacheByPictureID(followup, in.GetPictureId()); err != nil {
		logging.Warnf("flush picture vote %d: %s", in.GetPictureId(), err)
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

	if in.GetId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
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

	return s.editPicture(ctx, pictureID, func(change *pictureEdit) error {
		currentStatus, err := change.edit.Status(ctx, pictureID)
		if err != nil {
			return moderationError(err)
		}

		if currentStatus == schema.PictureStatusRemoving {
			return status.Error(codes.FailedPrecondition, "picture is queued for removal")
		}

		success, err := change.edit.DeleteModerVote(ctx, pictureID, userCtx.UserID)
		if err != nil {
			return moderationError(err)
		}

		if success {
			err = change.edit.Record(ctx, audit.Event{
				UserID:   userCtx.UserID,
				Message:  fmt.Sprintf("Отменена заявка на принятие/удаление картинки %d", pictureID),
				Pictures: []int64{pictureID},
			})
			if err != nil {
				return moderationError(err)
			}
		}

		return nil
	})
}

func (s *Server) UpdateModerVote(
	ctx context.Context,
	in *pb.UpdateModerVoteRequest,
) (*pb.UpdateModerVoteResponse, error) {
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

	response := &pb.UpdateModerVoteResponse{}

	_, err = s.editPicture(ctx, in.GetPictureId(), func(change *pictureEdit) error {
		if in.GetSave() {
			template, saveErr := change.edit.CreateModerVoteTemplate(ctx, schema.PictureModerVoteTemplateRow{
				UserID: userCtx.UserID, Message: in.GetReason(), Vote: templateVote,
			})
			if saveErr != nil {
				return moderationError(saveErr)
			}

			response.Template = picturemapper.ModerVoteTemplateToProto(&template)
		}

		return change.updateModerVote(ctx, in, userCtx.UserID, templateVote)
	})
	if err != nil {
		return nil, err
	}

	return response, nil
}

func (s *pictureEdit) updateModerVote(
	ctx context.Context,
	in *pb.UpdateModerVoteRequest,
	moderator int64,
	templateVote int8,
) error {
	pictureID := in.GetPictureId()
	reason := in.GetReason()

	var vote uint8
	if templateVote > 0 {
		vote = 1
	}

	pic, err := s.edit.Picture(ctx, &query.PictureListOptions{ID: pictureID}, nil, pictures.OrderByNone)
	if err != nil {
		return moderationError(err)
	}

	changed, err := s.edit.CreateModerVote(ctx, pictureID, moderator, vote, reason)
	if err != nil {
		return moderationError(err)
	}

	if !changed {
		return nil
	}

	if (vote > 0 && pic.Status == schema.PictureStatusRemoving) ||
		(vote == 0 && pic.Status == schema.PictureStatusAccepted) {
		if err := s.returnToInbox(ctx, pic, moderator); err != nil {
			return err
		}
	}

	msgTemplate := "Подана заявка на удаление картинки %d"
	if vote > 0 {
		msgTemplate = "Подана заявка на принятие картинки %d"
	}

	if err := s.record(ctx, audit.Event{
		UserID: moderator, Message: fmt.Sprintf(msgTemplate, pictureID), Pictures: []int64{pictureID},
	}); err != nil {
		return moderationError(err)
	}

	s.edit.AfterCommit(func(ctx context.Context) {
		if err := s.server.notifyVote(ctx, pictureID, vote, reason, moderator); err != nil {
			logging.Errorf("notify moderator vote on picture %d: %s", pictureID, err)
		}
	})

	return nil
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

	if utf8.RuneCountInString(request.GetReason()) > schema.ModerVoteTemplateMessageMaxLength {
		problems = append(
			problems,
			fmt.Sprintf(validation.StringLengthTooLong, schema.ModerVoteTemplateMessageMaxLength),
		)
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

	counts, err := s.repository.UserPictureSummary(ctx, userCtx.UserID)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &pb.PicturesUserSummary{AcceptedCount: counts.Accepted, InboxCount: counts.Inbox}, nil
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

	if err := s.repository.Normalize(ctx, pictureID, userID); err != nil {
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

	if err := s.repository.Flop(ctx, pictureID, userID); err != nil {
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

	if in.GetId() <= 0 || in.GetSimilarPictureId() <= 0 {
		return nil, status.Errorf(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	}

	if err = s.duplicateFinder.HideSimilar(ctx, in.GetId(), in.GetSimilarPictureId(), userCtx.UserID); err != nil {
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

	if in.GetId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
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

	maskPaths, err := pictureUpdatePaths(in.GetUpdateMask().GetPaths())
	if err != nil {
		return nil, err
	}

	if values.GetItemId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	}

	var updateCrop, updatePerspective bool

	for _, path := range maskPaths {
		switch path {
		case pictureCropField:
			updateCrop = true
		case "perspective_id":
			updatePerspective = true

			if values.GetPerspectiveId() < 0 || in.GetExpectedPerspectiveId() < 0 ||
				values.GetType() != pb.PictureItemType_PICTURE_ITEM_CONTENT {
				return nil, status.Error(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
			}
		default:
			return nil, status.Error(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
		}
	}

	var area pictures.PictureItemArea

	if updateCrop {
		if !util.Contains(userCtx.Roles, users.RoleModer) {
			return nil, status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
		}

		area, err = pictureItemArea(values.GetCrop())
		if err != nil {
			return nil, err
		}
	}

	return s.editItem(ctx, values.GetPictureId(), []int64{values.GetItemId()}, func(change *pictureEdit) error {
		change.skipFlush = true

		if updateCrop {
			if err := change.setPictureItemArea(ctx, in, userCtx, area); err != nil {
				return err
			}
		}

		if updatePerspective {
			return change.setPictureItemPerspective(ctx, values, userCtx, in.GetExpectedPerspectiveId())
		}

		return nil
	})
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

	if in.GetPerspectiveId() < 0 || in.GetExpectedPerspectiveId() < 0 ||
		(in.GetPerspectiveId() != 0 && in.GetType() != pb.PictureItemType_PICTURE_ITEM_CONTENT) {
		return nil, status.Error(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	}

	pictureItemType := picturemapper.ItemTypeFromProto(in.GetType())

	return s.editItem(
		ctx,
		in.GetPictureId(),
		[]int64{in.GetNewItemId(), in.GetItemId()},
		func(change *pictureEdit) error {
			if err := change.requireManagePictureItem(ctx, userCtx, in.GetType(), in.GetPictureId()); err != nil {
				return err
			}

			change.edit.AfterCommit(s.inboxBrandsCached.Invalidate)

			moved, err := change.edit.SetPictureItemItemID(
				ctx,
				in.GetPictureId(),
				in.GetItemId(),
				pictureItemType,
				in.GetNewItemId(),
				userCtx.UserID,
			)
			switch {
			case errors.Is(err, pictures.ErrSuppressedCredit):
				return status.Error(codes.FailedPrecondition, err.Error())
			case errors.Is(err, pictures.ErrLinkExists):
				return status.Error(codes.AlreadyExists, err.Error())
			case err != nil:
				return errutil.Wrap(err, "move picture link")
			case in.GetPerspectiveId() > 0 && (moved || in.GetItemId() == in.GetNewItemId()):
				return change.setPictureItemPerspective(ctx, &pb.PictureItem{
					PictureId: in.GetPictureId(), ItemId: in.GetNewItemId(),
					Type: in.GetType(), PerspectiveId: in.GetPerspectiveId(),
				}, userCtx, in.GetExpectedPerspectiveId())
			default:
				return nil
			}
		},
	)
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

	return s.editItem(ctx, in.GetPictureId(), []int64{in.GetItemId()}, func(change *pictureEdit) error {
		if err := change.requireManagePictureItem(ctx, userCtx, in.GetType(), in.GetPictureId()); err != nil {
			return err
		}

		pictureItemType := picturemapper.ItemTypeFromProto(in.GetType())

		success, err := change.edit.DeletePictureItem(
			ctx,
			in.GetPictureId(),
			in.GetItemId(),
			pictureItemType,
		)
		if err != nil {
			return status.Error(codes.Internal, err.Error())
		}

		if !success {
			return status.Errorf(codes.NotFound, grpcerrors.NotFoundMessage)
		}

		change.edit.AfterCommit(s.inboxBrandsCached.Invalidate)

		err = change.edit.Record(ctx, audit.Event{
			UserID:   userCtx.UserID,
			Message:  fmt.Sprintf("Картинка %d отвязана от %d", in.GetPictureId(), in.GetItemId()),
			Pictures: []int64{in.GetPictureId()},
			Items:    []int64{in.GetItemId()},
		})
		if err != nil {
			return status.Error(codes.Internal, err.Error())
		}

		return nil
	})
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

	if in.GetPerspectiveId() < 0 {
		return nil, status.Error(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	}

	return s.editItem(ctx, in.GetPictureId(), []int64{in.GetItemId()}, func(change *pictureEdit) error {
		if err := change.requireManagePictureItem(ctx, userCtx, in.GetType(), in.GetPictureId()); err != nil {
			return err
		}

		pictureItemType := picturemapper.ItemTypeFromProto(in.GetType())

		if pictureItemType == schema.PictureItemTypeAuthor {
			suppressed, suppErr := change.edit.PictureAuthorSuppressed(ctx, in.GetPictureId())
			if suppErr != nil {
				return status.Error(codes.Internal, suppErr.Error())
			}

			if suppressed {
				return status.Error(
					codes.FailedPrecondition,
					pictures.ErrSuppressedCredit.Error(),
				)
			}
		}

		success, err := change.edit.CreatePictureItem(
			ctx, in.GetPictureId(), in.GetItemId(), pictureItemType, in.GetPerspectiveId(), userCtx.UserID,
		)
		if err != nil {
			return status.Error(codes.Internal, err.Error())
		}

		if success {
			change.edit.AfterCommit(s.inboxBrandsCached.Invalidate)

			err = change.edit.Record(ctx, audit.Event{
				UserID: userCtx.UserID,
				Message: fmt.Sprintf(
					"Картинка %d связана с %d",
					in.GetPictureId(), in.GetItemId(),
				),
				Pictures: []int64{in.GetPictureId()},
				Items:    []int64{in.GetItemId()},
			})
			if err != nil {
				return status.Error(codes.Internal, err.Error())
			}

			if pictureItemType == schema.PictureItemTypeAuthor {
				if err := change.edit.RecordAuthorHit(ctx, in.GetItemId()); err != nil {
					return moderationError(err)
				}
			}
		}

		return nil
	})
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

	return s.editPicture(ctx, in.GetId(), func(change *pictureEdit) error {
		if err := change.edit.ClearReplacePicture(ctx, in.GetId(), userCtx.UserID); err != nil {
			return moderationError(err)
		}

		return nil
	})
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

	if !util.Contains(userCtx.Roles, users.RoleModer) || !util.Contains(userCtx.Roles, users.RolePicturesModer) {
		return nil, status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	if in.GetId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	}

	pair, err := s.repository.AcceptReplacement(ctx, in.GetId(), userCtx.UserID)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil, status.Error(codes.NotFound, grpcerrors.NotFoundMessage)
	case errors.Is(err, pictures.ErrConflictingSuppression), errors.Is(err, pictures.ErrReplacementResolved),
		errors.Is(err, pictures.ErrInvalidReplacement):
		return nil, status.Error(codes.FailedPrecondition, err.Error())
	case err != nil:
		return nil, status.Error(codes.Internal, err.Error())
	}

	s.notifyReplacement(ctx, userCtx.UserID, pair)

	return &emptypb.Empty{}, nil
}

// moderOnlyUpdatePictureFields are UpdatePictureRequest mask paths that require RoleModer regardless of ownership.
var moderOnlyUpdatePictureFields = []string{
	"special_name",
	pictureTakenDateField,
	pictureStatusField,
	pictureCopyrightsField,
	picturePointField,
}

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
	if pictureID <= 0 {
		return nil, status.Error(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	}

	maskPaths, err := pictureUpdatePaths(in.GetUpdateMask().GetPaths())
	if err != nil {
		return nil, err
	}

	for _, path := range maskPaths {
		switch path {
		case "special_name",
			pictureTakenDateField,
			pictureStatusField,
			pictureCopyrightsField,
			picturePointField,
			pictureCropField,
			pictureLicenseField,
			"source_url":
		default:
			return nil, status.Errorf(codes.InvalidArgument, "unknown picture update path: %s", path)
		}
	}

	isModer := util.Contains(userCtx.Roles, users.RoleModer)
	if !isModer && hasModeratorField(maskPaths) {
		return nil, status.Errorf(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	var inDate takenDate
	if util.Contains(maskPaths, pictureTakenDateField) {
		inDate, err = parseTakenDate(values.GetTakenDate())
		if err != nil {
			return nil, err
		}
	}

	if util.Contains(maskPaths, pictureLicenseField) && !picturevalidation.ValidLicense(values.GetLicense()) {
		return nil, status.Error(codes.InvalidArgument, "unknown license")
	}

	return s.editPicture(ctx, pictureID, func(change *pictureEdit) error {
		return change.update(ctx, in, maskPaths, inDate, userCtx)
	})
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
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}

	if options == nil || options.PictureID <= 0 || options.ItemID <= 0 || options.TypeID == 0 {
		return nil, status.Error(codes.InvalidArgument, "invalid picture item key")
	}

	row, err := s.repository.PictureItem(ctx, options)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, status.Error(codes.NotFound, grpcerrors.NotFoundMessage)
	}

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

	if inOptions.GetPictureId() < 0 || inOptions.GetItemId() < 0 {
		return nil, status.Error(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	}

	if inOptions.GetPictureId() == 0 && inOptions.GetItemId() == 0 {
		return nil, status.Errorf(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	options, err := querymapper.PictureItemListOptionsFromProto(inOptions)
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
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

	if in.GetOptions().GetId() < 0 || proto.Size(in.GetOptions()) == 0 {
		return nil, status.Error(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	}

	options, err := s.pictureOptions(ctx, in, userCtx, "")
	if err != nil {
		return nil, err
	}

	isModer := util.Contains(userCtx.Roles, users.RoleModer)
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

	options, err := s.pictureOptions(ctx, in, userCtx, "")
	if err != nil {
		return nil, err
	}

	order := picturemapper.OrderFromProto(in.GetOrder())
	fields := picturemapper.FieldsFromProto(in.GetFields())

	rows, pages, err := s.repository.Pictures(ctx, options, fields, order, in.GetPaginator())
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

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

	options, err := s.pictureOptions(ctx, in, userCtx, "")
	if err != nil {
		return nil, err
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

func pictureDay(value *date.Date) (civil.Date, error) {
	day, err := querymapper.PictureDate(value)
	if err != nil {
		return civil.Date{}, status.Error(codes.InvalidArgument, err.Error())
	}

	if day == nil {
		return civil.Date{}, nil
	}

	return *day, nil
}

func (s *Server) GetInbox(ctx context.Context, in *pb.InboxRequest) (*pb.Inbox, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if userCtx.UserID == 0 {
		return nil, status.Errorf(codes.Unauthenticated, grpcerrors.UnauthenticatedMessage)
	}

	inCurrentDate, err := pictureDay(in.GetDate())
	if err != nil {
		return nil, err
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

	service, err := daypictures.New(
		s.repository, schema.PictureTableCreatedAtColName, timezone, &listOptions, inCurrentDate,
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

	inCurrentDate, err := pictureDay(in.GetDate())
	if err != nil {
		return nil, err
	}

	listOptions := query.PictureListOptions{
		Status: schema.PictureStatusAccepted,
	}

	timezone, err := s.resolveTimezone(ctx, userCtx.UserID, in.GetLanguage())
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	service, err := daypictures.New(
		s.repository,
		schema.PictureTableAcceptDatetimeColName,
		timezone,
		&listOptions,
		inCurrentDate,
	)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	err = service.SetCurrentDateToLastIfEmptyDate(ctx)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	currentDate := service.CurrentDate()

	if currentDate.IsZero() {
		return &pb.Newbox{Paginator: &pb.Pages{}}, nil
	}

	// The paginator below already counts the current day's pictures.
	var (
		prevDate, nextDate   civil.Date
		prevCount, nextCount int32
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

	if err = dayGroup.Wait(); err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	groups, pages, err := s.newboxGroups(
		ctx,
		currentDate,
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
		CurrentCount: pages.TotalItemCount,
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
	if id <= 0 {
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

	pictureIdentity := in.GetPictureIdentity()
	request := in.GetRequest()
	options := request.GetOptions()

	repoOptions, err := s.pictureOptions(ctx, request, userCtx, pictureIdentity)
	if err != nil {
		return nil, err
	}

	repoOptions.Limit = galleryItemsPerPage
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
			page, err := s.repository.PicturePage(ctx, repoOptions, row.ID, order)
			if errors.Is(err, sql.ErrNoRows) {
				return nil, status.Error(codes.NotFound, grpcerrors.NotFoundMessage)
			}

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
	res, err := s.catalogue.Perspectives(ctx)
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

// Picture moderators may manage any link. Uploaders may edit the author of their own inbox pictures.
func (s *pictureEdit) requireManagePictureItem(
	ctx context.Context, userCtx authn.User, pictureItemType pb.PictureItemType, pictureID int64,
) error {
	if util.Contains(userCtx.Roles, users.RolePicturesModer) {
		return nil
	}

	if pictureItemType != pb.PictureItemType_PICTURE_ITEM_AUTHOR || userCtx.UserID == 0 || pictureID == 0 {
		return status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	ownerID, pictureStatus, found, err := s.edit.PictureOwnerAndStatus(ctx, pictureID)
	if err != nil {
		return status.Error(codes.Internal, err.Error())
	}

	if !found || ownerID != userCtx.UserID || pictureStatus != schema.PictureStatusInbox {
		return status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	return nil
}

func (s *pictureEdit) setPictureStatus(
	ctx context.Context, pictureID int64, targetStatus pb.PictureStatus, userCtx authn.User,
) error {
	pic, err := s.edit.Picture(
		ctx, &query.PictureListOptions{ID: pictureID}, nil, pictures.OrderByNone,
	)
	if err != nil {
		return status.Error(codes.Internal, err.Error())
	}

	if picturemapper.StatusToProto(pic.Status) != targetStatus {
		s.skipFlush = false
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

			return s.returnToInbox(ctx, pic, userCtx.UserID)
		case schema.PictureStatusAccepted:
			canUnaccept := util.Contains(userCtx.Roles, users.RolePicturesModer)
			if !canUnaccept {
				return status.Errorf(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
			}

			return s.returnToInbox(ctx, pic, userCtx.UserID)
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

		success, err := s.edit.QueueRemove(ctx, pic.ID, userCtx.UserID, pic.Status)
		if err != nil {
			return moderationError(err)
		}

		if success {
			s.edit.AfterCommit(s.server.inboxBrandsCached.Invalidate)
			s.edit.AfterCommit(func(ctx context.Context) {
				if err := s.server.notifyRemoving(ctx, pic, userCtx.UserID); err != nil {
					logging.Errorf("notify picture removal %d: %s", pic.ID, err)
				}
			})
		}

	case pb.PictureStatus_PICTURE_STATUS_REMOVED:
		return status.Errorf(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)

	case pb.PictureStatus_PICTURE_STATUS_UNKNOWN:
		return status.Errorf(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	default:
		return status.Errorf(codes.InvalidArgument, "unknown picture status %d", targetStatus)
	}

	return nil
}

func (s *pictureEdit) setPictureCopyrights(
	ctx context.Context, pictureID int64, copyrights string, userCtx authn.User,
) error {
	success, textID, err := s.edit.SetPictureCopyrights(ctx, pictureID, copyrights, userCtx.UserID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return status.Errorf(codes.NotFound, grpcerrors.NotFoundMessage)
		}

		return status.Error(codes.Internal, err.Error())
	}

	if success {
		err = s.record(ctx, audit.Event{
			UserID:   userCtx.UserID,
			Message:  "Редактирование текста копирайтов изображения",
			Pictures: []int64{pictureID},
		})
		if err != nil {
			return status.Error(codes.Internal, err.Error())
		}

		if err := s.edit.QueueCopyrights(ctx, pictureID, textID, userCtx.UserID); err != nil {
			return status.Error(codes.Internal, err.Error())
		}

		if _, err = s.edit.Compliance().RecordTextMatches(ctx, copyrights, pictureID); err != nil {
			return status.Error(codes.Internal, err.Error())
		}
	}

	return nil
}

func (s *pictureEdit) setPicturePoint(
	ctx context.Context, pictureID int64, point *latlng.LatLng, userCtx authn.User,
) error {
	var orbPoint *orb.Point

	if point != nil {
		const maxLatitude, maxLongitude = 90, 180

		lat, lng := point.GetLatitude(), point.GetLongitude()
		if !(lat >= -maxLatitude && lat <= maxLatitude && lng >= -maxLongitude && lng <= maxLongitude) {
			return status.Error(codes.InvalidArgument, "invalid picture coordinates")
		}

		orbPoint = &orb.Point{lng, lat}
	}

	success, err := s.edit.SetPicturePoint(ctx, pictureID, orbPoint)
	if err != nil {
		return status.Error(codes.Internal, err.Error())
	}

	if success {
		err = s.record(ctx, audit.Event{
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
func (s *pictureEdit) requirePictureOwnerOrModer(
	ctx context.Context, pictureID int64, userCtx authn.User, allowAcceptedIfEmpty bool,
) (*schema.PictureRow, error) {
	pic, err := s.edit.Picture(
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

func cropCoordinates(crop *pb.PictureCrop) sampler.Crop {
	return sampler.Crop{
		Left:   int(crop.GetLeft()),
		Top:    int(crop.GetTop()),
		Width:  int(crop.GetWidth()),
		Height: int(crop.GetHeight()),
	}
}

func cropValue(crop *pb.PictureCrop) *sampler.Crop {
	if crop == nil {
		return nil
	}

	value := cropCoordinates(crop)

	return &value
}

func (s *pictureEdit) setPictureCrop(
	ctx context.Context, pictureID int64, crop, expected *pb.PictureCrop, userCtx authn.User,
) error {
	pic, err := s.requirePictureOwnerOrModer(ctx, pictureID, userCtx, false)
	if err != nil {
		return err
	}

	changed, err := s.edit.SetPictureCrop(ctx, pic, cropCoordinates(crop), cropValue(expected))
	if err != nil {
		return moderationError(err)
	}

	if !changed {
		return nil
	}

	err = s.record(ctx, audit.Event{
		UserID:   userCtx.UserID,
		Message:  "Выделение области на картинке",
		Pictures: []int64{pictureID},
	})
	if err != nil {
		return status.Error(codes.Internal, err.Error())
	}

	return nil
}

func (s *pictureEdit) setPictureLicense(
	ctx context.Context, pic *schema.PictureRow, license pb.PictureLicense, userCtx authn.User,
) error {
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

	if pic.LicenseID == newLicense {
		return nil
	}

	err := s.edit.SetPictureLicense(ctx, pic.ID, newLicense)
	if err != nil {
		return status.Error(codes.Internal, err.Error())
	}

	err = s.record(ctx, audit.Event{
		UserID: userCtx.UserID,
		Message: fmt.Sprintf(
			"Изменение лицензии изображения: %s → %s",
			picturemapper.LicenseToProto(pic.LicenseID).String(), license.String(),
		),
		Pictures: []int64{pic.ID},
	})
	if err != nil {
		return status.Error(codes.Internal, err.Error())
	}

	return nil
}

func (s *pictureEdit) setPictureSourceURL(
	ctx context.Context, pic *schema.PictureRow, sourceURL string, changingLicense bool, userCtx authn.User,
) error {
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

	if !changingLicense && sourceURL == "" &&
		picturevalidation.LicenseRequiresSourceURL(picturemapper.LicenseToProto(pic.LicenseID)) {
		return status.Error(codes.InvalidArgument, "source_url is required for the current licence")
	}

	if sourceURL == pic.SourceURL.String {
		return nil
	}

	err = s.edit.SetPictureSourceURL(ctx, pic.ID, sourceURL, userCtx.UserID)
	if err != nil {
		return status.Error(codes.Internal, err.Error())
	}

	err = s.record(ctx, audit.Event{
		UserID: userCtx.UserID,
		Message: fmt.Sprintf(
			"Изменение источника изображения: %q → %q",
			pic.SourceURL.String, sourceURL,
		),
		Pictures: []int64{pic.ID},
	})
	if err != nil {
		return status.Error(codes.Internal, err.Error())
	}

	pic.SourceURL = sql.NullString{String: sourceURL, Valid: sourceURL != ""}

	return nil
}

func (s *pictureEdit) setPictureItemArea(
	ctx context.Context,
	request *pb.UpdatePictureItemRequest,
	userCtx authn.User,
	area pictures.PictureItemArea,
) error {
	values := request.GetPictureItem()
	pictureItemType := picturemapper.ItemTypeFromProto(values.GetType())

	err := s.edit.SetPictureItemArea(
		ctx,
		values.GetPictureId(),
		values.GetItemId(),
		pictureItemType,
		area,
		cropValue(request.GetExpectedCrop()),
	)
	if err != nil {
		return moderationError(err)
	}

	err = s.record(ctx, audit.Event{
		UserID:   userCtx.UserID,
		Message:  "Выделение области на картинке",
		Pictures: []int64{values.GetPictureId()},
		Items:    []int64{values.GetItemId()},
	})
	if err != nil {
		return moderationError(err)
	}

	return nil
}

func (s *pictureEdit) setPictureItemPerspective(
	ctx context.Context, values *pb.PictureItem, userCtx authn.User, expected int32,
) error {
	if !util.Contains(userCtx.Roles, users.RoleModer) {
		pictureID := values.GetPictureId()
		if pictureID == 0 {
			return status.Error(codes.NotFound, grpcerrors.NotFoundMessage)
		}

		pic, err := s.edit.Picture(
			ctx, &query.PictureListOptions{ID: pictureID}, nil, pictures.OrderByNone,
		)
		if err != nil {
			return moderationError(err)
		}

		if !pic.OwnerID.Valid || pic.OwnerID.Int64 != userCtx.UserID ||
			pic.Status != schema.PictureStatusInbox {
			return status.Errorf(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
		}
	}

	pictureItemType := picturemapper.ItemTypeFromProto(values.GetType())

	changed, err := s.edit.SetPictureItemPerspective(
		ctx,
		values.GetPictureId(),
		values.GetItemId(),
		pictureItemType,
		values.GetPerspectiveId(),
		userCtx.UserID,
		expected,
	)
	if err != nil {
		return moderationError(err)
	}

	if !changed {
		return nil
	}

	err = s.record(ctx, audit.Event{
		UserID:   userCtx.UserID,
		Message:  "Установка ракурса картинки",
		Pictures: []int64{values.GetPictureId()},
		Items:    []int64{values.GetItemId()},
	})
	if err != nil {
		return moderationError(err)
	}

	return nil
}

func (s *pictureEdit) returnToInbox(ctx context.Context, pic *schema.PictureRow, userID int64) error {
	if err := s.edit.ReturnToInbox(ctx, pic, userID); err != nil {
		return moderationError(err)
	}

	s.edit.AfterCommit(s.server.inboxBrandsCached.Invalidate)

	if pic.Status == schema.PictureStatusAccepted {
		s.edit.AfterCommit(func(ctx context.Context) {
			if err := s.server.NotifyInboxed(ctx, pic, userID); err != nil {
				logging.Errorf("notify inboxed picture %d: %s", pic.ID, err)
			}
		})
	}

	return nil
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
	if pictureID <= 0 {
		return 0, status.Error(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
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
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), moderationTimeout)
	defer cancel()

	var result error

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
			result = fmt.Errorf("sendLocalizedMessage: %w", err)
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
		result = errors.Join(result, fmt.Errorf("sendMessage: %w", err))
	}

	return result
}

func (s *Server) notifyRemoving(
	ctx context.Context,
	pic *schema.PictureRow,
	userID int64,
) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), moderationTimeout)
	defer cancel()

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

func (s *pictureEdit) canAccept(
	ctx context.Context,
	picture *schema.PictureRow,
	roles []string,
) (bool, error) {
	if !util.Contains(roles, users.RolePicturesModer) {
		return false, nil
	}

	result, err := s.edit.CanAccept(ctx, picture)

	return result, errutil.Wrap(err, "pictures.canAccept: CanAccept")
}

func (s *pictureEdit) pictureCanDelete(
	ctx context.Context, picture *schema.PictureRow, roles []string, userID int64,
) (bool, error) {
	canDelete, err := s.edit.CanDelete(ctx, picture)
	if err != nil {
		return false, fmt.Errorf("pictures.pictureCanDelete: CanDelete: %w", err)
	}

	if !canDelete {
		return false, nil
	}

	if util.Contains(roles, users.RolePicturesModer) {
		hasVote, err := s.edit.HasVote(ctx, picture.ID, userID)
		if err != nil {
			return false, fmt.Errorf("pictures.pictureCanDelete: HasVote: %w", err)
		}

		if hasVote {
			acceptVotes, err := s.edit.PositiveVotesCount(ctx, picture.ID)
			if err != nil {
				return false, fmt.Errorf("pictures.pictureCanDelete: PositiveVotesCount: %w", err)
			}

			deleteVotes, err := s.edit.NegativeVotesCount(ctx, picture.ID)
			if err != nil {
				return false, fmt.Errorf("pictures.pictureCanDelete: NegativeVotesCount: %w", err)
			}

			return deleteVotes > acceptVotes, nil
		}
	}

	return false, nil
}

func (s *Server) notifyReplacement(ctx context.Context, moderator int64, pair *pictures.PictureReplacement) {
	ctx = context.WithoutCancel(ctx)
	pic, replacePicture := pair.Incoming, pair.Outgoing

	go func() {
		cacheCtx, cancel := context.WithTimeout(ctx, moderationTimeout)
		defer cancel()

		s.inboxBrandsCached.Invalidate(cacheCtx)
	}()

	for _, id := range []int64{replacePicture.ID, pic.ID} {
		go func() {
			cacheCtx, cancel := context.WithTimeout(ctx, moderationTimeout)
			defer cancel()

			if err := s.itemOfDayCached.FlushItemOfDayCacheByPictureID(cacheCtx, id); err != nil {
				logging.Errorf("flush replaced picture %d: %s", id, err)
			}
		}()
	}

	s.notifyReplacementOwners(ctx, moderator, pair)
}

func (s *Server) notifyReplacementOwners(ctx context.Context, moderator int64, pair *pictures.PictureReplacement) {
	pic, replacePicture := pair.Incoming, pair.Outgoing
	// pms
	recipients := make(map[int64]sql.NullInt64)

	if pic.OwnerID.Valid {
		recipients[pic.OwnerID.Int64] = pic.OwnerID
	}

	if replacePicture.OwnerID.Valid {
		recipients[replacePicture.OwnerID.Int64] = replacePicture.OwnerID
	}

	lookupCtx, cancel := context.WithTimeout(ctx, moderationTimeout)
	defer cancel()

	user, err := s.userRepository.User(
		lookupCtx,
		&query.UserListOptions{ID: moderator},
		users.UserFields{},
		users.OrderByNone,
	)
	if err != nil {
		logging.Errorf("load replacement moderator %d: %s", moderator, err)

		return
	}

	for _, recipient := range recipients {
		sendCtx, stop := context.WithTimeout(ctx, moderationTimeout)
		err = s.sendLocalizedMessage(
			sendCtx, moderator, recipient, "pm/user-%s-accept-replace-%s-%s",
			func(lang string) (map[string]any, error) {
				uri, err := s.hostManager.URIByLanguage(lang)
				if err != nil {
					return nil, fmt.Errorf("pictures.AcceptReplacePicture: URIByLanguage: %w", err)
				}

				return map[string]any{
					acceptReplaceMessageModeratorURL:          frontend.UserURL(uri, moderator, user.Identity),
					messagePictureURL:                         frontend.PictureURL(uri, replacePicture.Identity),
					acceptReplaceMessageReplacementPictureURL: frontend.PictureURL(uri, pic.Identity),
				}, nil
			})

		stop()

		if err != nil {
			logging.Errorf("notify owner %d of replacement %d: %s", recipient.Int64, pic.ID, err)
		}
	}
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

func (s *Server) pictureOptions(
	ctx context.Context,
	in *pb.PicturesRequest,
	userCtx authn.User,
	galleryIdentity string,
) (*query.PictureListOptions, error) {
	options, err := querymapper.PictureListOptionsFromProto(in.GetOptions())
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}

	isModer := util.Contains(userCtx.Roles, users.RoleModer)
	if galleryIdentity == "" {
		if err = s.isRestricted(in, isModer, userCtx.UserID); err != nil {
			return nil, err
		}
	}

	if options == nil {
		options = &query.PictureListOptions{}
	}

	restrictPictureListOptionsToModer(options, isModer)
	options.VisibleOnly = !isModer
	options.ViewerID = userCtx.UserID
	options.Limit = in.GetLimit()
	options.Page = in.GetPage()

	if options.CreatedAt != nil || options.AcceptDate != nil || options.AddedFrom != nil {
		options.Timezone, err = s.resolveTimezone(ctx, userCtx.UserID, in.GetLanguage())
		if err != nil {
			return nil, status.Error(codes.Internal, err.Error())
		}
	}

	return options, nil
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
		inOptions.GetCreateDate().GetYear() == 0 && inOptions.GetId() == 0 && inOptions.GetIdentity() == ""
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
		OtherNames:  true,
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
			&query.ItemListOptions{ItemIDs: itemGroupIDs, Language: lang},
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

func (s *pictureEdit) acceptPicture(ctx context.Context, pic *schema.PictureRow, userCtx authn.User) error {
	canAccept, err := s.canAccept(ctx, pic, userCtx.Roles)
	if err != nil {
		return status.Errorf(codes.Internal, "%v", err)
	}

	if !canAccept {
		return status.Errorf(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	first, success, err := s.edit.Accept(ctx, pic.ID, userCtx.UserID, pic.Status)
	if err != nil {
		return moderationError(err)
	}

	if success {
		s.edit.AfterCommit(s.server.inboxBrandsCached.Invalidate)
		s.edit.AfterCommit(func(ctx context.Context) {
			if err := s.server.notifyAccepted(ctx, pic, userCtx.UserID, first); err != nil {
				logging.Errorf("notify picture acceptance %d: %s", pic.ID, err)
			}
		})
	}

	return nil
}

func moderationError(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return status.Error(codes.NotFound, grpcerrors.NotFoundMessage)
	}

	if errors.Is(err, pictures.ErrReplacementResolved) {
		return status.Error(codes.FailedPrecondition, err.Error())
	}

	if errors.Is(err, pictures.ErrPerspectiveChanged) || errors.Is(err, pictures.ErrStatusChanged) ||
		errors.Is(err, sampler.ErrCropChanged) {
		return status.Error(codes.Aborted, err.Error())
	}

	return status.Error(codes.Internal, err.Error())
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

func (s *pictureEdit) updatePictureLicense(
	ctx context.Context, pictureID int64, values *pb.Picture, maskPaths []string, userCtx authn.User,
) error {
	changingLicense := util.Contains(maskPaths, pictureLicenseField)

	changingSource := util.Contains(maskPaths, "source_url")
	if !changingLicense && !changingSource {
		return nil
	}

	pic, err := s.requirePictureOwnerOrModer(ctx, pictureID, userCtx, true)
	if err != nil {
		return err
	}

	// source_url before license: a claimed CC/PD license requires a source URL (see
	// picturevalidation.LicenseRequiresSourceURL), and setPictureLicense checks the picture's current
	// (post-update) source URL - so a source_url set in the same request must land first.
	if changingSource {
		err := s.setPictureSourceURL(
			ctx,
			pic,
			values.GetSourceUrl(),
			changingLicense,
			userCtx,
		)
		if err != nil {
			return err
		}
	}

	if changingLicense {
		err := s.setPictureLicense(ctx, pic, values.GetLicense(), userCtx)
		if err != nil {
			return err
		}
	}

	return nil
}

type pictureEdit struct {
	skipFlush bool
	server    *Server
	edit      *pictures.Edit
}

func (s *pictureEdit) record(ctx context.Context, event audit.Event) error {
	s.skipFlush = false

	return errutil.Wrap(s.edit.Record(ctx, event), "record picture change")
}

func (s *Server) editPicture(ctx context.Context, id int64, apply func(*pictureEdit) error) (*emptypb.Empty, error) {
	return s.editItem(ctx, id, nil, apply)
}

func (s *Server) editItem(
	ctx context.Context,
	id int64, itemIDs []int64,
	apply func(*pictureEdit) error,
) (*emptypb.Empty, error) {
	if id <= 0 {
		return nil, status.Error(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	}

	change := &pictureEdit{server: s}

	err := s.repository.WithItemEdit(ctx, id, itemIDs, func(edit *pictures.Edit) error {
		change.edit = edit

		return apply(change)
	})
	if err != nil {
		if st, ok := status.FromError(err); ok {
			return nil, st.Err()
		}

		if errors.Is(err, sql.ErrNoRows) {
			return nil, status.Error(codes.NotFound, grpcerrors.NotFoundMessage)
		}

		return nil, moderationError(err)
	}

	if change.skipFlush {
		return &emptypb.Empty{}, nil
	}

	followup, cancel := context.WithTimeout(context.WithoutCancel(ctx), moderationTimeout)
	defer cancel()

	if len(itemIDs) > 0 {
		err = s.itemOfDayCached.FlushPictureItems(followup, itemIDs)
	} else {
		err = s.itemOfDayCached.FlushItemOfDayCacheByPictureID(followup, id)
	}

	if err != nil {
		logging.Errorf("flush updated picture %d: %s", id, err)
	}

	return &emptypb.Empty{}, nil
}

func (s *pictureEdit) update(
	ctx context.Context,
	request *pb.UpdatePictureRequest,
	maskPaths []string,
	inDate takenDate,
	userCtx authn.User,
) error {
	s.skipFlush = true
	values := request.GetPicture()
	pictureID := values.GetId()

	success, err := s.edit.UpdatePicture(
		ctx, pictureID, values.GetSpecialName(),
		inDate.year, inDate.month, inDate.day,
		maskPaths,
	)
	if err != nil {
		return status.Error(codes.Internal, err.Error())
	}

	if success {
		err = s.record(ctx, audit.Event{
			UserID:   userCtx.UserID,
			Message:  "Редактирование изображения (дата, особое название)",
			Pictures: []int64{pictureID},
		})
		if err != nil {
			return status.Error(codes.Internal, err.Error())
		}
	}

	if util.Contains(maskPaths, pictureStatusField) {
		err = s.setPictureStatus(ctx, pictureID, values.GetStatus(), userCtx)
		if err != nil {
			return err
		}
	}

	if util.Contains(maskPaths, pictureCopyrightsField) {
		err = s.setPictureCopyrights(ctx, pictureID, values.GetCopyrights(), userCtx)
		if err != nil {
			return err
		}
	}

	if util.Contains(maskPaths, picturePointField) {
		err = s.setPicturePoint(ctx, pictureID, values.GetPoint(), userCtx)
		if err != nil {
			return err
		}
	}

	if util.Contains(maskPaths, pictureCropField) {
		err = s.setPictureCrop(ctx, pictureID, values.GetCrop(), request.GetExpectedCrop(), userCtx)
		if err != nil {
			return err
		}
	}

	if err := s.updatePictureLicense(ctx, pictureID, values, maskPaths, userCtx); err != nil {
		return err
	}

	return nil
}
