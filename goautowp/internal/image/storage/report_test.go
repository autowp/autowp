package storage

import (
	"io"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/stretchr/testify/require"
)

func TestReportWriterFailure(t *testing.T) {
	t.Parallel()

	dir := &Dir{bucket: "images"}
	store := &Storage{dirs: map[string]*Dir{"test": dir}}
	reader, out := io.Pipe()
	require.NoError(t, reader.Close())
	require.ErrorIs(t, store.ListBrokenImages(t.Context(), "test", "", out), io.ErrClosedPipe)

	key, size := "sample", int64(10)
	obj := types.Object{Key: &key, Size: &size}
	err := store.reportUnlinked(t.Context(), "test", dir, obj, nil, true, out)
	require.ErrorIs(t, err, io.ErrClosedPipe)
}
