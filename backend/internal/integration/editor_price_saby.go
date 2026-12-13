package integration

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"github.com/avpavlo8/ficusin-store/backend/internal/money"
)

func (p *EditorPricePublisher) advanceSabyPrice(ctx context.Context, r ce.Request, s ce.Progress, state editorPriceState) (ce.Result, error) {
	result := func(status, message string) (ce.Result, error) {
		return ce.Result{Progress: s, Status: status, Message: message}, nil
	}
	if p.Saby == nil || !p.Saby.Configured() {
		return priceUnavailable(s, "Подключение СБИС не настроено")
	}
	target := r.SabyID
	if target == "" {
		target = r.Price.TargetID
	}
	id, err := strconv.ParseInt(target, 10, 64)
	if err != nil || id <= 0 {
		return result("needs_attention", "Для цены СБИС нужна существующая числовая связь")
	}
	card, err := p.Saby.readSabyEditorNativeCardWithBasePrice(ctx, id, len(r.SabyBundle) > 0)
	if err != nil {
		return ce.Result{Progress: s}, err
	}
	identity := ce.Request{Action: "update", SabyID: target, SabyUUID: r.SabyUUID}
	if r.SabyID != "" {
		identity.Saby.ExistingCode = r.Price.TargetID
	}
	if err = validateSabyEditorNativeIdentity(card, identity, ce.RemoteIDs{ProductID: target, UUID: r.SabyUUID}); err != nil {
		return result("needs_attention", err.Error())
	}
	if len(r.SabyBundle) > 0 {
		if err := verifyBundle(card, r.SabyBundle); err != nil {
			return result("needs_attention", err.Error())
		}
	}
	var draft bool
	if json.Unmarshal(card.value("IsDraft"), &draft) != nil || draft {
		return result("needs_attention", "Карточка СБИС ещё не опубликована. Сначала завершите её создание; изменение цены не публикует черновик")
	}
	requestJSON, _ := json.Marshal(r.Price)
	if s.Stage == "price-send" {
		prices, e := sabyEditorSetPricePair(card.value("PriceData"), p.Saby.priceListID, r.Price.PriceMinor)
		if e != nil {
			return ce.Result{Progress: s}, e
		}
		state.PreparedData, e = card.selectFields(map[string]json.RawMessage{"PriceData": prices})
		if e != nil {
			return ce.Result{Progress: s}, e
		}
		state.BaselineHash, e = sabyEditorBaselineHash(card, state.PreparedData)
		if e != nil {
			return ce.Result{Progress: s}, e
		}
		state.SabyBasePriceIncluded = true
		state.RequestHash = sabyEditorPayloadHash(requestJSON)
		state.PreparedHash = sabyEditorPayloadHash(state.PreparedData)
		s.Native, _ = json.Marshal(state)
		s.Stage = "price-native-send"
		return result("queued", "Подготовлены основная цена и выбранный прайс СБИС; остальные поля карточки не меняются")
	}
	if s.Stage == "price-native-send" {
		if !state.SabyBasePriceIncluded || sabyEditorPreparedPriceProblem(state.PreparedData, p.Saby.priceListID, r.Price.PriceMinor) != "" {
			return result("needs_attention", "Подготовленный запрос СБИС не включает основную цену. Нужна проверка перед новой отправкой")
		}
		if len(state.PreparedData) == 0 || state.RequestHash != sabyEditorPayloadHash(requestJSON) || state.PreparedHash != sabyEditorPayloadHash(state.PreparedData) {
			return result("needs_attention", "Подтверждение запроса цены СБИС повреждено. Отправка остановлена")
		}
		baseline, e := sabyEditorBaselineHash(card, state.PreparedData)
		if e != nil || baseline != state.BaselineHash {
			return result("needs_attention", "Цена СБИС изменилась после подготовки. Проверьте прайс")
		}
		s.Stage = "price-verify"
		if err = p.Saby.sabyEditorWriteRPCOnce(ctx, "Nomenclature.Update", map[string]any{"Id": id, "Data": state.PreparedData, "Option": sabyRecord(map[string]any{})}, nil); err != nil {
			s.Ambiguous = true
			return result("queued", "Ответ СБИС не получен. Проверяем цену без повторного Update")
		}
		return result("queued", "Цена передана в СБИС. Проверяем основную цену и выбранный прайс")
	}
	matched, e := sabyEditorPriceMatches(card, p.Saby.priceListID, r.Price.PriceMinor)
	baseMatched, baseErr := sabyEditorBasePriceMatches(card, r.Price.PriceMinor)
	if e == nil && matched && baseErr == nil && baseMatched {
		s.Stage = "done"
		s.Ambiguous = false
		return result("synced", "Основная цена и прайс СБИС подтверждены чтением")
	}
	s.Checks++
	if s.Checks >= 90 {
		return result("needs_attention", "СБИС не подтвердил цену. Повторный Update не отправлялся")
	}
	return result("queued", "Ожидаем подтверждения цены СБИС")
}
func sabyEditorPriceMatches(card *sabyEditorNativeRecord, listID, minor int64) (bool, error) {
	prices, err := parseSabyEditorNativeRecordSet(card.value("PriceData"))
	if err != nil {
		return false, err
	}
	count := 0
	matches := false
	for i := range prices.rows {
		list, e := sabyEditorNativeInt(prices.cell(i, "PriceList"))
		if e != nil || list != listID {
			continue
		}
		count++
		var n json.Number
		if json.Unmarshal(prices.cell(i, "Price"), &n) != nil {
			return false, errors.New("СБИС не вернул цену")
		}
		got, e := money.Parse(string(n))
		matches = e == nil && got == minor
	}
	return count == 1 && matches, nil
}

func sabyEditorBasePriceMatches(card *sabyEditorNativeRecord, minor int64) (bool, error) {
	prices, err := parseSabyEditorNativeRecordSet(card.value("PriceData"))
	if err != nil {
		return false, err
	}
	index, err := sabyEditorBasePriceIndex(prices)
	if err != nil {
		return false, err
	}
	var number json.Number
	if json.Unmarshal(prices.cell(index, "Price"), &number) != nil {
		return false, errors.New("СБИС не вернул основную цену")
	}
	value, err := money.Parse(string(number))
	return err == nil && value == minor, err
}

func sabyEditorPreparedPriceProblem(raw json.RawMessage, listID, minor int64) string {
	card, err := parseSabyEditorNativeRecord(raw)
	if err != nil {
		return "Не удалось прочитать подготовленные для СБИС цены."
	}
	configured, err := sabyEditorPriceMatches(card, listID, minor)
	if err != nil || !configured {
		return "Цена выбранного прайс-листа СБИС отличается от подтверждённой цены сайта."
	}
	main, err := sabyEditorBasePriceMatches(card, minor)
	if err != nil || !main {
		return "Основная цена СБИС в подготовленном обновлении отличается от подтверждённой цены сайта."
	}
	return ""
}

func sabyEditorPreparedContainsBasePrice(raw json.RawMessage) bool {
	card, err := parseSabyEditorNativeRecord(raw)
	if err != nil {
		return false
	}
	prices, err := parseSabyEditorNativeRecordSet(card.value("PriceData"))
	if err != nil {
		return false
	}
	for i := range prices.rows {
		var value any
		cell := prices.cell(i, "PriceList")
		if len(cell) > 0 && json.Unmarshal(cell, &value) == nil && value == nil {
			return true
		}
	}
	return false
}
