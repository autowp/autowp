package users

import (
	"math"
	"testing"

	"github.com/autowp/goautowp/api/pb"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/stretchr/testify/require"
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
