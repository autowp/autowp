package storage

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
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

func TestStorageKeyExists(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/images/missing":
			writer.WriteHeader(http.StatusNotFound)
		case "/images/private":
			writer.WriteHeader(http.StatusForbidden)
		case "/images/present":
			writer.WriteHeader(http.StatusOK)
		default:
			writer.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer server.Close()

	store := &Storage{s3ClientValue: s3.New(s3.Options{
		BaseEndpoint:     aws.String(server.URL),
		Region:           "us-east-1",
		Credentials:      aws.AnonymousCredentials{},
		UsePathStyle:     true,
		RetryMaxAttempts: 1,
	})}
	dir := &Dir{bucket: "images"}
	exists, err := store.keyExists(t.Context(), dir, "present")
	require.NoError(t, err)
	require.True(t, exists)
	exists, err = store.keyExists(t.Context(), dir, "missing")
	require.NoError(t, err)
	require.False(t, exists)

	for _, key := range []string{"private", "unavailable"} {
		_, err = store.keyExists(t.Context(), dir, key)
		require.Error(t, err)
		require.ErrorContains(t, err, "images/"+key)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err = store.keyExists(ctx, dir, "present")
	require.ErrorIs(t, err, context.Canceled)

	server.Close()

	_, err = store.keyExists(t.Context(), dir, "present")
	require.Error(t, err)
}
