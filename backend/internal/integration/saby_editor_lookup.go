package integration

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

// The point search includes ancestor folders and substring matches. Only the
// native item number can select a card. Confirm its identity by a separate read.
func (s *SabyEditorMetadataSource) LookupEditorSabyCode(ctx context.Context, code string) (ce.SabyMetadata, string, error) {
	var empty ce.SabyMetadata
	q := url.Values{"pointId": {strconv.FormatInt(s.Client.pointID, 10)}, "pageSize": {"100"}, "page": {"0"}, "searchString": {code}, "withBarcode": {"true"}}
	var page sabyCatalogPage
	if err := s.Client.authorizedJSON(ctx, http.MethodGet, s.Client.apiBase+"/retail/v2/nomenclature/list?"+q.Encode(), nil, &page); err != nil {
		return empty, "", err
	}
	if more, _ := page.hasMore(); more || len(page.rows()) >= 100 {
		return empty, "", errors.New("неполный ответ справочника СБИС")
	}
	var identity ce.SabyIdentity
	var name string
	for _, row := range page.rows() {
		number := sabyValue(row["nomNumber"])
		if row["isParent"] == true || !strings.EqualFold(number, code) {
			continue
		}
		if identity.ID != "" {
			return empty, "", ce.ErrAmbiguousSabyCode
		}
		identity = ce.SabyIdentity{ID: sabyValue(row["id"]), Code: number, Aliases: []string{sabyValue(row["externalId"])}}
		name = sabyValue(row["name"])
		if identity.ID == "" || name == "" {
			return empty, "", errors.New("неполная запись СБИС")
		}
	}
	if identity.ID == "" {
		return empty, "", nil
	}
	reader := SabyEditorMetadataSource{Client: s.Client}
	metadata, err := reader.ReadSabyEditorMetadata(ctx, identity)
	return metadata, name, err
}
