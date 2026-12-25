package integration

import (
	"strconv"
	"strings"
	"testing"

	"github.com/Nerzal/gocloak/v14"
	"github.com/autowp/goautowp/api/pb"
	authn "github.com/autowp/goautowp/internal/auth"
	"github.com/autowp/goautowp/internal/image/storage"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/users"
	"github.com/doug-martin/goqu/v9"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
)

const TestImageFile = "Towers_Schiphol_small.jpg"

// registerRandomUser creates a fresh Keycloak user, logs it in through the backend once (so the
// local users row is provisioned) and returns its access token and local id.
func registerRandomUser(t *testing.T) (string, int64) {
	t.Helper()

	ctx := t.Context()
	cfg := cnt.Config()
	kc := cnt.Keycloak()

	clientToken, err := kc.LoginClient(
		ctx,
		cfg.Keycloak.ClientID,
		cfg.Keycloak.ClientSecret,
		cfg.Keycloak.Realm,
	)
	require.NoError(t, err)

	random := newFixtureRand()
	email := "test" + strconv.Itoa(random.Int()) + "@example.com"
	name := "ivan"
	password := "password"

	_, err = kc.CreateUser(ctx, clientToken.AccessToken, cfg.Keycloak.Realm, gocloak.User{
		Enabled:       new(true),
		EmailVerified: new(true),
		Username:      &email,
		FirstName:     &name,
		LastName:      &name,
		Email:         &email,
		Credentials: []gocloak.CredentialRepresentation{{
			Type:  new("password"),
			Value: &password,
		}},
	})
	require.NoError(t, err)

	token, err := kc.Login(ctx, keycloakClientID, "", cfg.Keycloak.Realm, email, password)
	require.NoError(t, err)
	require.NotNil(t, token)

	me, err := pb.NewUsersClient(conn).Me(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token.AccessToken),
		&pb.MeRequest{},
	)
	require.NoError(t, err)

	return token.AccessToken, me.GetId()
}

func TestUserPreferencesTarget(t *testing.T) {
	t.Parallel()

	client := pb.NewUsersClient(conn)
	token, _ := registerRandomUser(t)
	ctx := metadata.AppendToOutgoingContext(t.Context(), authn.AuthorizationHeader, bearerPrefix+token)

	for _, tc := range []struct {
		id   int64
		want codes.Code
	}{{0, codes.InvalidArgument}, {-1, codes.InvalidArgument}, {2147483647, codes.NotFound}} {
		req := &pb.UserPreferencesRequest{UserId: tc.id}
		_, err := client.GetUserPreferences(ctx, req)
		require.Equal(t, tc.want, status.Code(err))
		_, err = client.DisableUserCommentsNotifications(ctx, req)
		require.Equal(t, tc.want, status.Code(err))
		_, err = client.EnableUserCommentsNotifications(ctx, req)
		require.Equal(t, tc.want, status.Code(err))
		_, err = client.AddUserToBlacklist(ctx, req)
		require.Equal(t, tc.want, status.Code(err))
		_, err = client.RemoveUserFromBlacklist(ctx, req)
		require.Equal(t, tc.want, status.Code(err))
	}
}

func TestUserBlacklist(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	usersClient := pb.NewUsersClient(conn)
	messagingClient := pb.NewMessagingClient(conn)

	cfg := cnt.Config()
	kc := cnt.Keycloak()

	tokenA, _ := registerRandomUser(t)
	tokenB, userBID := registerRandomUser(t)

	ctxA := metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+tokenA)
	ctxB := metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+tokenB)

	meA, err := usersClient.Me(ctxA, &pb.MeRequest{})
	require.NoError(t, err)

	userAID := meA.GetId()

	prefs, err := usersClient.GetUserPreferences(ctxA, &pb.UserPreferencesRequest{UserId: userBID})
	require.NoError(t, err)
	require.False(t, prefs.GetBlacklist())
	require.False(t, prefs.GetBlockedByTarget())
	require.False(t, prefs.GetDisableCommentsNotifications())

	// A blacklists B
	_, err = usersClient.AddUserToBlacklist(ctxA, &pb.UserPreferencesRequest{UserId: userBID})
	require.NoError(t, err)

	prefsA, err := usersClient.GetUserPreferences(ctxA, &pb.UserPreferencesRequest{UserId: userBID})
	require.NoError(t, err)
	require.True(t, prefsA.GetBlacklist())
	require.False(t, prefsA.GetBlockedByTarget())

	// B sees it is blocked by A
	prefsB, err := usersClient.GetUserPreferences(ctxB, &pb.UserPreferencesRequest{UserId: userAID})
	require.NoError(t, err)
	require.False(t, prefsB.GetBlacklist())
	require.True(t, prefsB.GetBlockedByTarget())

	// B appears on A's blacklist
	list, err := usersClient.GetBlacklistedUsers(ctxA, &emptypb.Empty{})
	require.NoError(t, err)
	require.Contains(t, blacklistedIDs(list), userBID)

	// B cannot message A
	_, err = messagingClient.CreateMessage(ctxB, &pb.CreateMessageRequest{Message: &pb.Message{
		ToUserId: userAID,
		Text:     "hi",
	}})
	require.Equal(t, codes.PermissionDenied, status.Code(err))

	// the dialog view tells B that sending is blocked
	dialog, err := messagingClient.GetMessages(ctxB, &pb.MessagingGetMessagesRequest{
		UserId: userAID,
		Folder: "dialog",
		Page:   1,
	})
	require.NoError(t, err)
	require.True(t, dialog.GetSendingBlocked())

	// an administrator bypasses the block
	adminToken, err := kc.Login(
		ctx, keycloakClientID, "", cfg.Keycloak.Realm, adminUsername, adminPassword,
	)
	require.NoError(t, err)
	admin, err := usersClient.Me(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken.AccessToken),
		&pb.MeRequest{},
	)
	require.NoError(t, err)
	_, err = usersClient.AddUserToBlacklist(ctxB, &pb.UserPreferencesRequest{UserId: admin.GetId()})
	require.NoError(t, err)

	_, err = messagingClient.CreateMessage(
		metadata.AppendToOutgoingContext(
			ctx, authn.AuthorizationHeader, bearerPrefix+adminToken.AccessToken,
		),
		&pb.CreateMessageRequest{Message: &pb.Message{ToUserId: userBID, Text: "from admin"}},
	)
	require.NoError(t, err)

	// A removes B from the blacklist; B can message A again
	_, err = usersClient.RemoveUserFromBlacklist(ctxA, &pb.UserPreferencesRequest{UserId: userBID})
	require.NoError(t, err)

	_, err = messagingClient.CreateMessage(ctxB, &pb.CreateMessageRequest{Message: &pb.Message{
		ToUserId: userAID,
		Text:     "hi again",
	}})
	require.NoError(t, err)

	list, err = usersClient.GetBlacklistedUsers(ctxA, &emptypb.Empty{})
	require.NoError(t, err)
	require.NotContains(t, blacklistedIDs(list), userBID)
}

func blacklistedIDs(res *pb.UsersResponse) []int64 {
	ids := make([]int64, 0, len(res.GetItems()))
	for _, u := range res.GetItems() {
		ids = append(ids, u.GetId())
	}

	return ids
}

func TestCreateUpdateDeleteUser(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	client := pb.NewUsersClient(conn)

	random := newFixtureRand()

	userEmail := "test" + strconv.Itoa(random.Int()) + "@example.com"

	name := "ivan"
	lastName := "ivanov"
	password := "password"

	cfg := cnt.Config()
	kc := cnt.Keycloak()

	clientToken, err := kc.LoginClient(
		ctx,
		cfg.Keycloak.ClientID,
		cfg.Keycloak.ClientSecret,
		cfg.Keycloak.Realm,
	)
	require.NoError(t, err)

	_, err = kc.CreateUser(ctx, clientToken.AccessToken, cfg.Keycloak.Realm, gocloak.User{
		Enabled:       new(true),
		EmailVerified: new(true),
		Username:      &userEmail,
		FirstName:     &name,
		LastName:      &lastName,
		Email:         &userEmail,
		Credentials: []gocloak.CredentialRepresentation{{
			Type:  new("password"),
			Value: &password,
		}},
	})
	require.NoError(t, err)

	token, err := kc.Login(ctx, keycloakClientID, "", cfg.Keycloak.Realm, userEmail, password)
	require.NoError(t, err)
	require.NotNil(t, token)

	me, err := client.Me(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token.AccessToken),
		&pb.MeRequest{},
	)
	require.NoError(t, err)
	require.NotNil(t, me)

	db, err := cnt.GoquDB(t.Context())
	require.NoError(t, err)

	// set avatar
	imageStorage, err := cnt.ImageStorage(t.Context())
	require.NoError(t, err)

	imageID, err := imageStorage.AddImageFromFilepath(
		ctx,
		"../../internal/image/storage/_files",
		TestImageFile,
		"user",
		storage.GenerateOptions{},
	)
	require.NoError(t, err)

	_, err = db.Update(schema.UserTable).
		Set(goqu.Record{"img": imageID}).
		Where(schema.UserTableIDCol.Eq(me.GetId())).
		Executor().ExecContext(ctx)
	require.NoError(t, err)

	user, err := client.GetUser(ctx, &pb.GetUserRequest{UserId: me.GetId()})
	require.NoError(t, err)
	require.NotEmpty(t, user)
	// require.NotEmpty(t, user.Gravatar)
	require.NotEmpty(t, user.GetAvatar().GetSrc())
	require.Equal(t, name+" "+lastName, user.GetName())

	adminToken, err := kc.Login(
		ctx,
		keycloakClientID,
		"",
		cfg.Keycloak.Realm,
		adminUsername,
		adminPassword,
	)
	require.NoError(t, err)
	require.NotNil(t, adminToken)

	self := metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token.AccessToken)
	_, err = client.DeleteUserPhoto(self, &pb.DeleteUserPhotoRequest{Id: me.GetId()})
	require.NoError(t, err)
	updated, err := client.Me(self, &pb.MeRequest{Fields: &pb.UserFields{Img: true}})
	require.NoError(t, err)
	require.Nil(t, updated.GetImg())
	fresh := browserLogin(t, userEmail, password)
	confirmed := metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+fresh)
	_, err = client.DeleteUser(confirmed, &pb.DeleteUserRequest{UserId: me.GetId()})
	require.NoError(t, err)

	_, err = pb.NewMessagingClient(conn).CreateMessage(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken.AccessToken),
		&pb.CreateMessageRequest{Message: &pb.Message{ToUserId: me.GetId(), Text: "after deletion"}},
	)
	require.Equal(t, codes.NotFound, status.Code(err))

	// A token issued before deletion must not recreate the local profile.
	_, err = client.Me(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token.AccessToken),
		&pb.MeRequest{},
	)
	require.Equal(t, codes.Unauthenticated, status.Code(err))
}

func TestSetDisabledUserCommentsNotifications(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	cfg := cnt.Config()

	kc := cnt.Keycloak()
	client := pb.NewUsersClient(conn)

	// admin
	adminToken, err := kc.Login(
		ctx,
		keycloakClientID,
		"",
		cfg.Keycloak.Realm,
		adminUsername,
		adminPassword,
	)
	require.NoError(t, err)
	require.NotNil(t, adminToken)

	testerToken, _ := registerRandomUser(t)

	// tester (me)
	tester, err := client.Me(
		metadata.AppendToOutgoingContext(
			ctx,
			authn.AuthorizationHeader,
			bearerPrefix+testerToken,
		),
		&pb.MeRequest{},
	)
	require.NoError(t, err)

	// disable
	_, err = client.DisableUserCommentsNotifications(
		metadata.AppendToOutgoingContext(
			ctx,
			authn.AuthorizationHeader,
			bearerPrefix+adminToken.AccessToken,
		),
		&pb.UserPreferencesRequest{UserId: tester.GetId()},
	)
	require.NoError(t, err)

	res1, err := client.GetUserPreferences(
		metadata.AppendToOutgoingContext(
			ctx,
			authn.AuthorizationHeader,
			bearerPrefix+adminToken.AccessToken,
		),
		&pb.UserPreferencesRequest{UserId: tester.GetId()},
	)
	require.NoError(t, err)
	require.True(t, res1.GetDisableCommentsNotifications())

	// enable
	_, err = client.EnableUserCommentsNotifications(
		metadata.AppendToOutgoingContext(
			ctx,
			authn.AuthorizationHeader,
			bearerPrefix+adminToken.AccessToken,
		),
		&pb.UserPreferencesRequest{UserId: tester.GetId()},
	)
	require.NoError(t, err)

	res2, err := client.GetUserPreferences(
		metadata.AppendToOutgoingContext(
			ctx,
			authn.AuthorizationHeader,
			bearerPrefix+adminToken.AccessToken,
		),
		&pb.UserPreferencesRequest{UserId: tester.GetId()},
	)
	require.NoError(t, err)
	require.False(t, res2.GetDisableCommentsNotifications())
}

func TestGetOnlineUsers(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	cfg := cnt.Config()

	kc := cnt.Keycloak()
	client := pb.NewUsersClient(conn)

	// tester
	testerToken, err := kc.Login(
		ctx,
		keycloakClientID,
		"",
		cfg.Keycloak.Realm,
		testUsername,
		testPassword,
	)
	require.NoError(t, err)
	require.NotNil(t, testerToken)

	// touch last_online for tester
	_, err = client.Me(
		metadata.AppendToOutgoingContext(
			ctx,
			authn.AuthorizationHeader,
			bearerPrefix+testerToken.AccessToken,
		),
		&pb.MeRequest{},
	)
	require.NoError(t, err)

	res, err := client.GetUsers(ctx, &pb.UsersRequest{IsOnline: true, Fields: &pb.UserFields{
		Email:                 true,
		Timezone:              true,
		Language:              true,
		VotesPerDay:           true,
		VotesLeft:             true,
		Img:                   true,
		GravatarLarge:         true,
		Photo:                 true,
		RegDate:               true,
		PicturesAdded:         true,
		PicturesAcceptedCount: true,
		LastIp:                true,
		LastOnline:            true,
		Login:                 true,
	}})
	require.NoError(t, err)
	require.NotEmpty(t, res.GetItems())
}

func TestGetUserRequiresSelector(t *testing.T) {
	t.Parallel()

	client := pb.NewUsersClient(conn)
	for _, req := range []*pb.GetUserRequest{{}, {UserId: -1}, {Identity: " "}} {
		_, err := client.GetUser(t.Context(), req)
		require.Equal(t, codes.InvalidArgument, status.Code(err))
	}

	_, err := client.Me(t.Context(), &pb.MeRequest{})
	require.Equal(t, codes.Unauthenticated, status.Code(err))
}

func TestGetUsersPagination(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	client := pb.NewUsersClient(conn)

	res, err := client.GetUsers(ctx, &pb.UsersRequest{Page: 1, Limit: 10})
	require.NoError(t, err)
	require.NotNil(t, res.GetPaginator())
	require.GreaterOrEqual(t, len(res.GetItems()), 2)

	for i := 1; i < len(res.GetItems()); i++ {
		require.Less(t, res.GetItems()[i-1].GetId(), res.GetItems()[i].GetId())
	}

	page, err := client.GetUsers(ctx, &pb.UsersRequest{Limit: 1, Page: 2})
	require.NoError(t, err)
	require.Len(t, page.GetItems(), 1)
	require.Equal(t, res.GetItems()[1].GetId(), page.GetItems()[0].GetId())

	defaults, err := client.GetUsers(ctx, &pb.UsersRequest{})
	require.NoError(t, err)
	require.LessOrEqual(t, len(defaults.GetItems()), 10)

	for _, request := range []*pb.UsersRequest{{Limit: 501}, {Id: make([]int64, 501)}, {Page: 2, SkipPaginator: true}} {
		_, err = client.GetUsers(ctx, request)
		require.Equal(t, codes.InvalidArgument, status.Code(err))
	}
}

func TestGetUsersSearch(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	cfg := cnt.Config()

	kc := cnt.Keycloak()
	client := pb.NewUsersClient(conn)

	// tester
	testerToken, err := kc.Login(
		ctx,
		keycloakClientID,
		"",
		cfg.Keycloak.Realm,
		testUsername,
		testPassword,
	)
	require.NoError(t, err)
	require.NotNil(t, testerToken)

	// touch last_online for tester
	me, err := client.Me(
		metadata.AppendToOutgoingContext(
			ctx,
			authn.AuthorizationHeader,
			bearerPrefix+testerToken.AccessToken,
		),
		&pb.MeRequest{},
	)
	require.NoError(t, err)

	for _, literal := range []string{"%", "_", "!"} {
		matches, lookupErr := client.GetUsers(
			ctx,
			&pb.UsersRequest{Search: literal, Id: []int64{me.GetId()}, Limit: 10, SkipPaginator: true},
		)
		require.NoError(t, lookupErr)
		require.Nil(t, matches.GetPaginator())
		require.Empty(t, matches.GetItems())
	}

	res, err := client.GetUsers(ctx, &pb.UsersRequest{Search: strings.ToLower(me.GetName())})
	require.NoError(t, err)
	require.NotEmpty(t, res.GetItems())
	require.NotEmpty(t, res.GetItems()[0])

	res, err = client.GetUsers(ctx, &pb.UsersRequest{Search: strings.ToUpper(me.GetName())})
	require.NoError(t, err)
	require.NotEmpty(t, res.GetItems())
	require.NotEmpty(t, res.GetItems()[0])
}

func TestUpdateUser(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	client := pb.NewUsersClient(conn)

	testerToken, _ := registerRandomUser(t)

	ctx = metadata.AppendToOutgoingContext(
		ctx,
		authn.AuthorizationHeader,
		bearerPrefix+testerToken,
	)

	me, err := client.Me(
		ctx,
		&pb.MeRequest{},
	)
	require.NoError(t, err)

	_, err = client.UpdateUser(
		ctx,
		&pb.UpdateUserRequest{
			User: &pb.User{
				Id:       me.GetId(),
				Timezone: "Europe/Dublin",
				Language: schema.RussianLanguageCode,
			},
			UpdateMask: &fieldmaskpb.FieldMask{
				Paths: []string{"language", "timezone"},
			},
		},
	)
	require.NoError(t, err)

	res, err := client.GetUser(
		ctx,
		&pb.GetUserRequest{UserId: me.GetId(), Fields: &pb.UserFields{Timezone: true, Language: true}},
	)
	require.NoError(t, err)
	require.Equal(t, "Europe/Dublin", res.GetTimezone())
	require.Equal(t, schema.RussianLanguageCode, res.GetLanguage())
}

func TestAccountMutationTargets(t *testing.T) {
	t.Parallel()

	client := pb.NewUsersClient(conn)
	token, id := registerRandomUser(t)

	ctx := metadata.AppendToOutgoingContext(t.Context(), authn.AuthorizationHeader, bearerPrefix+token)
	for _, invalid := range []int64{0, -1} {
		_, err := client.DeleteUser(ctx, &pb.DeleteUserRequest{UserId: invalid})
		require.Equal(t, codes.InvalidArgument, status.Code(err))
		_, err = client.DeleteUserPhoto(ctx, &pb.DeleteUserPhotoRequest{Id: invalid})
		require.Equal(t, codes.InvalidArgument, status.Code(err))
		_, err = client.DeleteUserAccount(ctx, &pb.DeleteUserAccountRequest{Id: invalid})
		require.Equal(t, codes.InvalidArgument, status.Code(err))
	}

	_, err := client.DeleteUserPhoto(ctx, &pb.DeleteUserPhotoRequest{Id: id + 1})
	require.Equal(t, codes.PermissionDenied, status.Code(err))
	_, err = client.DeleteUser(ctx, &pb.DeleteUserRequest{UserId: id + 1})
	require.Equal(t, codes.PermissionDenied, status.Code(err))

	cfg := cnt.Config()
	admin, err := cnt.Keycloak().
		Login(t.Context(), keycloakClientID, "", cfg.Keycloak.Realm, adminUsername, adminPassword)
	require.NoError(t, err)
	adminCtx := metadata.AppendToOutgoingContext(t.Context(), authn.AuthorizationHeader, bearerPrefix+admin.AccessToken)
	_, err = client.DeleteUser(adminCtx, &pb.DeleteUserRequest{UserId: id})
	require.NoError(t, err)
}

func TestTermsAndConsentVersions(t *testing.T) {
	t.Parallel()
	token, id := registerRandomUser(t)
	ctx := metadata.AppendToOutgoingContext(t.Context(), authn.AuthorizationHeader, bearerPrefix+token)

	client := pb.NewUsersClient(conn)
	for _, req := range []*pb.AcceptTermsRequest{
		{UserId: id}, {UserId: id, Version: users.TermsVersion + 1}, {UserId: id + 1, Version: users.TermsVersion},
	} {
		_, err := client.AcceptTerms(ctx, req)
		require.Equal(t, codes.FailedPrecondition, status.Code(err))
	}

	me, err := client.Me(ctx, &pb.MeRequest{})
	require.NoError(t, err)
	require.True(t, me.GetTermsAcceptanceRequired())

	_, err = client.AcceptTerms(ctx, &pb.AcceptTermsRequest{UserId: id, Version: users.TermsVersion})
	require.NoError(t, err)
	me, err = client.Me(ctx, &pb.MeRequest{})
	require.NoError(t, err)
	require.False(t, me.GetTermsAcceptanceRequired())

	for _, version := range []int32{-1, 0, users.ConsentPolicyVersion + 1} {
		_, err = client.RecordConsent(ctx, &pb.RecordConsentRequest{PolicyVersion: version})
		require.Equal(t, codes.InvalidArgument, status.Code(err))
	}

	_, err = client.RecordConsent(ctx, &pb.RecordConsentRequest{PolicyVersion: users.ConsentPolicyVersion})
	require.NoError(t, err)
}

func TestProfileContactRevision(t *testing.T) {
	t.Parallel()

	client := pb.NewUsersClient(conn)
	token, id := registerRandomUser(t)
	ctx := metadata.AppendToOutgoingContext(t.Context(), authn.AuthorizationHeader, bearerPrefix+token)
	fields := &pb.UserFields{Contacts: true}
	me := &pb.MeRequest{Fields: fields}
	before, err := client.Me(ctx, me)
	require.NoError(t, err)

	values := &pb.User{Id: id, ContactsRevision: before.GetContactsRevision(), Contacts: []*pb.UserContact{
		{Platform: pb.UserContactPlatform_USER_CONTACT_PLATFORM_YOUTUBE, Username: "user/Example"},
	}}
	req := &pb.UpdateUserRequest{User: values, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"contacts"}}}
	_, err = client.UpdateUser(ctx, req)
	require.NoError(t, err)
	current, err := client.Me(ctx, me)
	require.NoError(t, err)
	require.Len(t, current.GetContacts(), 1)
	require.Equal(t, "user/Example", current.GetContacts()[0].GetUsername())
	require.Equal(t, before.GetContactsRevision()+1, current.GetContactsRevision())

	req.UpdateMask.Paths = []string{"contacts_public"}
	values.ContactsPublic = true
	_, err = client.UpdateUser(ctx, req)
	require.Equal(t, codes.Aborted, status.Code(err))

	public := &pb.GetUserRequest{UserId: id, Fields: fields}
	guest, err := client.GetUser(t.Context(), public)
	require.NoError(t, err)
	require.Empty(t, guest.GetContacts())

	values.ContactsRevision = current.GetContactsRevision()
	_, err = client.UpdateUser(ctx, req)
	require.NoError(t, err)
	guest, err = client.GetUser(t.Context(), public)
	require.NoError(t, err)
	require.Len(t, guest.GetContacts(), 1)
	require.Zero(t, guest.GetContactsRevision())
}
