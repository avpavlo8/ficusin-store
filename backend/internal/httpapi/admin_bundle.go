package httpapi

import (
	"context"
	"errors"
	"github.com/avpavlo8/ficusin-store/backend/internal/admin"
	"net/http"
)

func bundleOptionsHandler(a adminHandlers) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, _, ok := a.authorize(w, r, admin.PermissionProductsManage); !ok {
			return
		}
		repo, ok := a.repository.(interface {
			BundleOptions(context.Context) ([]admin.BundleOption, error)
		})
		if !ok {
			a.failed(w, "bundle options", errors.New("bundle repository unavailable"))
			return
		}
		items, err := repo.BundleOptions(r.Context())
		if err != nil {
			a.failed(w, "bundle options", err)
			return
		}
		writeJSON(w, 200, map[string]any{"items": items})
	}
}
