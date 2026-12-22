package catalogeditor

import "testing"

func TestFlowwowNewerSaveBeforePhotoWrite(t *testing.T) {
	for _, stage := range []string{FlowwowRestorePhotoOrder, FlowwowSendPhotoOrder, FlowwowRetrySavedGallery, FlowwowRetryObservedGallery} {
		p := Progress{Stage: stage}
		if !canReplaceFlowwowPreparation("queued", p) || canReplaceFlowwowPreparation("processing", p) {
			t.Fatal(stage)
		}
		p.Ambiguous = true
		if canReplaceFlowwowPreparation("queued", p) {
			t.Fatal(stage)
		}
	}
	if canReplaceFlowwowPreparation("queued", Progress{Stage: "verify"}) {
		t.Fatal("skipped readback")
	}
}
