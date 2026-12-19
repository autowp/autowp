package brandssprite

import (
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDownloadFile(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, err := w.Write([]byte("icon"))
		assert.NoError(t, err)
	}))
	defer server.Close()

	root, err := os.OpenRoot(t.TempDir())
	require.NoError(t, err)

	defer func() { require.NoError(t, root.Close()) }()

	require.NoError(t, downloadFile(t.Context(), root, "0.png", server.URL))
	data, err := root.ReadFile("0.png")
	require.NoError(t, err)
	require.Equal(t, "icon", string(data))
	require.Error(t, downloadFile(t.Context(), root, "../outside.png", server.URL))
}
