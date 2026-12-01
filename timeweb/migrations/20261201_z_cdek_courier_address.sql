ALTER TABLE orders
    ADD COLUMN cdek_courier_address TEXT NOT NULL DEFAULT '',
    ADD COLUMN cdek_shipment_point TEXT NOT NULL DEFAULT '',
    ADD CONSTRAINT orders_cdek_courier_destination_check CHECK (
        (cdek_courier_address = '' AND cdek_shipment_point = '') OR (
            delivery_method = 'cdek'
            AND COALESCE(cdek_city_code, 0) > 0
            AND COALESCE(cdek_office_code, '') = ''
            AND char_length(cdek_courier_address) BETWEEN 5 AND 250
            AND cdek_shipment_point <> ''
        )
    );

-- Фикусин сдаёт посылки в Рязани, ул. Новосёлов, 40А.
INSERT INTO settings (key, value)
VALUES ('cdek.sender_office', 'RZN26')
ON CONFLICT (key) DO NOTHING;
