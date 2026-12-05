CREATE TABLE marketplace_price_checks (
    variant_id bigint NOT NULL REFERENCES product_variants(id) ON DELETE CASCADE,
    channel text NOT NULL CHECK (channel IN ('wb','ozon','flowwow')),
    due_at timestamptz NOT NULL DEFAULT now(),
    last_checked_at timestamptz,
    message text NOT NULL DEFAULT '',
    PRIMARY KEY (variant_id, channel)
);
CREATE INDEX marketplace_price_checks_due ON marketplace_price_checks(channel,due_at,variant_id);

INSERT INTO marketplace_price_checks(variant_id,channel)
SELECT id,channel FROM product_variants CROSS JOIN unnest(ARRAY['wb','ozon','flowwow']) AS channel;

CREATE FUNCTION schedule_variant_marketplace_prices() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO marketplace_price_checks(variant_id,channel,due_at)
    SELECT NEW.id,channel,'-infinity'::timestamptz FROM unnest(ARRAY['wb','ozon','flowwow']) AS channel
    ON CONFLICT(variant_id,channel) DO UPDATE SET due_at=EXCLUDED.due_at;
    RETURN NEW;
END $$;
CREATE TRIGGER schedule_variant_marketplace_prices AFTER INSERT OR UPDATE OF base_price_minor ON product_variants
FOR EACH ROW EXECUTE FUNCTION schedule_variant_marketplace_prices();

CREATE FUNCTION marketplace_price_auto_enabled(vid bigint, ch text) RETURNS boolean
LANGUAGE sql STABLE AS $$
    SELECT EXISTS (
        SELECT 1 FROM product_variants v JOIN products p ON p.id=v.product_id
        LEFT JOIN catalog_editor_plans plan ON plan.product_id=p.id
        LEFT JOIN LATERAL (
            SELECT x FROM jsonb_array_elements(CASE WHEN jsonb_typeof(plan.config->'variants')='array' THEN plan.config->'variants' ELSE '[]'::jsonb END) AS x
            WHERE x->>'variantId'=v.id::text LIMIT 1
        ) cfg ON true
        WHERE v.id=vid AND p.status<>'archived' AND v.is_active<>0 AND v.archived_at IS NULL
          AND v.base_price_minor>0 AND (ch='flowwow' OR v.marketplace_scope<>'site_only')
          AND COALESCE(NULLIF(x->>'priceMode',''),CASE WHEN COALESCE(trim(x->>'wbPrice'),'')<>'' OR COALESCE(trim(x->>'ozonPrice'),'')<>'' THEN 'manual' ELSE 'auto' END)='auto'
          AND NOT COALESCE((x->'priceSyncExcluded') ? ch,false)
          AND COALESCE((CASE WHEN ch='flowwow' THEN x->ch ELSE x->'marketplace'->ch END)->>'publicationPaused','false')<>'true'
          AND COALESCE((CASE WHEN ch='flowwow' THEN x->ch ELSE x->'marketplace'->ch END)->>'replaceLink','false')<>'true'
    )
$$;
