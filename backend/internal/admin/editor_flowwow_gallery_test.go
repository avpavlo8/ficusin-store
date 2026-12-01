package admin

import (
	"slices"
	"testing"
)

func TestFlowwowEditorGalleryOrder(t *testing.T) {
	tests := []struct {
		name    string
		common  []string
		variant []string
		want    []string
	}{
		{"shared cover and own photos", []string{"cover", "shared"}, []string{"side", "cover", "detail"}, []string{"cover", "side", "detail"}},
		{"shared gallery fallback", []string{"cover", "shared"}, nil, []string{"cover", "shared"}},
		{"variant without shared cover", nil, []string{"cover", "side"}, []string{"cover", "side"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := flowwowEditorGalleryOrder(tt.common, tt.variant); !slices.Equal(got, tt.want) {
				t.Fatalf("photos = %v, want %v", got, tt.want)
			}
		})
	}
}
