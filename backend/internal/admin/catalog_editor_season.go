package admin

import (
	"context"
	"encoding/json"
	"errors"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"github.com/jackc/pgx/v5"
)

func (r *PostgresRepository) prepareSeasonPackaging(ctx context.Context, tx pgx.Tx, productID int64) ([]editorSyncPublication, []EditorSyncIssue, error) {
	refs := []editorSyncPublication{}
	var issues []EditorSyncIssue
	if r.editorPublicationMode != "live" && r.editorPublicationMode != "mock" {
		return refs, issues, nil
	}

	var status string
	err := tx.QueryRow(ctx, "SELECT status FROM products WHERE id=$1 FOR UPDATE", productID).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) || status == "archived" {
		return refs, issues, nil
	}
	if err != nil {
		return nil, nil, err
	}
	type variantPackage struct {
		id    int64
		label string
		pack  ce.Packaging
	}
	rows, err := tx.Query(ctx, `
		SELECT v.id,v.label,COALESCE((SELECT value FROM settings WHERE key='cdek.packaging_season'),'summer'),
			COALESCE(shipping_package_dimension(v.id,'package_length_cm'),0),
			COALESCE(shipping_package_dimension(v.id,'package_width_cm'),0),
			COALESCE(shipping_package_dimension(v.id,'package_height_cm'),0),
			COALESCE(variant_numeric_attribute(v.id,'package_weight_grams'),0)
		FROM product_variants v WHERE v.product_id=$1 AND v.archived_at IS NULL ORDER BY v.id FOR UPDATE`, productID)
	if err != nil {
		return nil, nil, err
	}
	variants, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (variantPackage, error) {
		var v variantPackage
		err := row.Scan(&v.id, &v.label, &v.pack.Season, &v.pack.Length, &v.pack.Width, &v.pack.Height, &v.pack.Weight)
		return v, err
	})
	if err != nil {
		return nil, nil, err
	}
	for _, v := range variants {
		links, err := editorLinkedChannels(ctx, tx, v.id, r.editorPublicationMode)
		if err != nil {
			return nil, nil, err
		}
		for _, channel := range []string{"wb", "ozon", "flowwow"} {
			link := links[channel]
			if link == "" {
				continue
			}
			issue := EditorSyncIssue{Channel: channel, VariantID: v.id, Variant: v.label}
			switch {
			case link == "!ambiguous":
				issue.Message = "Габариты упаковки не обновлены: найдено несколько связей"
			case v.pack.Length <= 0 || v.pack.Width <= 0 || v.pack.Height <= 0 || v.pack.Weight <= 0:
				issue.Message = "Габариты упаковки не обновлены: заполните длину, ширину, высоту и вес выбранной упаковки"
			case channel == "flowwow":
				issue.Message = "Габариты упаковки не обновлены: в интеграции Flowwow нет полей транспортной упаковки"
			}
			if issue.Message != "" {
				issues = append(issues, issue)
				continue
			}
			ref, err := r.queueSeasonPackaging(ctx, tx, productID, v.id, channel, link, v.pack)
			if err != nil {
				return nil, nil, err
			}
			refs = append(refs, ref)
		}
	}
	return refs, issues, nil
}

func (r *PostgresRepository) queueSeasonPackaging(ctx context.Context, tx pgx.Tx, productID, variantID int64, channel, existingID string, pack ce.Packaging) (editorSyncPublication, error) {
	mode := r.editorPublicationMode
	req := ce.Request{VariantID: variantID, ProductID: productID, Action: "update", ExistingID: existingID, Packaging: pack, PackagingOnly: true}
	raw, err := json.Marshal(req)
	if err != nil {
		return editorSyncPublication{}, err
	}
	var previous struct {
		mode, status string
		pending      []byte
	}
	err = tx.QueryRow(ctx, `SELECT execution_mode,status,pending_payload FROM catalog_editor_publications
		WHERE variant_id=$1 AND channel=$2 FOR UPDATE`, variantID, channel).Scan(&previous.mode, &previous.status, &previous.pending)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return editorSyncPublication{}, err
	}
	keepCurrent := previous.mode == mode && (previous.status == "queued" || previous.status == "processing" || previous.status == "prepared" || previous.status == "needs_attention")
	if keepCurrent && previous.pending != nil {
		// Preserve any newer card save that is already waiting behind a vendor write.
		var pending map[string]json.RawMessage
		if err = json.Unmarshal(previous.pending, &pending); err != nil {
			return editorSyncPublication{}, err
		}
		pending["packaging"], _ = json.Marshal(pack)
		raw, err = json.Marshal(pending)
		if err != nil {
			return editorSyncPublication{}, err
		}
	}
	ref := editorSyncPublication{VariantID: variantID, Channel: channel, Fingerprint: editorPublicationFingerprint(channel, raw)}
	if keepCurrent {
		_, err = tx.Exec(ctx, `UPDATE catalog_editor_publications SET pending_payload=$3,pending_fingerprint=$4,updated_at=NOW()
			WHERE variant_id=$1 AND channel=$2 AND fingerprint<>$4`, variantID, channel, raw, ref.Fingerprint)
		return ref, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO catalog_editor_publications(variant_id,channel,execution_mode,fingerprint,payload,status,message)
		VALUES($1,$2,$3,$4,$5,'prepared','Подготовлено обновление габаритов упаковки')
		ON CONFLICT (variant_id,channel) DO UPDATE
			SET execution_mode=EXCLUDED.execution_mode,fingerprint=EXCLUDED.fingerprint,payload=EXCLUDED.payload,
				status='prepared',message=EXCLUDED.message,progress='{}',pending_payload=NULL,pending_fingerprint=NULL,
				next_attempt_at=NOW(),lease_until=NULL,updated_at=NOW()`, variantID, channel, mode, ref.Fingerprint, raw)
	return ref, err
}
