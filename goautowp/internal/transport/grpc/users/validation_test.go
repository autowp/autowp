package users

import (
	"math"
	"testing"
	"time"

	"github.com/autowp/goautowp/api/pb"
	"github.com/autowp/goautowp/internal/auth"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestParseContacts(t *testing.T) {
	t.Parallel()

	const github = pb.UserContactPlatform_USER_CONTACT_PLATFORM_GITHUB

	rows, violations := parseContacts(42, []*pb.UserContact{{}, {Platform: github, Username: "  example  "}})
	require.Empty(t, violations)
	require.Equal(
		t,
		[]schema.UserContactRow{{UserID: 42, Platform: schema.UserContactPlatformGitHub, Username: "example"}},
		rows,
	)

	for _, platform := range []pb.UserContactPlatform{-1, 0, 17, github + 65536, math.MaxInt32} {
		rows, violations = parseContacts(42, []*pb.UserContact{{Platform: platform, Username: "example"}})
		require.Empty(t, rows)
		require.Len(t, violations, 1)
		require.Equal(t, "contacts[0]", violations[0].GetField())
	}
}

func TestRecentLogin(t *testing.T) {
	t.Parallel()

	now := time.Now()
	require.False(t, recentLogin(0, now))
	require.False(t, recentLogin(now.Add(time.Minute).Unix(), now))
	require.False(t, recentLogin(now.Add(-6*time.Minute).Unix(), now))
	require.True(t, recentLogin(now.Add(-time.Minute).Unix(), now))
}

func TestAccountDeletionRequiresRecentLogin(t *testing.T) {
	t.Parallel()

	server := &Server{auth: new(auth.Service)}

	for _, timestamp := range []int64{0, time.Now().Add(-time.Hour).Unix()} {
		ctx := auth.WithUser(t.Context(), auth.User{UserID: 1, AuthTime: timestamp})
		_, err := server.DeleteUser(ctx, &pb.DeleteUserRequest{UserId: 1})
		require.Equal(t, codes.FailedPrecondition, status.Code(err))
	}
}
