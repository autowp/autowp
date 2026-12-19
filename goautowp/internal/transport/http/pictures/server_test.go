package pictures

import (
	"math"
	"testing"

	"github.com/autowp/goautowp/api/pb"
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
