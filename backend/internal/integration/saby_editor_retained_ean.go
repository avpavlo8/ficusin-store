package integration

import (
	"encoding/json"
	"errors"
	"strings"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

// Article 882 has a seller-owned EAN in Saby. Its generated site code
// belongs to a different plant there. This is a read-only exception for
// exactly one binding, never a fallback to an arbitrary remote barcode.
const (
	sabyRetainedVariant   = 11417
	sabyRetainedID        = "3898"
	sabyRetainedNumber    = "X847471388"
	sabyRetainedUUID      = "23a677f8-daa4-4d28-8a93-0ca4d44d168c"
	sabyRetainedSiteEAN   = "2000000000725"
	sabyRetainedSellerEAN = "2000000008349"
)

func sabyContentIdentity(card *sabyEditorNativeRecord, r ce.Request, ids ce.RemoteIDs) error {
	if err := validateSabyEditorNativeIdentity(card, r, ids); err != nil {
		return err
	}
	if r.ProcurementMeasurements || (r.VariantID != sabyRetainedVariant && ids.ProductID != sabyRetainedID) {
		return nil
	}
	id, _ := card.scalarString("Id")
	number, _ := card.scalarString("Number")
	uuid, _ := card.scalarString("Identifier")
	if r.VariantID != sabyRetainedVariant || r.Barcode != sabyRetainedSiteEAN || id != sabyRetainedID || ids.ProductID != id ||
		number != sabyRetainedNumber || !strings.EqualFold(uuid, sabyRetainedUUID) {
		return errors.New("Связь или исходный штрихкод артикула 882 изменились. Проверьте карточку СБИС")
	}
	codes, err := parseSabyEditorNativeRecordSet(card.value("CodeList"))
	if err != nil {
		return err
	}
	matches := 0
	for i := range codes.rows {
		var code string
		_ = json.Unmarshal(codes.cell(i, "Code"), &code)
		if code == sabyRetainedSiteEAN {
			return errors.New("В СБИС у артикула 882 обнаружен штрихкод другого растения. Обмен остановлен")
		}
		if code == sabyRetainedSellerEAN {
			typ, e := sabyEditorNativeInt(codes.cell(i, "Type"))
			if e != nil || typ != 2 {
				return errors.New("В СБИС у артикула 882 изменился тип штрихкода EAN-13")
			}
			matches++
		}
	}
	if matches != 1 {
		return errors.New("СБИС не подтвердил единственный EAN-13 2000000008349 у артикула 882. Штрихкоды не изменялись")
	}
	return nil
}

// Called only after sabyContentIdentity. The original request and receipt
// keep the generated site code. Only this channel's remote ID stores the EAN.
func sabyConfirmedBarcode(r ce.Request) string {
	if r.VariantID == sabyRetainedVariant && r.Barcode == sabyRetainedSiteEAN {
		return sabyRetainedSellerEAN
	}
	return r.Barcode
}
