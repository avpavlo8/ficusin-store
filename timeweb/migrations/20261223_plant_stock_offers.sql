ALTER TABLE plant_price_offers
    ADD COLUMN stock_units bigint,
    ADD COLUMN cost_rub numeric,
    DROP CONSTRAINT plant_price_offers_check,
    ADD CONSTRAINT plant_offer_bounds CHECK (
        offer_minor>0 AND offer_minor%100=0 AND offer_minor<original_minor AND (
            (stock_units IS NULL AND cost_rub IS NULL AND offer_minor::numeric*100>=original_minor::numeric*85)
            OR (stock_units IS NOT NULL AND stock_units>20 AND cost_rub IS NOT NULL AND cost_rub>0)
        )
    );
