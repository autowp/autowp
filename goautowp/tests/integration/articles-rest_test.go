package integration

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/autowp/goautowp/api/pb"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

func TestArticlesJSON(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	router, err := cnt.PublicRouter(ctx)
	require.NoError(t, err)

	client := pb.NewArticlesClient(conn)
	list, err := client.GetList(ctx, &pb.ArticlesRequest{Page: 1, Limit: 10})
	require.NoError(t, err)
	article, err := client.GetItemByCatname(ctx, &pb.ArticleByCatnameRequest{Catname: "test-article"})
	require.NoError(t, err)

	for _, tc := range []struct {
		path string
		code int
		want proto.Message
	}{
		{"/api/v3/articles?page=1&limit=10", http.StatusOK, list},
		{"/api/v3/articles/test-article", http.StatusOK, article},
		{"/api/v3/articles/missing-article", http.StatusNotFound, nil},
		{"/api/v3/articles?limit=101", http.StatusBadRequest, nil},
		{"/api/v3/articles?page=abc", http.StatusBadRequest, nil},
	} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, http.MethodGet, tc.path, nil))
		require.Equal(t, tc.code, rec.Code, tc.path)
		require.Contains(t, rec.Header().Get("Content-Type"), "application/json")

		if tc.want != nil {
			got := tc.want.ProtoReflect().New().Interface()
			require.NoError(t, protojson.Unmarshal(rec.Body.Bytes(), got))
			require.True(t, proto.Equal(tc.want, got), tc.path)
		}
	}
}
