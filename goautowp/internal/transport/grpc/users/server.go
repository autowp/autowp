package users

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/autowp/goautowp/api/pb"
	authn "github.com/autowp/goautowp/internal/auth"
	"github.com/autowp/goautowp/internal/config"
	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/transport/grpc/grpcerrors"
	"github.com/autowp/goautowp/internal/transport/grpc/userextractor"
	"github.com/autowp/goautowp/internal/users"
	"github.com/autowp/goautowp/internal/util"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
)

type Server struct {
	pb.UnimplementedUsersServer

	auth           *authn.Service
	userRepository *users.Repository
	languages      map[string]config.LanguageConfig
	captcha        bool
	userExtractor  *userextractor.Extractor
}

func NewServer(
	auth *authn.Service,
	userRepository *users.Repository,
	languages map[string]config.LanguageConfig,
	captcha bool,
	userExtractor *userextractor.Extractor,
) *Server {
	return &Server{
		auth:           auth,
		userRepository: userRepository,
		languages:      languages,
		captcha:        captcha,
		userExtractor:  userExtractor,
	}
}

func (s *Server) Me(ctx context.Context, in *pb.MeRequest) (*pb.User, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if userCtx.UserID == 0 {
		return nil, status.Error(codes.Unauthenticated, grpcerrors.UnauthenticatedMessage)
	}

	return s.GetUser(ctx, &pb.GetUserRequest{
		UserId: userCtx.UserID,
		Fields: in.GetFields(),
	})
}

func (s *Server) GetUser(ctx context.Context, in *pb.GetUserRequest) (*pb.User, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if in.GetUserId() < 0 || (in.GetUserId() == 0 && strings.TrimSpace(in.GetIdentity()) == "") {
		return nil, status.Error(codes.InvalidArgument, "expected a positive user_id or identity")
	}

	dbUser, err := s.userRepository.User(ctx, &query.UserListOptions{
		ID:       in.GetUserId(),
		Identity: in.GetIdentity(),
	}, convertUserFields(in.GetFields(), userCtx.Roles, userCtx.UserID == 0), users.OrderByNone)
	if err != nil {
		if errors.Is(err, users.ErrUserNotFound) {
			return nil, status.Error(codes.NotFound, "User not found")
		}

		return nil, status.Error(codes.Internal, err.Error())
	}

	apiUser, err := s.userExtractor.Extract(
		ctx,
		dbUser,
		in.GetFields(),
		userCtx.UserID,
		userCtx.Roles,
	)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return apiUser, errutil.Wrap(err, "users.GetUser: Extract")
}

func (s *Server) DeleteUser(
	ctx context.Context,
	in *pb.DeleteUserRequest,
) (*emptypb.Empty, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if userCtx.UserID == 0 {
		return nil, status.Errorf(codes.Unauthenticated, grpcerrors.UnauthenticatedMessage)
	}

	if in.GetUserId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	}

	if userCtx.UserID == in.GetUserId() {
		if !recentLogin(userCtx.AuthTime, time.Now()) {
			return nil, status.Error(codes.FailedPrecondition, "recent sign-in required")
		}
	} else if !util.Contains(userCtx.Roles, users.RoleAdmin) {
		return nil, status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	if _, err = s.userRepository.DeleteUserBy(ctx, in.GetUserId(), userCtx.UserID); err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &emptypb.Empty{}, nil
}

func recentLogin(authTime int64, now time.Time) bool {
	const freshness = 5 * time.Minute

	return authTime > 0 && authTime <= now.Unix() && authTime >= now.Add(-freshness).Unix()
}

func (s *Server) DisableUserCommentsNotifications(
	ctx context.Context,
	in *pb.UserPreferencesRequest,
) (*emptypb.Empty, error) {
	return s.setPreference(ctx, in, s.userRepository.SetDisableUserCommentsNotifications, true)
}

func (s *Server) EnableUserCommentsNotifications(
	ctx context.Context,
	in *pb.UserPreferencesRequest,
) (*emptypb.Empty, error) {
	return s.setPreference(ctx, in, s.userRepository.SetDisableUserCommentsNotifications, false)
}

func (s *Server) GetUserPreferences(
	ctx context.Context,
	in *pb.UserPreferencesRequest,
) (*pb.UserPreferencesResponse, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if userCtx.UserID == 0 {
		return nil, status.Errorf(codes.Unauthenticated, grpcerrors.UnauthenticatedMessage)
	}

	if in.GetUserId() <= 0 || in.GetUserId() == userCtx.UserID {
		return nil, status.Errorf(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	}

	prefs, err := s.userRepository.UserPreferences(ctx, userCtx.UserID, in.GetUserId())
	if errors.Is(err, users.ErrUserNotFound) {
		return nil, status.Error(codes.NotFound, grpcerrors.NotFoundMessage)
	}

	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &pb.UserPreferencesResponse{
		DisableCommentsNotifications: prefs.DisableCommentsNotifications,
		Blacklist:                    prefs.Blacklist,
		BlockedByTarget:              prefs.BlockedByTarget,
	}, nil
}

func (s *Server) AddUserToBlacklist(
	ctx context.Context,
	in *pb.UserPreferencesRequest,
) (*emptypb.Empty, error) {
	return s.setPreference(ctx, in, s.userRepository.SetUserBlacklist, true)
}

func (s *Server) RemoveUserFromBlacklist(
	ctx context.Context,
	in *pb.UserPreferencesRequest,
) (*emptypb.Empty, error) {
	return s.setPreference(ctx, in, s.userRepository.SetUserBlacklist, false)
}

func (s *Server) GetBlacklistedUsers(
	ctx context.Context,
	_ *emptypb.Empty,
) (*pb.UsersResponse, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if userCtx.UserID == 0 {
		return nil, status.Errorf(codes.Unauthenticated, grpcerrors.UnauthenticatedMessage)
	}

	rows, _, err := s.userRepository.Users(ctx, &query.UserListOptions{
		BlacklistedBy: userCtx.UserID,
	}, users.UserFields{ProfileList: true}, users.OrderByDeletedName)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	result, err := s.userExtractor.ExtractRows(ctx, rows, nil, userCtx.UserID, userCtx.Roles)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &pb.UsersResponse{Items: result}, nil
}

func (s *Server) GetUsers(
	ctx context.Context,
	in *pb.UsersRequest,
) (*pb.UsersResponse, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	const maxUsers = 500
	if in.GetLimit() > maxUsers || len(in.GetId()) > maxUsers || in.GetPage() > math.MaxInt32 ||
		(in.GetSkipPaginator() && in.GetPage() > 1) {
		return nil, status.Error(codes.InvalidArgument, "invalid user pagination")
	}

	order := users.OrderByID
	if in.GetSearch() != "" {
		order = users.OrderByName
	}

	options := &query.UserListOptions{
		IsOnline: in.GetIsOnline(), Limit: in.GetLimit(), Page: in.GetPage(), Search: in.GetSearch(), IDs: in.GetId(),
	}
	if options.Limit == 0 && len(options.IDs) == 0 {
		options.Limit = util.DefaultItemCountPerPage
	}

	if in.GetSkipPaginator() {
		options.MaxRows = options.Limit
		options.Limit = 0
	}

	fields := convertUserFields(in.GetFields(), userCtx.Roles, userCtx.UserID == 0)
	fields.ProfileList = true

	rows, pages, err := s.userRepository.Users(ctx, options, fields, order)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	result, err := s.userExtractor.ExtractRows(ctx, rows, in.GetFields(), userCtx.UserID, userCtx.Roles)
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

	return &pb.UsersResponse{
		Items:     result,
		Paginator: paginator,
	}, nil
}

func (s *Server) GetAccounts(
	ctx context.Context,
	_ *emptypb.Empty,
) (*pb.AccountsResponse, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if userCtx.UserID == 0 {
		return nil, status.Errorf(codes.Unauthenticated, grpcerrors.UnauthenticatedMessage)
	}

	rows, email, err := s.userRepository.UserAccounts(ctx, userCtx.UserID)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	accounts := make([]*pb.AccountsAccount, 0, len(rows))

	for _, row := range rows {
		if row.ServiceID != users.KeycloakExternalAccountID {
			canRemove := users.CanRemoveAccount(email, rows, row)
			accounts = append(accounts, &pb.AccountsAccount{
				Icon: "fa fa-" + strings.ReplaceAll(
					row.ServiceID,
					"googleplus",
					"google-plus",
				),
				Id:        row.ID,
				Link:      row.Link,
				Name:      row.Name,
				CanRemove: canRemove,
			})
		}
	}

	return &pb.AccountsResponse{
		CanRemoveLast: len(rows) > len(accounts) || (email != nil && *email != ""),
		Items:         accounts,
	}, nil
}

func (s *Server) DeleteUserAccount(
	ctx context.Context,
	in *pb.DeleteUserAccountRequest,
) (*emptypb.Empty, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if userCtx.UserID == 0 {
		return nil, status.Errorf(codes.Unauthenticated, grpcerrors.UnauthenticatedMessage)
	}

	if in.GetId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	}

	err = s.userRepository.RemoveUserAccount(ctx, userCtx.UserID, in.GetId())
	switch {
	case errors.Is(err, users.ErrAccountRequired):
		return nil, status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	case errors.Is(err, sql.ErrNoRows), errors.Is(err, users.ErrUserNotFound):
		return nil, status.Error(codes.NotFound, grpcerrors.NotFoundMessage)
	case err != nil:
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &emptypb.Empty{}, nil
}

func (s *Server) DeleteUserPhoto(
	ctx context.Context,
	in *pb.DeleteUserPhotoRequest,
) (*emptypb.Empty, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if userCtx.UserID == 0 {
		return nil, status.Error(codes.Unauthenticated, grpcerrors.UnauthenticatedMessage)
	}

	if in.GetId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	}

	if in.GetId() != userCtx.UserID && !util.Contains(userCtx.Roles, users.RoleUsersModer) {
		return nil, status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	_, err = s.userRepository.DeletePhoto(ctx, in.GetId(), userCtx.UserID)
	if errors.Is(err, users.ErrUserNotFound) {
		return nil, status.Error(codes.NotFound, grpcerrors.NotFoundMessage)
	}

	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &emptypb.Empty{}, nil
}

func (s *Server) RecordConsent(
	ctx context.Context,
	in *pb.RecordConsentRequest,
) (*emptypb.Empty, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if userCtx.UserID == 0 {
		return nil, status.Errorf(codes.Unauthenticated, grpcerrors.UnauthenticatedMessage)
	}

	if in.GetPolicyVersion() != users.ConsentPolicyVersion {
		return nil, status.Error(codes.InvalidArgument, "unknown cookie policy version")
	}

	err = s.userRepository.RecordConsent(ctx, userCtx.UserID, in.GetAnalytics(), in.GetPolicyVersion())
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &emptypb.Empty{}, nil
}

func (s *Server) AcceptTerms(
	ctx context.Context,
	in *pb.AcceptTermsRequest,
) (*emptypb.Empty, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if userCtx.UserID == 0 {
		return nil, status.Errorf(codes.Unauthenticated, grpcerrors.UnauthenticatedMessage)
	}

	if in.GetVersion() != users.TermsVersion || in.GetUserId() != userCtx.UserID {
		return nil, status.Error(codes.FailedPrecondition, "account or terms changed, refresh the page")
	}

	err = s.userRepository.AcceptTerms(ctx, userCtx.UserID)
	if errors.Is(err, users.ErrUserNotFound) {
		return nil, status.Error(codes.NotFound, grpcerrors.NotFoundMessage)
	}

	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &emptypb.Empty{}, nil
}

func (s *Server) UpdateUser(
	ctx context.Context,
	in *pb.UpdateUserRequest,
) (*emptypb.Empty, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	values := in.GetUser()

	if values.GetId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	}

	if userCtx.UserID != values.GetId() {
		return nil, status.Errorf(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	maskPaths := in.GetUpdateMask().GetPaths()

	if maskPaths == nil {
		maskPaths = []string{}
	}

	InvalidParams, err := validateUser(values, s.languages, maskPaths)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	var contacts []schema.UserContactRow

	if util.Contains(maskPaths, "contacts") {
		var violations []*errdetails.BadRequest_FieldViolation

		contacts, violations = parseContacts(userCtx.UserID, values.GetContacts())
		InvalidParams = append(InvalidParams, violations...)
	}

	if len(InvalidParams) > 0 {
		return nil, grpcerrors.FieldViolations(InvalidParams)
	}

	set := schema.UsersRow{
		ContactsRevision: values.GetContactsRevision(),
		ID:               userCtx.UserID,
	}

	if in.ExpectedContactsRevision != nil {
		set.ContactsRevision = in.GetExpectedContactsRevision()
	}

	if util.Contains(maskPaths, languageField) {
		set.Language = values.GetLanguage()
	}

	if util.Contains(maskPaths, timezoneField) {
		set.Timezone = values.GetTimezone()
	}

	if util.Contains(maskPaths, "contacts_public") {
		set.ContactsPublic = values.GetContactsPublic()
	}

	err = s.userRepository.UpdateUser(ctx, set, maskPaths, contacts)
	if errors.Is(err, users.ErrContactsChanged) {
		return nil, status.Error(codes.Aborted, "Contacts changed. Reload the profile before saving.")
	}

	if errors.Is(err, users.ErrUserNotFound) {
		return nil, status.Error(codes.NotFound, grpcerrors.NotFoundMessage)
	}

	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &emptypb.Empty{}, nil
}

func (s *Server) setPreference(
	ctx context.Context,
	in *pb.UserPreferencesRequest,
	set func(context.Context, int64, int64, bool) error,
	value bool,
) (*emptypb.Empty, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if userCtx.UserID == 0 {
		return nil, status.Errorf(codes.Unauthenticated, grpcerrors.UnauthenticatedMessage)
	}

	if in.GetUserId() <= 0 || in.GetUserId() == userCtx.UserID {
		return nil, status.Errorf(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	}

	err = set(ctx, userCtx.UserID, in.GetUserId(), value)
	if errors.Is(err, users.ErrUserNotFound) {
		return nil, status.Error(codes.NotFound, grpcerrors.NotFoundMessage)
	}

	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &emptypb.Empty{}, nil
}
