package procurement

import (
	"fmt"
	"math"
	"math/big"
)

// Ozon FBS, sheet "Тарифы по умолчанию", RUB per item. The destination
// is unknown at catalogue pricing time. Versioned with the price engine.
// https://cdn.ozone.ru/s3/ozon-disk-api/Seller-edu/files/commissions-tariffs/commissions/logistika-fbo-fbs-30102026_1789376537.xlsx
const ozonFBSEffective = "30.10.2026"
const ozonPickupRUB, ozonLastMileRUB = 10, 25

type ozonFBSTier struct {
	throughLiters     float64
	upTo300, above300 int64
}

var ozonFBS = [...]ozonFBSTier{
	{0.2, 11, 35},
	{0.4, 12, 39},
	{0.6, 13, 40},
	{0.8, 13, 40},
	{1, 13, 40},
	{1.25, 15, 43},
	{1.5, 16, 46},
	{1.75, 16, 46},
	{2, 16, 46},
	{3, 18, 46},
	{4, 19, 46},
	{5, 20, 47},
	{6, 22, 47},
	{7, 35, 58},
	{8, 37, 58},
	{9, 41, 58},
	{10, 41, 58},
	{11, 47, 58},
	{12, 48, 58},
	{13, 53, 60},
	{14, 54, 60},
	{15, 57, 63},
	{17, 63, 72},
	{20, 65, 72},
	{25, 66, 75},
	{30, 74, 85},
	{35, 77, 89},
	{40, 84, 93},
	{45, 87, 96},
	{50, 88, 96},
	{60, 105, 110},
	{70, 117, 120},
	{80, 117, 125},
	{90, 140, 139},
	{100, 147, 147},
	{125, 178, 181},
	{150, 187, 208},
	{175, 247, 222},
	{200, 266, 272},
	{400, 379, 400},
	{600, 400, 429},
	{800, 577, 640},
	{math.Inf(1), 635, 704},
}

// Evaluate the low band first using the same final rounded seller price,
// deductions and contribution as the published quote.
func ozonFBSPlan(liters float64, cost, target *big.Rat, tax float64, costs ChannelCosts) (float64, string) {
	tier := ozonFBS[len(ozonFBS)-1]
	for _, candidate := range ozonFBS {
		if liters <= candidate.throughLiters {
			tier = candidate
			break
		}
	}
	freight := tier.upTo300
	low := float64(freight + ozonPickupRUB + ozonLastMileRUB)
	costs.LogisticsRUB = &low
	q := channelQuoteDecimal(cost, target, tax, costs, 0)
	if q.PriceRUB == nil || *q.PriceRUB > 300 {
		freight = tier.above300
	}
	return float64(freight + ozonPickupRUB + ozonLastMileRUB), fmt.Sprintf("Ozon FBS, универсальный тариф от %s для %g л. Перевозка %d ₽, приёмка в ПВЗ %d ₽, выдача до %d ₽.", ozonFBSEffective, liters, freight, ozonPickupRUB, ozonLastMileRUB)
}
