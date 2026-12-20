package pictures

import (
	"context"
	"math"
	"strings"
	"testing"

	"github.com/autowp/goautowp/api/pb"
	"github.com/autowp/goautowp/internal/comments"
	"github.com/stretchr/testify/require"
)

func TestPicturePostFormLicense(t *testing.T) {
	t.Parallel()

	for id := range pb.PictureLicense_name {
		form := PicturePostForm{LicenseID: id, SourceURL: "https://example.org/photo"}
		problems, err := form.Validate()
		require.NoError(t, err)
		require.Empty(t, problems)
	}

	for _, id := range []int32{-1, 10, 65537, math.MaxInt32} {
		form := PicturePostForm{LicenseID: id, SourceURL: "https://example.org/photo"}
		problems, err := form.Validate()
		require.NoError(t, err)
		require.Contains(t, problems, "license_id")
	}

	form := PicturePostForm{LicenseID: int32(pb.PictureLicense_PICTURE_LICENSE_CC0)}
	problems, err := form.Validate()
	require.NoError(t, err)
	require.Contains(t, problems, "source_url")
}

func TestPicturePostFormCommentLength(t *testing.T) {
	t.Parallel()

	form := PicturePostForm{Comment: " " + strings.Repeat("x", comments.MaxMessageLength) + " "}
	problems, err := form.Validate()
	require.NoError(t, err)
	require.Empty(t, problems)

	form.Comment += "x"
	problems, err = form.Validate()
	require.NoError(t, err)
	require.NotEmpty(t, problems["comment"]["commentInvalid"])
}

type failingUploadCaches struct {
	calls int
}

func (c *failingUploadCaches) Flush(context.Context) error {
	c.calls++

	return context.DeadlineExceeded
}

func (c *failingUploadCaches) FlushItemOfDayCacheByPictureID(context.Context, int64) error {
	c.calls++

	return context.DeadlineExceeded
}

func TestAfterUploadContinuesAfterDisconnectAndCacheFailures(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	caches := &failingUploadCaches{}
	notified := false
	server := Server{
		inboxBrandsCached: caches,
		itemOfDayCached:   caches,
		notifyInbox: func(ctx context.Context, id int64) error {
			require.NoError(t, ctx.Err())
			_, bounded := ctx.Deadline()
			require.True(t, bounded)
			require.EqualValues(t, 23, id)

			notified = true

			return context.DeadlineExceeded
		},
	}
	server.afterUpload(ctx, 23)
	require.Equal(t, 2, caches.calls)
	require.True(t, notified)
}
