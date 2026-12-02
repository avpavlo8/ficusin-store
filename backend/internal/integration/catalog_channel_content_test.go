package integration

import (
	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"testing"
)

func TestCatalogContentKeepsChannelSpecificText(t *testing.T) {
	r := ce.Request{Name: "Site", Description: "Site description", Marketplace: ce.Marketplace{Name: "Legacy", Description: "Legacy description"}}
	for _, ch := range []string{"wb", "ozon"} {
		n, d := ch+" title", ch+" description"
		r.Channel = ce.Channel{Name: &n, Description: &d}
		name, desc := catalogContent(r)
		if name != n || desc != d {
			t.Fatal(ch, name, desc)
		}
	}
	blank := ""
	r.Channel = ce.Channel{Description: &blank}
	name, description := catalogContent(r)
	if name != "Legacy" || description != "" {
		t.Fatal(name, description)
	}
	r.Channel = ce.Channel{}
	r.Marketplace = ce.Marketplace{}
	name, description = catalogContent(r)
	if name != "Site" || description != "Site description" {
		t.Fatal(name, description)
	}
}
