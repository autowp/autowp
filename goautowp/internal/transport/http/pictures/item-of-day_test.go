package pictures_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/autowp/goautowp/internal/config"
	"github.com/autowp/goautowp/internal/hosts"
	"github.com/autowp/goautowp/internal/itemofday"
	"github.com/autowp/goautowp/internal/testutil"
	pictureshttp "github.com/autowp/goautowp/internal/transport/http/pictures"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestNoCurrentPicture(t *testing.T) {
	t.Parallel()
	db, pool, _ := testutil.NewPostgres(t, "../../../..")
	_, err := pool.ExecContext(t.Context(), "CREATE TEMP TABLE of_day (LIKE public.of_day)")
	require.NoError(t, err)

	server := pictureshttp.NewServer(pictureshttp.ServerDependencies{
		HostManager: hosts.NewManager(
			map[string]config.LanguageConfig{"en": {}},
		),
		ItemOfDay: itemofday.NewRepository(db),
	})
	router := gin.New()
	server.SetupRouter(router)

	result := httptest.NewRecorder()
	router.ServeHTTP(
		result,
		httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/picture/car-of-day-picture", nil),
	)
	require.Equal(t, http.StatusOK, result.Code)
	require.JSONEq(t, `{"status":false}`, result.Body.String())
}
