package pdftoimage

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/mcoder2014/home_server/config"
	"github.com/mcoder2014/home_server/data"
	"github.com/mcoder2014/home_server/domain/service/pdftoimage"
	"github.com/mcoder2014/home_server/domain/service/tempfiles"
	"github.com/mcoder2014/home_server/utils"
	"github.com/stretchr/testify/require"
)

func TestOnlyAccountSessions(t *testing.T) {
	old := data.RouterMap
	data.RouterMap = map[string]map[string]data.HttpRoute{}
	defer func() { data.RouterMap = old }()
	handlers{}.register()
	router := gin.New()
	data.ForRange(func(method, path string, chain ...gin.HandlerFunc) { router.Handle(method, path, chain...) })
	require.Len(t, router.Routes(), 10+4)
	for _, route := range router.Routes() {
		require.True(t, strings.HasPrefix(route.Path, "/api/temp-files") || strings.HasPrefix(route.Path, "/api/pdf/to_image/"))
		path := strings.NewReplacer(":id", "other", ":page", "1").Replace(route.Path)
		req := httptest.NewRequest(route.Method, "https://example.org"+path, nil)
		req.Header.Set("Authorization", "Bearer invalid")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		require.Equal(t, 403, w.Code, route.Path)
		if route.Method != "GET" && route.Method != "HEAD" {
			require.Len(t, data.RouterMap[route.Path][route.Method].Handlers, 3)
		}
	}
}

func TestBatchRegistrationAndIsolation(t *testing.T) {
	store, err := tempfiles.Open(config.TempFilesConfig{StorageRoot: t.TempDir(), ChunkBytes: 16 << 20, UploadTTLHours: 24})
	require.NoError(t, err)
	h := handlers{service: &pdftoimage.Service{Files: store}, cfg: config.PDFToImageConfig{MaxFileBytes: 2 << 30, SourceTTLSeconds: 7200, SourceMaxTTLSeconds: 86400}}
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Set(utils.CtxKeyPrincipal, &utils.Principal{UserID: 4})
	c.Request = httptest.NewRequest("POST", "https://example.org/api/temp-files", strings.NewReader(`{"client_request_id":"abc","files":[{"client_key":"a","purpose":"pdf_to_image","name":"one.pdf","size_bytes":2147483648,"retention":"ttl","ttl_seconds":86400},{"client_key":"b","purpose":"pdf_to_image","name":"../two.pdf","size_bytes":200,"retention":"after_use"}]}`))
	h.create(c)
	require.Equal(t, 200, w.Code)
	require.Equal(t, 1, strings.Count(w.Body.String(), "temp_file_id"))
	require.Contains(t, w.Body.String(), `"ttl_seconds":86400`)
	require.Contains(t, w.Body.String(), `"error"`)
	require.NotContains(t, w.Body.String(), store.Config.StorageRoot)
}
