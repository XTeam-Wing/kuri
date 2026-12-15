package gui

import (
	"embed"
	"io/fs"
	"net/http"
	"strings"
)

//go:embed assets
var assets embed.FS

func (instance *app) handler(address string) http.Handler {
	root, _ := fs.Sub(assets, "assets")
	static := http.FileServerFS(root)
	return http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
		writer.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'; object-src 'none'")
		writer.Header().Set("Referrer-Policy", "no-referrer")
		writer.Header().Set("Cache-Control", "no-store")
		writer.Header().Set("X-Content-Type-Options", "nosniff")
		if origin := req.Header.Get("Origin"); req.Host != address || (origin != "" && origin != "http://"+address) {
			http.NotFound(writer, req)
			return
		}
		if strings.HasPrefix(req.URL.Path, "/api/") {
			instance.api(writer, req)
			return
		}
		static.ServeHTTP(writer, req)
	})
}
