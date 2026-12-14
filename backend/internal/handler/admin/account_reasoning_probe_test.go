//go:build unit && !red_old

package admin

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestAccountReasoningProbeInvalid(t *testing.T) {
	for _, fields := range []string{`null`, `""`, `"disabled"`, `"compare","test_concurrency":2`, `"high","mode":"compact"`, `"high","preview_model":"a"`, `"max","mapping_target":"a"`, `"high","prompt":"custom"`, `"low","image_data_url":"data"`} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Params = gin.Params{{Key: "id", Value: "1"}}
		c.Request = httptest.NewRequest(http.MethodPost, "/test", strings.NewReader(`{"model_id":"gpt-6.3-astra","reasoning_probe":`+fields+`}`))
		(&AccountHandler{}).Test(c)
		require.Equal(t, http.StatusBadRequest, w.Code, fields)
	}
}
