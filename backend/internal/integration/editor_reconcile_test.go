package integration

import (
	"context"
	"fmt"
	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"testing"
)

func TestReconciliationFlowwowUsesChannelTextAndOnlySixPhotos(t *testing.T) {
	c := NewMockFlowwowClient()
	var images []string
	for i := range 7 {
		images = append(images, fmt.Sprintf("https://example.test/%d.jpg", i))
	}
	c.client.Transport.(*flowwowMockTransport).cards["offer"] = FlowwowProduct{ProductID: 123, OfferID: "offer", Description: "На площадке", Images: images[:6]}
	service := EditorReconciler{Flowwow: c}
	req := ce.ReconcileInput{Channel: "flowwow", Mode: "mock", Link: "offer", Request: ce.Request{SKU: "offer", Description: "Описание сайта", Images: images, Channel: ce.Channel{Content: &ce.ChannelContent{Description: "Текст Flowwow"}}}}
	view, writes, err := service.Compare(context.Background(), req)
	if err != nil || len(view.Fields) != 8 || len(writes) != 0 {
		t.Fatalf("compare: %+v %v", view, err)
	}
	if f := view.Fields[1]; f.Expected != "Текст Flowwow" || f.Actual != "На площадке" || f.Action != "adopt" {
		t.Fatal(f)
	}
	for _, f := range view.Fields[2:] {
		if f.Status != "equal" || f.Action != "" {
			t.Fatal(f)
		}
	}
	req.BoundID = "999"
	if _, _, e := service.Compare(context.Background(), req); e == nil {
		t.Fatal("different remote identity accepted")
	}
}
