package admin

import "context"

type EditorExchangeError struct {
	VariantID int64  `json:"variantId"`
	Variant   string `json:"variant"`
	Channel   string `json:"channel"`
	Message   string `json:"message"`
}
type EditorExchangeStatus struct {
	ProductID       int64                 `json:"productId"`
	WaitingChannels []string              `json:"waitingChannels,omitempty"`
	PendingChannels []string              `json:"pendingChannels,omitempty"`
	Pending         bool                  `json:"pending"`
	Errors          []EditorExchangeError `json:"errors"`
}

func (r *PostgresRepository) EditorExchangeStatuses(ctx context.Context) ([]EditorExchangeStatus, error) {
	rows, err := r.pool.Query(ctx, `SELECT v.product_id,
 array_agg(DISTINCT pub.channel ORDER BY pub.channel) FILTER (WHERE pub.status='waiting'),
 array_agg(DISTINCT pub.channel ORDER BY pub.channel) FILTER (WHERE pub.status IN ('prepared','queued','processing')),
 coalesce(jsonb_agg(jsonb_build_object('variantId',v.id,'variant',v.label,'channel',pub.channel,'message',
 coalesce(nullif(pub.message,''),'Площадка не подтвердила изменения')) ORDER BY v.id,pub.channel)
 FILTER (WHERE pub.status IN ('failed','needs_attention','blocked')),'[]')
 FROM (
 SELECT variant_id,channel,CASE WHEN channel='flowwow' AND status IN ('queued','prepared') AND
 (progress->>'waitingStock'='true' OR (status='prepared' AND attempts=0 AND (message LIKE 'Ожидаем поступления.%' OR message LIKE 'Ожидаем актуальный остаток%'))) THEN 'waiting' ELSE status END AS status,message,execution_mode FROM catalog_editor_publications job
 WHERE NOT (job.status IN ('prepared','queued') AND EXISTS (
   SELECT 1 FROM catalog_editor_price_publications blocked
   WHERE blocked.variant_id=job.variant_id AND blocked.channel=job.channel AND blocked.execution_mode=job.execution_mode
     AND blocked.status='needs_attention' AND (COALESCE(blocked.payload#>>'{price,afterContent}','false')<>'true'
       OR blocked.progress->>'stage'='price-verify')))
 UNION ALL SELECT variant_id,channel,status,concat('Цена. ',coalesce(nullif(message,''),'Площадка не подтвердила цену')),execution_mode FROM (
   SELECT DISTINCT ON(variant_id,channel,execution_mode) variant_id,channel,status,message,execution_mode,progress
   FROM catalog_editor_price_publications WHERE (approved_at IS NOT NULL AND payload#>>'{price,afterContent}'='true') OR status='needs_attention'
   ORDER BY variant_id,channel,execution_mode,(status='needs_attention') DESC,approved_at DESC,id DESC
 ) latest
 WHERE NOT (latest.status='queued' AND COALESCE(latest.progress->>'stage','') IN ('','price-send','price-native-send')
   AND EXISTS(SELECT 1 FROM catalog_editor_publications card WHERE card.variant_id=latest.variant_id
       AND card.channel=latest.channel AND card.execution_mode=latest.execution_mode
       AND card.status IN ('failed','needs_attention','blocked')
       AND catalog_price_content_busy(latest.variant_id,latest.channel,latest.execution_mode)))
 ) pub JOIN product_variants v ON v.id=pub.variant_id
 JOIN products p ON p.id=v.product_id WHERE v.archived_at IS NULL AND p.status<>'archived'
 AND pub.execution_mode=$1 AND pub.status IN ('waiting','failed','needs_attention','blocked','prepared','queued','processing')
 AND $1 IN ('mock','live')
 GROUP BY v.product_id ORDER BY v.product_id`, r.editorPublicationMode)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	statuses := []EditorExchangeStatus{}
	for rows.Next() {
		var s EditorExchangeStatus
		if err = rows.Scan(&s.ProductID, &s.WaitingChannels, &s.PendingChannels, &s.Errors); err != nil {
			return nil, err
		}
		s.Pending = len(s.PendingChannels) > 0
		statuses = append(statuses, s)
	}
	return statuses, rows.Err()
}
