package pictures

import (
	"context"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/autowp/goautowp/api/pb"
	"github.com/autowp/goautowp/internal/comments"
	"github.com/stretchr/testify/require"
)

func TestPicturePostFormLicense(t *testing.T) {
	t.Parallel()

	for id := range pb.PictureLicense_name {
		form := PicturePostForm{ItemID: 1, LicenseID: id, SourceURL: "https://example.org/photo"}
		problems, err := form.Validate()
		require.NoError(t, err)
		require.Empty(t, problems)
	}

	for _, id := range []int32{-1, 10, 65537, math.MaxInt32} {
		form := PicturePostForm{ItemID: 1, LicenseID: id, SourceURL: "https://example.org/photo"}
		problems, err := form.Validate()
		require.NoError(t, err)
		require.Contains(t, problems, "license_id")
	}

	form := PicturePostForm{ItemID: 1, LicenseID: int32(pb.PictureLicense_PICTURE_LICENSE_CC0)}
	problems, err := form.Validate()
	require.NoError(t, err)
	require.Contains(t, problems, "source_url")
}

func TestPicturePostFormCommentLength(t *testing.T) {
	t.Parallel()

	form := PicturePostForm{ItemID: 1, Comment: " " + strings.Repeat("x", comments.MaxMessageLength) + " "}
	problems, err := form.Validate()
	require.NoError(t, err)
	require.Empty(t, problems)

	form.Comment += "x"
	problems, err = form.Validate()
	require.NoError(t, err)
	require.NotEmpty(t, problems["comment"]["commentInvalid"])
}

func TestUploadTarget(t *testing.T) {
	t.Parallel()

	for _, form := range []PicturePostForm{
		{},
		{ItemID: -1},
		{ReplacePictureID: -1},
		{ItemID: 1, ReplacePictureID: 2},
		{ItemID: 1, PerspectiveID: -1},
		{ItemID: 1, AuthorID: -1},
		{ReplacePictureID: 2, PerspectiveID: 1},
	} {
		problems, err := form.Validate()
		require.NoError(t, err)
		require.NotEmpty(t, problems)
	}

	for _, form := range []PicturePostForm{{ItemID: 1, PerspectiveID: 2}, {ReplacePictureID: 2}} {
		problems, err := form.Validate()
		require.NoError(t, err)
		require.Empty(t, problems)
	}
}

type failingUploadCaches struct {
	brands, picture chan context.Context
	release         chan struct{}
}

func (c *failingUploadCaches) Flush(ctx context.Context) error {
	c.brands <- ctx

	<-c.release

	return context.DeadlineExceeded
}

func (c *failingUploadCaches) FlushItemOfDayCacheByPictureID(ctx context.Context, _ int64) error {
	c.picture <- ctx

	<-c.release

	return context.DeadlineExceeded
}

func TestAfterUploadContinuesAfterDisconnectAndCacheFailures(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	caches := &failingUploadCaches{
		brands: make(chan context.Context, 1), picture: make(chan context.Context, 1), release: make(chan struct{}),
	}
	defer close(caches.release)

	server := Server{
		inboxBrandsCached: caches,
		itemOfDayCached:   caches,
	}
	returned := make(chan struct{})

	go func() {
		server.afterUpload(ctx, 23)
		close(returned)
	}()

	select {
	case <-returned:
	case <-time.After(time.Second * 5):
		t.Fatal("upload waited for cache invalidation")
	}

	for _, started := range []chan context.Context{caches.brands, caches.picture} {
		select {
		case followup := <-started:
			require.NoError(t, followup.Err())
			_, ok := followup.Deadline()
			require.True(t, ok)
		case <-time.After(time.Second * 5):
			t.Fatal("cache invalidation did not start")
		}
	}
}
