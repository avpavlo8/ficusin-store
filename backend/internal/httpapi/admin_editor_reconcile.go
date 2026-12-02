package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/avpavlo8/ficusin-store/backend/internal/admin"
	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"net/http"
	"strconv"
	"time"
)

type editorReconcileRepo interface {
	ReadReconciliation(context.Context, int64, int64, string) (ce.ReconcileInput, error)
	ReserveFieldRepair(context.Context, admin.Actor, ce.ReconcileInput, ce.RemoteIDs, string, string, string, string) error
	FinishFieldRepair(context.Context, string, string, string) error
}
type editorReconcileSource interface {
	Compare(context.Context, ce.ReconcileInput) (ce.ReconcileView, map[string]func(context.Context) error, error)
}

func reconcileHash(value any) string {
	b, _ := json.Marshal(value)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}
func editorReconciliationHandler(h adminHandlers, source editorReconcileSource, slots chan struct{}) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		perm := admin.PermissionProductsRead
		if r.Method == http.MethodPost {
			perm = admin.PermissionProductsManage
		}
		_, actor, ok := h.authorize(w, r, perm)
		if !ok {
			return
		}
		p, ok := pathID(w, r)
		if !ok {
			return
		}
		v, err := strconv.ParseInt(r.URL.Query().Get("variantId"), 10, 64)
		ch := r.PathValue("channel")
		if err != nil || v < 1 || (ch != "wb" && ch != "ozon" && ch != "flowwow" && ch != "saby") {
			writeJSON(w, 400, errorResponse{Error: "Выберите размер и площадку"})
			return
		}
		var input struct {
			Version string `json:"version"`
			Field   string `json:"field"`
		}
		if r.Method == http.MethodPost && (decodeJSON(r, &input) != nil || input.Field == "" || len(input.Version) != 64) {
			writeJSON(w, 400, errorResponse{Error: "Повторите сверку"})
			return
		}
		repo, ok := h.repository.(editorReconcileRepo)
		if !ok || source == nil {
			writeJSON(w, 503, errorResponse{Error: "Сверка недоступна"})
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			writeJSON(w, 429, errorResponse{Error: "Уже выполняется сверка. Попробуйте чуть позже"})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 55*time.Second)
		defer cancel()
		in, err := repo.ReadReconciliation(ctx, p, v, ch)
		if err != nil {
			if errors.Is(err, admin.ErrInvalidInput) {
				writeJSON(w, 409, errorResponse{Error: err.Error()})
			} else {
				h.failed(w, "read editor reconciliation", err)
			}
			return
		}
		view, writes, err := source.Compare(ctx, in)
		if err != nil {
			writeJSON(w, 422, errorResponse{Error: err.Error()})
			return
		}
		view.Version = reconcileHash([]any{in, view})
		if r.Method == http.MethodGet {
			writeJSON(w, 200, view)
			return
		}
		if input.Version != view.Version {
			writeJSON(w, 409, errorResponse{Error: "Карточка изменилась. Сверьте её ещё раз"})
			return
		}
		ids := ce.RemoteIDs{ProductID: view.RemoteID}
		for _, row := range view.Fields {
			if row.Field == "article" {
				ids.OfferID = row.Actual
			}
		}
		for _, f := range view.Fields {
			if f.Field != input.Field || f.Status != "different" || (f.Action != "adopt" && writes[f.Field] == nil) {
				continue
			}
			token := reconcileHash([]string{view.Version, f.Field, f.Action})
			if err = repo.ReserveFieldRepair(ctx, actor, in, ids, token, f.Field, f.Action, f.Actual); err != nil {
				if errors.Is(err, admin.ErrInvalidInput) || errors.Is(err, admin.ErrEditorSiteSaveChanged) || errors.Is(err, admin.ErrEditorSiteSaveBusy) {
					writeJSON(w, 409, errorResponse{Error: err.Error()})
				} else {
					h.failed(w, "reserve field repair", err)
				}
				return
			}
			if f.Action == "send" {
				err = writes[f.Field](ctx)
				outcome, message := "sent", ""
				if err != nil {
					outcome, message = "unknown", "Проверьте результат записи на площадке"
				}
				finish, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
				defer stop()
				if e := repo.FinishFieldRepair(finish, token, outcome, message); e != nil {
					h.failed(w, "complete field repair", e)
					return
				}
				if err != nil {
					writeJSON(w, 502, errorResponse{Error: message})
					return
				}
			}
			writeJSON(w, 200, map[string]string{"action": f.Action})
			return
		}
		writeJSON(w, 409, errorResponse{Error: "Для этого расхождения нет подтверждённого точечного изменения"})
	}
}
