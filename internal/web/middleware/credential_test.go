package middleware_test

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/web/middleware"
)

// guarded is one endpoint behind guard, and how many requests reached it.
func guarded(guard gin.HandlerFunc) (http.Handler, *int) {
	reached := 0
	engine := gin.New()
	engine.GET("/", guard, func(c *gin.Context) {
		reached++
		c.String(http.StatusOK, "the board")
	})
	return engine, &reached
}

func ask(handler http.Handler, path string, dress ...func(*http.Request)) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, path, nil)
	for _, d := range dress {
		d(request)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func header(name, value string) func(*http.Request) {
	return func(r *http.Request) { r.Header.Set(name, value) }
}

func basic(username, password string) func(*http.Request) {
	return func(r *http.Request) { r.SetBasicAuth(username, password) }
}

// The whole token, in one of the two places it is carried, or nothing: a
// request that is refused never reaches the endpoint, and is asked for the
// credential so a browser can present one.
func TestOnlyTheWholeTokenOpensTheOperatorSurface(t *testing.T) {
	for name, c := range map[string]struct {
		dress func(*http.Request)
		opens bool
	}{
		"a basic password":           {basic("anybody", "s3cret"), true},
		"a bearer":                   {header("Authorization", "Bearer s3cret"), true},
		"nothing":                    {func(*http.Request) {}, false},
		"the token as the username":  {basic("s3cret", ""), false},
		"a wrong password":           {basic("anybody", "guess"), false},
		"the start of the token":     {header("Authorization", "Bearer s3c"), false},
		"more than the token":        {header("Authorization", "Bearer s3cret2"), false},
		"an empty bearer":            {header("Authorization", "Bearer "), false},
		"the token with no scheme":   {header("Authorization", "s3cret"), false},
		"a basic header not decoded": {header("Authorization", "Basic s3cret"), false},
	} {
		t.Run(name, func(t *testing.T) {
			handler, reached := guarded(middleware.Credential("s3cret"))
			answer := ask(handler, "/", c.dress)
			if c.opens {
				assert.Equal(t, http.StatusOK, answer.Code)
				assert.Equal(t, "the board", answer.Body.String())
				return
			}
			assert.Equal(t, http.StatusUnauthorized, answer.Code)
			assert.Equal(t, "unauthorized\n", answer.Body.String())
			assert.Contains(t, answer.Header().Get("WWW-Authenticate"), "Basic ")
			assert.Zero(t, *reached, "a refused request reached the endpoint")
		})
	}
}

func TestWithNoTokenSetTheOperatorSurfaceIsOpen(t *testing.T) {
	handler, _ := guarded(middleware.Credential(""))
	assert.Equal(t, http.StatusOK, ask(handler, "/").Code)
}

// The shipped client sends a bearer token and can answer no challenge, so the
// aircraft's leg takes that form only and asks for nothing.
func TestAnAircraftPresentsItsTokenAsABearerOnly(t *testing.T) {
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	handler, reached := guarded(middleware.Aircraft("s3cret", quiet))

	assert.Equal(t, http.StatusOK, ask(handler, "/", header("Authorization", "Bearer s3cret")).Code)
	assert.Equal(t, 1, *reached)

	for name, dress := range map[string]func(*http.Request){
		"nothing":          func(*http.Request) {},
		"a wrong bearer":   header("Authorization", "Bearer guess"),
		"a basic password": basic("anybody", "s3cret"),
		"no scheme":        header("Authorization", "s3cret"),
	} {
		answer := ask(handler, "/", dress)
		assert.Equal(t, http.StatusUnauthorized, answer.Code, name)
		assert.Empty(t, answer.Header().Get("WWW-Authenticate"), name)
	}
	assert.Equal(t, 1, *reached, "a refused aircraft reached the gateway")

	open, _ := guarded(middleware.Aircraft("", quiet))
	assert.Equal(t, http.StatusOK, ask(open, "/").Code, "no token set")
}
