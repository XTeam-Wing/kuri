package gui

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"mime"
	"net/http"
	"net/http/httptest"
	"path"
	"strings"
	"testing"

	"kuri/internal/advice"
)

const serverAddress = "127.0.0.1:9876"
const serverOrigin = "http://" + serverAddress

func TestServerSnapshot(t *testing.T) {
	a := newApp(t.Context(), t.TempDir(), t.TempDir())
	a.items["fixture"] = advice.Item{ID: "fixture", Group: "cache", Size: 4096}
	handler := a.handler(serverAddress)
	// WebKit can omit Origin on a same-origin GET. This must not relax
	// authentication or allow responses to an opaque origin.
	for _, tc := range []struct {
		name, origin, token string
		want                int
	}{
		{"same site without origin", "", a.token, http.StatusOK},
		{"no token or origin", "", "", http.StatusNotFound},
		{"opaque origin", "null", a.token, http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, serverOrigin+"/api/state", nil)
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			if tc.token != "" {
				req.Header.Set("X-Kuri", tc.token)
			}
			out := httptest.NewRecorder()
			handler.ServeHTTP(out, req)
			if out.Code != tc.want || strings.Contains(out.Body.String(), a.token) {
				t.Fatalf("unexpected response, status %d", out.Code)
			}
			if tc.want != http.StatusOK {
				if strings.Contains(out.Body.String(), a.home) {
					t.Fatal("rejected response contained home directory")
				}
				return
			}
			var result struct {
				Home  string        `json:"home"`
				Items []advice.Item `json:"items"`
			}
			kind, _, err := mime.ParseMediaType(out.Header().Get("Content-Type"))
			if err != nil || kind != "application/json" || json.Unmarshal(out.Body.Bytes(), &result) != nil ||
				result.Home != a.home || len(result.Items) != 1 || result.Items[0].ID != "fixture" || result.Items[0].Size != 4096 {
				t.Fatal("invalid state document")
			}
		})
	}
}

func TestServerRequestEnvelope(t *testing.T) {
	a := newApp(t.Context(), t.TempDir(), t.TempDir())
	handler := a.handler(serverAddress)
	// /stop has no external side effects. The callback verifies that rejected
	// input never reached a route, even for a syntactically valid first object.
	stops := 0
	a.cancel = func() { stops++ }
	const mixed = `{"ids":["missing"],"autoIDs":["unissued"]}`
	pad := func(body string, n int) string { return body + strings.Repeat(" ", n-len(body)) }
	for _, tc := range []struct {
		name, route, media, body string
		want                     int
	}{
		{"wrong media type", "stop", "text/plain", "{}", 404},
		{"unknown field", "stop", "application/json", `{"unknown":true}`, 400},
		{"multiple documents", "stop", "application/json", "{}\n{}", 400},
		{"trailing data", "stop", "application/json", "{}!", 400},
		{"auto IDs outside force review", "stop", "application/json", mixed, 400},
		{"ordinary limit", "stop", "application/json", pad("{}", 32768), 200},
		{"ordinary overflow", "stop", "application/json", pad("{}", 32769), 400},
		{"force review envelope", "force/plan", "application/json", pad(mixed, 65536), 400},
		{"force review overflow", "force/plan", "application/json", pad(mixed, 65537), 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := stops
			req := httptest.NewRequest(http.MethodPost, serverOrigin+"/api/"+tc.route, strings.NewReader(tc.body))
			req.Header.Set("X-Kuri", a.token)
			req.Header.Set("Origin", serverOrigin)
			req.Header.Set("Content-Type", tc.media)
			out := httptest.NewRecorder()
			handler.ServeHTTP(out, req)
			if out.Code != tc.want || (stops != before) != (tc.want == http.StatusOK) {
				t.Fatalf("status %d, dispatched %v", out.Code, stops != before)
			}
			if tc.want == http.StatusBadRequest {
				var rejected struct {
					Error string `json:"error"`
				}
				if json.Unmarshal(out.Body.Bytes(), &rejected) != nil || rejected.Error == "" {
					t.Fatal("missing JSON error")
				}
				// Only the in-limit force request reaches review-ticket validation.
				if (rejected.Error == staleForce.Error()) != (tc.route == "force/plan" && len(tc.body) <= 65536) {
					t.Fatal("wrong validation layer")
				}
			}
		})
	}
}

func TestServerEmbeddedAssets(t *testing.T) {
	a := newApp(t.Context(), t.TempDir(), t.TempDir())
	handler := a.handler(serverAddress)
	get := func(route, host, origin string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, serverOrigin+route, nil)
		req.Host = host
		req.Header.Set("Origin", origin)
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, req)
		return out
	}
	if get("/", "example.invalid", serverOrigin).Code != http.StatusNotFound || get("/app.js", serverAddress, "https://example.invalid").Code != http.StatusNotFound {
		t.Fatal("static files did not enforce the server's host and origin")
	}
	// Use the embedded tree, not the working directory. With nosniff enabled,
	// an HTML fallback or the wrong MIME type prevents module loading.
	required := map[string]bool{"/": true, "/app.js": true, "/app.css": true}
	err := fs.WalkDir(assets, "assets", func(name string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		route := strings.TrimPrefix(name, "assets")
		var want string
		switch path.Ext(name) {
		case ".html":
			if route != "/index.html" {
				return nil
			}
			route = "/"
			want = "text/html"
		case ".js":
			want = "text/javascript"
		case ".css":
			want = "text/css"
		default:
			return nil
		}
		source, err := assets.ReadFile(name)
		if err != nil {
			return err
		}
		out := get(route, serverAddress, serverOrigin)
		if out.Code != http.StatusOK || len(source) == 0 || !bytes.Equal(source, out.Body.Bytes()) {
			t.Errorf("missing embedded resource %s", route)
		}
		delete(required, route)
		if route == "/" {
			index := out.Body.String()
			if !strings.Contains(index, `<script type="module" src="app.js"`) || !strings.Contains(index, `rel="stylesheet" href="app.css"`) {
				t.Fatal("missing module or stylesheet entry point")
			}
		}
		media, _, err := mime.ParseMediaType(out.Header().Get("Content-Type"))
		if err != nil || media != want && !(want == "text/javascript" && media == "application/javascript") {
			t.Errorf("%s served as %q", route, media)
		}
		if out.Header().Get("X-Content-Type-Options") != "nosniff" || out.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("missing response headers on %s", route)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for route := range required {
		t.Errorf("entry point %q missing from embedded files", route)
	}
}
