package httpapi

import (
	"net/http"
	"strconv"

	"github.com/avpavlo8/ficusin-store/backend/internal/admin"
)

type editorRevisionWriter struct {
	http.ResponseWriter
	revision *admin.EditorRevision
}

func (w *editorRevisionWriter) WriteHeader(status int) {
	if status < 300 && w.revision != nil {
		w.Header().Set("X-Editor-Revision", strconv.FormatInt(w.revision.Next, 10))
	}
	w.ResponseWriter.WriteHeader(status)
}

func editorVersionResponse(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { next(&editorRevisionWriter{ResponseWriter: w}, r) }
}
