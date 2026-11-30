ALTER TABLE catalog_editor_sync_jobs ADD COLUMN packaging_only boolean NOT NULL DEFAULT false;

CREATE INDEX catalog_editor_price_publications_after_content
    ON catalog_editor_price_publications(product_id,execution_mode,approved_at DESC)
    WHERE payload#>>'{price,afterContent}'='true';

CREATE FUNCTION queue_catalog_packaging_season() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.key <> 'cdek.packaging_season' OR NEW.value NOT IN ('summer', 'winter') THEN
        RETURN NEW;
    END IF;
    IF TG_OP = 'UPDATE' AND OLD.value IS NOT DISTINCT FROM NEW.value THEN
        RETURN NEW;
    END IF;
    IF TG_OP = 'INSERT' AND NEW.value = 'summer' THEN
        RETURN NEW;
    END IF;

    INSERT INTO catalog_editor_sync_jobs(product_id,save_id,actor_id,actor_role,queued_at,packaging_only)
    SELECT p.id,gen_random_uuid(),0,'owner',clock_timestamp(),true
    FROM products p
    WHERE p.status <> 'archived' AND EXISTS (
        SELECT 1 FROM product_variants v
        WHERE v.product_id=p.id AND v.archived_at IS NULL AND (
            EXISTS (SELECT 1 FROM catalog_editor_remote_links l WHERE l.variant_id=v.id AND l.channel IN ('wb','ozon','flowwow'))
            OR EXISTS (SELECT 1 FROM product_external_ids x WHERE x.variant_id=v.id AND x.provider IN ('wb','wildberries','ozon','flowwow') AND x.status='active')
        )
    );
    RETURN NEW;
END $$;

CREATE TRIGGER queue_catalog_packaging_season
AFTER INSERT OR UPDATE OF value ON settings
FOR EACH ROW EXECUTE FUNCTION queue_catalog_packaging_season();
