package featuredocker

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/labstack/echo/v4"
)

// The page deletes an image by its id with the colon percent-encoded, and the
// router passes the value on as it came.
func TestImageRefParamDecodesTheIDThePageSends(t *testing.T) {
	for path, want := range map[string]string{
		"/images/sha256%3A1e4c05b897a7": "sha256:1e4c05b897a7",
		"/images/sha256:1e4c05b897a7":   "sha256:1e4c05b897a7",
		"/images/1e4c05b897a7":          "1e4c05b897a7",
	} {
		e := echo.New()
		var got string
		e.DELETE("/images/:id", func(c echo.Context) error {
			got = imageRefParam(c)
			return c.NoContent(http.StatusNoContent)
		})
		e.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodDelete, path, nil))
		if got != want {
			t.Errorf("%s named %q, want %q", path, got, want)
		}
	}
}
