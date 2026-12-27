package storage

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/autowp/goautowp/internal/config"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFormatStorageClass(t *testing.T) {
	t.Parallel()

	var copies atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch {
		case request.URL.Query().Get("list-type") == "2":
			assert.Equal(t, "format/", request.URL.Query().Get("prefix"))
			assert.Equal(t, "format/0", request.URL.Query().Get("start-after"))
			assert.Equal(t, "2", request.URL.Query().Get("max-keys"))

			_, _ = io.WriteString(
				writer,
				`<ListBucketResult>
  <Contents>
    <Key>format/a +.jpg</Key><ETag>"abc"</ETag><StorageClass>STANDARD</StorageClass>
  </Contents>
  <Contents>
    <Key>format/b</Key><StorageClass>STANDARD_IA</StorageClass>
  </Contents>
  <IsTruncated>true</IsTruncated>
</ListBucketResult>`,
			)
		case request.URL.Query().Has("acl"):
			_, _ = io.WriteString(
				writer,
				`<AccessControlPolicy xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance">
  <AccessControlList>
    <Grant>
      <Grantee xsi:type="CanonicalUser"><ID>owner</ID></Grantee>
      <Permission>FULL_CONTROL</Permission>
    </Grant>
    <Grant>
      <Grantee xsi:type="Group"><URI>http://acs.amazonaws.com/groups/global/AllUsers</URI></Grantee>
      <Permission>READ</Permission>
    </Grant>
  </AccessControlList>
</AccessControlPolicy>`,
			)
		case request.Header.Get("X-Amz-Copy-Source") != "":
			copies.Add(1)
			assert.Equal(t, "format/format/a%20%2B.jpg", request.Header.Get("X-Amz-Copy-Source"))
			assert.Equal(t, `"abc"`, request.Header.Get("X-Amz-Copy-Source-If-Match"))
			assert.Equal(t, "STANDARD_IA", request.Header.Get("X-Amz-Storage-Class"))
			assert.Equal(t, `id="owner"`, request.Header.Get("X-Amz-Grant-Full-Control"))
			assert.Equal(
				t,
				`uri="http://acs.amazonaws.com/groups/global/AllUsers"`,
				request.Header.Get("X-Amz-Grant-Read"),
			)

			_, _ = io.WriteString(writer, `<CopyObjectResult><ETag>"abc"</ETag></CopyObjectResult>`)
		case request.Method == http.MethodPut:
			expected := ""
			if request.URL.Path == "/format/new.jpg" {
				expected = "STANDARD_IA"
			}

			assert.Equal(t, expected, request.Header.Get("X-Amz-Storage-Class"))
		default:
			t.Errorf("unexpected request %s %s", request.Method, request.URL)
		}
	}))
	defer server.Close()

	cfg := config.LoadConfig("../../..").ImageStorage
	cfg.S3.Endpoint = server.URL
	cfg.S3.UsePathStyleEndpoint = true
	dir := cfg.Dirs["format"]
	dir.StorageClass = string(types.StorageClassStandardIa)
	cfg.Dirs["format"] = dir
	store, err := NewStorage(nil, cfg)
	require.NoError(t, err)

	for _, name := range []string{"format", "picture"} {
		err := store.putUpload(
			t.Context(),
			store.dir(name),
			imageUpload{body: strings.NewReader("x"), contentType: "image/jpeg"},
			"new.jpg",
			1,
		)
		require.NoError(t, err)
	}

	var out bytes.Buffer

	opts := FormatMigrationOptions{Prefix: "format/", After: "format/0", Limit: 2, DryRun: true}
	require.NoError(t, store.MigrateFormatStorageClass(t.Context(), opts, &out))
	require.Zero(t, copies.Load())

	opts.DryRun = false
	require.NoError(t, store.MigrateFormatStorageClass(t.Context(), opts, &out))
	require.EqualValues(t, 1, copies.Load())
	require.Contains(t, out.String(), `scanned=2 candidates=1 dry_run=false after="format/b"`)
}

func TestFormatMigrationParallelFailureKeepsCheckpoint(t *testing.T) {
	t.Parallel()

	var arrivals atomic.Int32

	bothStarted := make(chan struct{})

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Query().Get("list-type") == "2" {
			_, _ = io.WriteString(writer, `<ListBucketResult>
				<Contents><Key>b</Key><ETag>"b"</ETag></Contents>
				<Contents><Key>c</Key><ETag>"c"</ETag></Contents>
			</ListBucketResult>`)

			return
		}

		if arrivals.Add(1) == 2 {
			close(bothStarted)
		}

		select {
		case <-bothStarted:
			http.Error(writer, "access denied", http.StatusForbidden)
		case <-request.Context().Done():
		}
	}))
	defer server.Close()

	cfg := config.LoadConfig("../../..").ImageStorage
	cfg.S3.Endpoint = server.URL
	cfg.S3.UsePathStyleEndpoint = true
	dir := cfg.Dirs["format"]
	dir.StorageClass = string(types.StorageClassStandardIa)
	cfg.Dirs["format"] = dir
	store, err := NewStorage(nil, cfg)
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	var out bytes.Buffer

	err = store.MigrateFormatStorageClass(ctx, FormatMigrationOptions{After: "a", Workers: 2}, &out)
	require.ErrorContains(t, err, `resume after "a"`)
	require.EqualValues(t, 2, arrivals.Load())
	require.Contains(t, out.String(), "starting bucket=")
	require.NotContains(t, out.String(), "after=")
}

func TestFormatMigrationProgressBeforeCheckpoint(t *testing.T) {
	t.Parallel()

	var progress formatMigrationProgress

	progress.scanned.Store(1000)
	progress.copied.Store(5)
	progress.bytes.Store(2 * bytesPerMiB)

	reader, writer := io.Pipe()
	defer func() { _ = reader.Close() }()

	checkpoints := make(chan string)

	done := make(chan error, 1)
	go func() {
		done <- progress.report(t.Context(), writer, checkpoints, time.Millisecond)
	}()

	line, err := bufio.NewReader(reader).ReadString('\n')
	require.NoError(t, err)
	require.Contains(t, line, "scanned=1000 copied=5 copied_MiB=2.00 objects/s=")
	require.NotContains(t, line, "after=")

	close(checkpoints)
	// Release a second tick if it reached the pipe before the checkpoint channel closed.
	go func() { _, _ = io.Copy(io.Discard, reader) }()

	require.NoError(t, <-done)
	require.NoError(t, writer.Close())
}
