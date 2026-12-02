-- Flowwow shop 255831 (Фикусин, Рязань), subcategory 14 «Цветы в горшках».
-- The two completed regular orders below verify fixed/variable bases separately.
-- No price publication is created by importing this tariff.
INSERT INTO flowwow_item_tariffs(shop_id,category_id,wowpass,fixed_bps,variable_bps,vat_bps,evidence,confirmed_at)
VALUES ('255831',14,false,1100,250,2200,
 'Финансы Flowwow, обычные заказы №27152650 и №26909924 (28–29 ноября 2026). Товар/доставка 1735/600 и 6923/600 ₽; фиксированная/переменная комиссия с НДС 233/71 и 930/229 ₽. Сверено с сеткой от 22.07.2026.',
 '2026-12-02 00:00:00+03')
ON CONFLICT (shop_id,category_id) DO NOTHING;
