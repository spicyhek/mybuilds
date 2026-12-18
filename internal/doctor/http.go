package doctor

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
)

// Handler serves GET /doctor: the report as text, or as JSON with
// ?format=json or Accept: application/json. It answers 200 either way;
// the report's failures count says whether anything is broken.
func Handler(run func(context.Context) Report) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		report := run(r.Context())
		w.Header().Set("Cache-Control", "no-store")
		if r.URL.Query().Get("format") == "json" || strings.Contains(r.Header.Get("Accept"), "application/json") {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			enc := json.NewEncoder(w)
			enc.SetIndent("", "  ")
			_ = enc.Encode(report)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_ = Render(w, report)
	})
}
