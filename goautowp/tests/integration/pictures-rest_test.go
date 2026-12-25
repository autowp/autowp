package integration

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/autowp/goautowp/api/pb"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/testutil"
	pictureshttp "github.com/autowp/goautowp/internal/transport/http/pictures"
	"github.com/doug-martin/goqu/v9"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestUploadPictureTooSmall(t *testing.T) {
	t.Parallel()

	random := newFixtureRand()

	brandID := createItem(t, &pb.Item{
		Name:       fmt.Sprintf("brand-%d", random.Int()),
		IsGroup:    true,
		ItemTypeId: pb.ItemType_ITEM_TYPE_BRAND,
		Catname:    fmt.Sprintf("brand-%d", random.Int()),
	})

	picturesREST, err := cnt.PicturesREST(t.Context())
	require.NoError(t, err)

	router := gin.New()
	kc := cnt.Keycloak()
	ctx := t.Context()
	cfg := cnt.Config()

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

	picturesREST.SetupRouter(router)

	req := testutil.CreatePictureRequest(
		t,
		"../testdata/images/10x10.png",
		pictureshttp.PicturePostForm{ItemID: brandID},
		adminToken.AccessToken,
	)

	resRecorder := httptest.NewRecorder()
	router.ServeHTTP(resRecorder, req)

	body, err := io.ReadAll(resRecorder.Result().Body)
	require.NoError(t, err)

	require.Contains(t, string(body), "640x360")
	require.Equal(t, http.StatusBadRequest, resRecorder.Code)
	t.Run("truncated PNG", func(t *testing.T) {
		t.Parallel()

		var payload bytes.Buffer

		writer := multipart.NewWriter(&payload)
		part, err := writer.CreateFormFile("file", "broken.png")
		require.NoError(t, err)
		_, err = io.WriteString(part, "\x89PNG\r\n\x1a\n")
		require.NoError(t, err)
		require.NoError(t, writer.WriteField("item_id", strconv.FormatInt(brandID, 10)))
		require.NoError(t, writer.Close())
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/picture", &payload)
		request.Header.Set("Content-Type", writer.FormDataContentType())
		request.Header.Set("Authorization", req.Header.Get("Authorization"))

		result := httptest.NewRecorder()
		router.ServeHTTP(result, request)
		require.Equal(t, http.StatusBadRequest, result.Code, result.Body.String())
		require.Contains(t, result.Body.String(), "invalidImage")
	})
}

func TestUploadPicture(t *testing.T) {
	t.Parallel()

	random := newFixtureRand()

	picturesREST, err := cnt.PicturesREST(t.Context())
	require.NoError(t, err)

	router := gin.New()
	kc := cnt.Keycloak()
	ctx := t.Context()
	cfg := cnt.Config()

	// admin
	adminToken, err := kc.Login(ctx, keycloakClientID, "", cfg.Keycloak.Realm, adminUsername, adminPassword)
	require.NoError(t, err)
	require.NotNil(t, adminToken)

	picturesREST.SetupRouter(router)

	t.Run("missing upload targets", func(t *testing.T) {
		itemID := createItem(t, &pb.Item{Name: "Upload target", ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE})
		for field, form := range map[string]pictureshttp.PicturePostForm{
			"item_id":   {ItemID: math.MaxInt64},
			"author_id": {ItemID: itemID, AuthorID: math.MaxInt64},
		} {
			req := testutil.CreatePictureRequest(t, "../testdata/images/test.jpg", form, adminToken.AccessToken)
			result := httptest.NewRecorder()
			router.ServeHTTP(result, req)
			require.Equal(t, http.StatusBadRequest, result.Code, result.Body.String())

			var response struct {
				InvalidParams map[string]map[string]string `json:"invalid_params"`
			}
			require.NoError(t, json.Unmarshal(result.Body.Bytes(), &response))
			require.NotEmpty(t, response.InvalidParams[field])
		}
	})

	cases := []struct {
		name    string
		catname string
	}{
		{
			name:    fmt.Sprintf("Brand %d", random.Int()),
			catname: fmt.Sprintf("brand-%d", random.Int()),
		},
		{
			name:    fmt.Sprintf("Brand %d (Foo)", random.Int()),
			catname: fmt.Sprintf("brand-%d-foo", random.Int()),
		},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			brandID := createItem(t, &pb.Item{
				Name:       test.name,
				IsGroup:    true,
				ItemTypeId: pb.ItemType_ITEM_TYPE_BRAND,
				Catname:    test.catname,
			})

			form := pictureshttp.PicturePostForm{
				ItemID:    brandID,
				Comment:   "Upload comment",
				RequestID: uuid.NewString(),
			}
			req := testutil.CreatePictureRequest(
				t,
				"../testdata/images/test.jpg",
				form,
				adminToken.AccessToken,
			)

			concurrent := testutil.CreatePictureRequest(t, "../testdata/images/test.jpg", form, adminToken.AccessToken)
			done := make(chan *httptest.ResponseRecorder, 1)

			go func() {
				result := httptest.NewRecorder()
				router.ServeHTTP(result, concurrent)

				done <- result
			}()

			resRecorder := httptest.NewRecorder()
			router.ServeHTTP(resRecorder, req)

			duplicate := <-done
			require.Equal(t, http.StatusCreated, duplicate.Code, duplicate.Body.String())
			require.JSONEq(t, resRecorder.Body.String(), duplicate.Body.String())

			body, err := io.ReadAll(resRecorder.Result().Body)
			require.NoError(t, err)

			if resRecorder.Result().StatusCode != http.StatusCreated {
				require.Equal(t, http.StatusCreated, resRecorder.Result().StatusCode, string(body))
			}

			st := struct {
				ID string `json:"id"`
			}{}

			err = json.Unmarshal(body, &st)
			require.NoError(t, err, "failed to decode json. `%s` given", string(body))

			replay := httptest.NewRecorder()
			router.ServeHTTP(
				replay,
				testutil.CreatePictureRequest(t, "../testdata/images/test.jpg", form, adminToken.AccessToken),
			)
			require.Equal(t, http.StatusCreated, replay.Code)
			require.JSONEq(t, string(body), replay.Body.String())

			id, err := strconv.ParseInt(st.ID, 10, 64)
			require.NoError(t, err)
			db, err := cnt.GoquDB(t.Context())
			require.NoError(t, err)
			ready, err := db.Select(goqu.V(1)).From(schema.PictureTable).Join(schema.ImageFormattedTable, goqu.On(
				schema.ImageFormattedTableImageIDCol.Eq(schema.PictureTableImageIDCol),
			)).Where(schema.PictureTableIDCol.Eq(id), schema.ImageFormattedTableFormatCol.Eq("picture-thumb-medium"),
				schema.ImageFormattedTableImageFormattedIDCol.IsNotNull(),
			).
				Executor().ScanValContext(t.Context(), new(int))
			require.NoError(t, err)
			require.True(t, ready)

			count, err := db.From(schema.CommentMessageTable).Join(schema.CommentTopicSubscribeTable, goqu.On(
				schema.CommentTopicSubscribeTableUserIDCol.Eq(schema.CommentMessageTableAuthorIDCol),
				schema.CommentTopicSubscribeTableItemIDCol.Eq(schema.CommentMessageTableItemIDCol),
				schema.CommentTopicSubscribeTableTypeIDCol.Eq(schema.CommentMessageTableTypeIDCol),
			)).Where(schema.CommentMessageTableTypeIDCol.Eq(schema.CommentMessageTypeIDPictures),
				schema.CommentMessageTableItemIDCol.Eq(id),
				schema.CommentMessageTableMessageCol.Eq("Upload comment")).
				CountContext(t.Context())
			require.NoError(t, err)
			require.EqualValues(t, 1, count)

			_, err = db.Update(schema.PictureTable).Set(goqu.Record{schema.PictureTableWasReplacedColName: true}).
				Where(schema.PictureTableIDCol.Eq(id)).Executor().ExecContext(t.Context())
			require.NoError(t, err)
			replacement := testutil.CreatePictureRequest(t, "../testdata/images/test.jpg",
				pictureshttp.PicturePostForm{ReplacePictureID: id}, adminToken.AccessToken)
			rejected := httptest.NewRecorder()
			router.ServeHTTP(rejected, replacement)
			require.Equal(t, http.StatusConflict, rejected.Code, rejected.Body.String())
			require.Contains(t, rejected.Body.String(), "replace_picture_id")
		})
	}
}

func TestUploadPictureWithAuthorID(t *testing.T) {
	t.Parallel()

	random := newFixtureRand()

	picturesREST, err := cnt.PicturesREST(t.Context())
	require.NoError(t, err)

	router := gin.New()
	picturesREST.SetupRouter(router)

	ctx := t.Context()
	cfg := cnt.Config()
	kc := cnt.Keycloak()

	adminToken, err := kc.Login(ctx, keycloakClientID, "", cfg.Keycloak.Realm, adminUsername, adminPassword)
	require.NoError(t, err)

	goquDB, err := cnt.GoquDB(ctx)
	require.NoError(t, err)

	brandID := createItem(t, &pb.Item{
		Name:       fmt.Sprintf("Brand %d", random.Int()),
		IsGroup:    true,
		ItemTypeId: pb.ItemType_ITEM_TYPE_BRAND,
		Catname:    fmt.Sprintf("brand-%d", random.Int()),
	})
	personID := createItem(t, &pb.Item{
		Name:       fmt.Sprintf("person-%d", random.Int()),
		ItemTypeId: pb.ItemType_ITEM_TYPE_PERSON,
	})

	req := testutil.CreatePictureRequest(
		t,
		"../testdata/images/test.jpg",
		pictureshttp.PicturePostForm{ItemID: brandID, AuthorID: personID},
		adminToken.AccessToken,
	)

	resRecorder := httptest.NewRecorder()
	router.ServeHTTP(resRecorder, req)

	body, err := io.ReadAll(resRecorder.Result().Body)
	require.NoError(t, err)
	require.Equal(t, http.StatusCreated, resRecorder.Result().StatusCode, string(body))

	st := struct {
		ID string `json:"id"`
	}{}
	require.NoError(t, json.Unmarshal(body, &st))

	pictureID, err := strconv.ParseInt(st.ID, 10, 64)
	require.NoError(t, err)

	found, err := goquDB.From(schema.PictureItemTable).
		Select(goqu.L("1")).
		Where(
			schema.PictureItemTablePictureIDCol.Eq(pictureID),
			schema.PictureItemTableItemIDCol.Eq(personID),
			schema.PictureItemTableTypeCol.Eq(schema.PictureItemTypeAuthor),
		).
		ScanValContext(ctx, new(int64))
	require.NoError(t, err)
	require.True(t, found, "author picture-item should have been created from author_id")
}
