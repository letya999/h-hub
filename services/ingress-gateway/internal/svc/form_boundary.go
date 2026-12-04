package svc

import (
	"net/http"
	"net/url"
	"strings"
)

func secureFormMux(mux http.Handler, origin *url.URL) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if origin.Scheme == "https" && strings.EqualFold(r.Host, origin.Host) {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000")
		}
		mux.ServeHTTP(w, r)
	})
}
