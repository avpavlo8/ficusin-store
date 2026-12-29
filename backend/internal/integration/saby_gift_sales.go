package integration

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/avpavlo8/ficusin-store/backend/internal/money"
)

// GiftSale is a suggestion for the operator. A sale is not evidence that the
// certificate still has its original balance. Never include buyer data here.
type GiftSale struct {
	Mixed        bool   `json:"mixed,omitempty"`
	PaymentOrder string `json:"paymentOrder,omitempty"`
	Number       string `json:"number"`
	Amount       int64  `json:"amount"`
	Time         string `json:"time"`
	Receipt      string `json:"receipt"`
}

var giftSaleSerial = regexp.MustCompile(`^([0-9]{1,3}|[A-Z0-9_-]{4,64})$`)
var giftSaleFiscal = regexp.MustCompile(`^[0-9]{16}/[1-9][0-9]{0,9}$`)

func (client *SabyClient) GiftSales(ctx context.Context, now time.Time) ([]GiftSale, error) {
	if !client.Configured() {
		return nil, errors.New("Saby sales unavailable")
	}
	day := now.In(time.FixedZone("MSK", 3*3600)).Format(time.DateOnly)
	data := []GiftSale{}
	seen := map[string]bool{}
	for page := 0; page < 5; page++ {
		q := url.Values{"pointId": {strconv.FormatInt(client.pointID, 10)}, "fromDateTime": {day + " 00:00:00"}, "toDateTime": {day + " 23:59:59"}, "page": {strconv.Itoa(page)}, "pageSize": {"100"}}
		var response map[string]any
		if e := client.authorizedJSON(ctx, http.MethodGet, client.apiBase+"/retail/order/list?"+q.Encode(), nil, &response); e != nil {
			return nil, e
		}
		orders := sabyObjectList(sabyFirst(response, "orders", "sales", "result", "data"))
		for _, o := range orders {
			sale, ok := giftSaleFromOrder(o, day)
			if !ok {
				sale, ok = giftPaymentFromOrder(o, day)
			}
			if ok && !seen[sale.Receipt] {
				data = append(data, sale)
				seen[sale.Receipt] = true
			}
		}
		if len(orders) < 100 {
			break
		}
	}
	sort.SliceStable(data, func(i, j int) bool { return data[i].Time > data[j].Time })
	return data, nil
}

func giftSaleFromOrder(o map[string]any, day string) (GiftSale, bool) {
	var empty GiftSale
	lines := sabyObjectList(o["SaleNomenclatures"])
	payments := sabyObjectList(o["Payments"])
	if len(lines) != 1 || len(payments) != 1 || sabyTrue(o, "Deleted", "Return", "IsReturn") {
		return empty, false
	}
	l, p := lines[0], payments[0]
	if sabyTrue(l, "Refused", "IsReturn", "IsModifier") || sabyTrue(p, "Nonfiscal", "Return") || !strings.HasPrefix(strings.ToLower(sabyValue(l["Name"])), "подарочный сертификат фикусин") {
		return empty, false
	}
	raw, ok := l["SerialNumber"].(string)
	number := strings.ToUpper(strings.TrimSpace(raw))
	quantity, _ := sabyScalarFloat(l["Quantity"])
	if !ok || !giftSaleSerial.MatchString(number) || quantity != 1 {
		return empty, false
	}
	total, err := money.Parse(sabyValue(o["TotalPrice"]))
	if err != nil || total < 100 || total > 100000000 {
		return empty, false
	}
	amount, err := money.Parse(sabyValue(l["TotalPrice"]))
	if err != nil || amount != total {
		return empty, false
	}
	stamp := sabyValue(sabyFirst(p, "CarriedWTZ", "ClosedWTZ"))
	if len(stamp) < 16 || !strings.HasPrefix(stamp, day) {
		return empty, false
	}
	when, err := time.Parse("2006-01-02 15:04", strings.Replace(stamp[:16], "T", " ", 1))
	if err != nil {
		return empty, false
	}
	receipt := sabyValue(p["KKTFiscalNumber"]) + "/" + sabyValue(p["FiscalNumber"])
	if !giftSaleFiscal.MatchString(receipt) {
		return empty, false
	}
	return GiftSale{Number: number, Time: when.Format("15:04"), Amount: amount, Receipt: receipt}, true
}

// No certificate identifier is supplied on a redemption. The owner must
// independently identify the sale from the card history in Saby.
func giftPaymentFromOrder(o map[string]any, day string) (GiftSale, bool) {
	var empty GiftSale
	payments := sabyObjectList(o["Payments"])
	if len(payments) != 1 || sabyTrue(o, "Deleted", "Return", "IsReturn") || o["Return"] != false {
		return empty, false
	}
	p := payments[0]
	if p["Nonfiscal"] != false || sabyTrue(p, "Return", "IsReturn") {
		return empty, false
	}
	total, e := money.Parse(sabyValue(o["TotalPrice"]))
	paid, e1 := money.Parse(sabyValue(p["PayCertificate"]))
	sum, e2 := money.Parse(sabyValue(p["CertificateSum"]))
	if e != nil || e1 != nil || e2 != nil || paid <= 0 || total < paid || paid != sum {
		return empty, false
	}
	receipt := sabyValue(p["KKTFiscalNumber"]) + "/" + sabyValue(p["FiscalNumber"])
	stamp := sabyValue(o["ClosedWTZ"])
	number := sabyValue(o["Number"])
	if !giftSaleFiscal.MatchString(receipt) || len(stamp) < 16 || !strings.HasPrefix(stamp, day) || !strings.HasPrefix(sabyValue(p["CarriedWTZ"]), day) || number == "" {
		return empty, false
	}
	t, e := time.Parse("2006-01-02 15:04", strings.Replace(stamp[:16], "T", " ", 1))
	if e != nil {
		return empty, false
	}
	return GiftSale{PaymentOrder: number, Mixed: total != paid, Amount: paid, Receipt: receipt, Time: t.Format("15:04")}, true
}
