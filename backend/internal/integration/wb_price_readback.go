package integration

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

type wbPriceCard struct {
	ClubDiscount *int64 `json:"clubDiscount"`
	ID           int64  `json:"nmID"`
	Discount     *int64 `json:"discount"`
	Sizes        []struct {
		Club       *marketplaceNumber `json:"clubDiscountedPrice"`
		Base       *marketplaceNumber `json:"price"`
		Discounted *marketplaceNumber `json:"discountedPrice"`
	} `json:"sizes"`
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
		if *c.Discount != discount || int64(math.Round(float64(*size.Base)*100)) != base*100 || int64(math.Round(float64(*size.Discounted)*100)) != sellerMinor {
			return fmt.Sprintf("На WB у размера №%d цена %.2f ₽, базовая %.2f ₽, скидка %d%%", i+1, *size.Discounted, *size.Base, *c.Discount)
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
	for i := range out.Data.Goods {
		if out.Data.Goods[i].ID == nmID {
			return &out.Data.Goods[i], nil
		}
	}
	return nil, nil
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
