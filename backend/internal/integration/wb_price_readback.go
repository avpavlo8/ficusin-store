package integration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"github.com/avpavlo8/ficusin-store/backend/internal/money"
)

type wbPriceMinor int64

func (a *wbPriceMinor) UnmarshalJSON(raw []byte) error {
	var number json.Number
	if err := json.Unmarshal(raw, &number); err != nil {
		return err
	}
	minor, err := money.Parse(number.String())
	if err != nil {
		return err
	}
	if minor < 0 {
		return errors.New("Отрицательная цена размера WB")
	}
	*a = wbPriceMinor(minor)
	return nil
}

type wbPriceCard struct {
	Currency     string `json:"currencyIsoCode4217"`
	ClubDiscount *int64 `json:"clubDiscount"`
	ID           int64  `json:"nmID"`
	Discount     *int64 `json:"discount"`
	Sizes        []struct {
		Club       *wbPriceMinor `json:"clubDiscountedPrice"`
		Base       *wbPriceMinor `json:"price"`
		Discounted *wbPriceMinor `json:"discountedPrice"`
	} `json:"sizes"`
}

// Compare the two seller-funded discount steps separately, in kopecks.
func (c *wbPriceCard) sellerPrice() (ce.SellerPrice, error) {
	var price ce.SellerPrice
	if c == nil || len(c.Sizes) == 0 {
		return price, errors.New("WB не подтвердил размеры товара")
	}
	if c.Currency != "RUB" {
		return price, errors.New("WB не подтвердил валюту RUB")
	}
	if c.Discount == nil || c.ClubDiscount == nil || *c.Discount < 0 || *c.Discount >= 100 || *c.ClubDiscount < 0 || *c.ClubDiscount >= 100 {
		return price, errors.New("WB не подтвердил проценты скидок продавца")
	}
	for i, size := range c.Sizes {
		if size.Base == nil || size.Discounted == nil || size.Club == nil {
			return ce.SellerPrice{}, errors.New("WB не вернул все цены размера, включая клубную")
		}
		base := int64(*size.Base)
		regular := int64(*size.Discounted)
		club := int64(*size.Club)
		expectedRegular := (base*(100-*c.Discount) + 50) / 100
		expectedClub := (regular*(100-*c.ClubDiscount) + 50) / 100
		if base == 0 && (*c.Discount != 0 || *c.ClubDiscount != 0) || base > 0 && (regular == 0 || club == 0) {
			return ce.SellerPrice{}, errors.New("WB не подтвердил нулевую цену размера")
		}
		if regular != expectedRegular || club != expectedClub {
			return ce.SellerPrice{}, errors.New("Цены размера WB расходятся с указанными скидками продавца")
		}
		if i > 0 && (base != price.WBBaseMinor || regular != price.Minor || club != price.WBClubMinor) {
			return ce.SellerPrice{}, errors.New("У размеров WB различаются обычные или клубные цены")
		}
		price.WBBaseMinor, price.WBDiscount = base, c.Discount
		price.Minor, price.WBClubMinor = regular, club
	}
	price.WBClubDiscount, price.Unset = c.ClubDiscount, price.Minor == 0
	return price, nil
}

// Compare every size of the exact nmID: the same final price can be obtained
// from a different base price or discount. An omitted number is unknown.
func (c *wbPriceCard) priceDifference(base, discount, sellerMinor int64) string {
	if c == nil || len(c.Sizes) == 0 {
		return "Wildberries не вернул размеры этой карточки"
	}
	if c.Discount == nil {
		return "Wildberries не вернул скидку"
	}
	for i, size := range c.Sizes {
		if size.Base == nil || size.Discounted == nil {
			return fmt.Sprintf("Wildberries не вернул цену размера №%d", i+1)
		}
		if *c.Discount != discount || int64(*size.Base) != base*100 || int64(*size.Discounted) != sellerMinor {
			return fmt.Sprintf("На WB у размера №%d цена %.2f ₽, базовая %.2f ₽, скидка %d%%", i+1, money.Rubles(int64(*size.Discounted)), money.Rubles(int64(*size.Base)), *c.Discount)
		}
	}
	return ""
}

func (e *MarketplaceExecutor) readWBPriceCard(ctx context.Context, article string) (*wbPriceCard, error) {
	nmID, err := strconv.ParseInt(strings.TrimSpace(article), 10, 64)
	if err != nil || nmID <= 0 {
		return nil, errors.New("для проверки цены Wildberries нужен числовой nmID")
	}
	q := url.Values{"limit": {"10"}, "offset": {"0"}, "filterNmID": {strconv.FormatInt(nmID, 10)}}
	var out struct {
		Data struct {
			Goods []wbPriceCard `json:"listGoods"`
		} `json:"data"`
		Error     bool   `json:"error"`
		ErrorText string `json:"errorText"`
	}
	if err = e.requestRead(ctx, http.MethodGet, e.wbBase+"/api/v2/list/goods/filter?"+q.Encode(), nil, map[string]string{"Authorization": e.wbToken}, &out); err != nil {
		return nil, err
	}
	if out.Error {
		return nil, errors.New(safeRemoteMessage(out.ErrorText))
	}
	var match *wbPriceCard
	for i := range out.Data.Goods {
		if out.Data.Goods[i].ID == nmID {
			if match != nil {
				return nil, errors.New("WB вернул несколько карточек для одного артикула")
			}
			match = &out.Data.Goods[i]
		}
	}
	return match, nil
}

func wbNoPriceChange(message string) bool {
	message = strings.ToLower(message)
	return strings.Contains(message, "already set") || strings.Contains(message, "уже установ") || strings.Contains(message, "already exists") || strings.Contains(message, "уже существ")
}

func (e *MarketplaceExecutor) wbUploadErrors(ctx context.Context, uploadID int64) (map[string]string, error) {
	reasons := make(map[string]string)
	const pageSize = 1000
	for offset := 0; offset < 200000; offset += pageSize {
		q := url.Values{"limit": {strconv.Itoa(pageSize)}, "offset": {strconv.Itoa(offset)}, "uploadID": {strconv.FormatInt(uploadID, 10)}}
		var out struct {
			Data struct {
				UploadID int64 `json:"uploadID"`
				Goods    []struct {
					ID     int64  `json:"nmID"`
					Status int    `json:"status"`
					Error  string `json:"errorText"`
				} `json:"historyGoods"`
			} `json:"data"`
			Error     bool   `json:"error"`
			ErrorText string `json:"errorText"`
		}
		if err := e.requestRead(ctx, http.MethodGet, e.wbBase+"/api/v2/history/goods/task?"+q.Encode(), nil, map[string]string{"Authorization": e.wbToken}, &out); err != nil {
			return reasons, err
		}
		if out.Error {
			return reasons, errors.New(safeRemoteMessage(out.ErrorText))
		}
		if out.Data.UploadID != uploadID {
			return reasons, errors.New("Wildberries вернул детализацию другой загрузки")
		}
		for _, row := range out.Data.Goods {
			if row.ID <= 0 || (row.Status != 3 && row.Error == "") {
				continue
			}
			reasons[strconv.FormatInt(row.ID, 10)] = safeRemoteMessage(row.Error)
		}
		if len(out.Data.Goods) < pageSize {
			return reasons, nil
		}
	}
	return reasons, errors.New("превышено число страниц детализации Wildberries")
}
