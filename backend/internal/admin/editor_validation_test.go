package admin

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestEditorRejectionReason(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		err  error
		want string
	}{
		{invalidEditorAttribute("PRODUCT", "wintering_type"), "attribute_invalid scope=PRODUCT attribute=wintering_type"},
		{invalidEditorAttribute("SKU", "private\nkey"), "attribute_invalid scope=SKU"},
		{galleryInvalid(42, 2, "cover_duplicate", "повтор"), "cover_duplicate variant_id=42 photo=2"},
		{fmt.Errorf("%w: private", ErrInvalidInput), "product_update"},
	} {
		err := editorStage("product_update", tc.err)
		if !errors.Is(err, ErrInvalidInput) || err.Error() != tc.err.Error() || EditorRejectionReason(err) != tc.want {
			t.Errorf("unexpected diagnostic for %q", tc.want)
		}
	}
}

func TestEditorCommitInvalidEnvelope(t *testing.T) {
	t.Parallel()
	rev := int64(1)
	for _, tc := range []struct {
		cmd  EditorCommit
		want string
	}{
		{EditorCommit{}, "base_revision_missing"},
		{EditorCommit{Base: &rev, SaveID: "private"}, "save_id_invalid"},
		{EditorCommit{Base: &rev, SaveID: "b445c996-f0c2-42f3-821c-83b98621c855", Galleries: make([]EditorGallery, 102)}, "gallery_limit"},
	} {
		_, err := (&PostgresRepository{}).CommitEditor(t.Context(), Actor{}, 86, tc.cmd)
		if !errors.Is(err, ErrInvalidInput) || EditorRejectionReason(err) != tc.want || strings.Contains(err.Error(), "private") {
			t.Errorf("unexpected rejection for %s: %v", tc.want, err)
		}
	}
}
