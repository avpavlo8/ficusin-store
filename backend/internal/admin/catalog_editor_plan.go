package admin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	urlpkg "net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"github.com/avpavlo8/ficusin-store/backend/internal/integration"
	"github.com/avpavlo8/ficusin-store/backend/internal/money"
	"github.com/avpavlo8/ficusin-store/backend/internal/procurement"
	"github.com/jackc/pgx/v5"
)

func editorSabyName(name string, attributes map[string]any) string {
	name = strings.TrimSpace(name)
	if pot := attributes["pot_diameter_cm"]; pot != nil {
		return catalogeditor.SabyVariantName(name, fmt.Sprint(pot))
	}
	return name
}

type EditorCategory = catalogeditor.Category
type EditorChannel = catalogeditor.Channel
type EditorMarketplace = catalogeditor.Marketplace
type EditorSaby = catalogeditor.Saby
type EditorOrderedPhoto struct {
	URL             string `json:"url"`
	MarketplaceOnly bool   `json:"marketplaceOnly"`
}

// Fail closed if a client omits the visibility choice on a shared photo.
func (photo *EditorOrderedPhoto) UnmarshalJSON(data []byte) error {
	var wire struct {
		URL             string `json:"url"`
		MarketplaceOnly *bool  `json:"marketplaceOnly"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	if wire.MarketplaceOnly == nil {
		return fmt.Errorf("%w: укажите видимость фотографии на сайте", ErrInvalidInput)
	}
	photo.URL, photo.MarketplaceOnly = wire.URL, *wire.MarketplaceOnly
	return nil
}

type EditorVariantPlan struct {
	VariantPhotosOnly  bool                  `json:"variantPhotosOnly,omitempty"`
	PhotoCovers        map[string]string     `json:"photoCovers,omitempty"`
	PhotoOrder         *[]EditorOrderedPhoto `json:"photoOrder,omitempty"`
	PreserveGalleries  []string              `json:"preserveGalleries,omitempty"`
	retiredSabyLink    bool
	verifySabyLinkOnly bool                          // A procurement draft may claim an existing accounting identity without editing its content.
	wbInitialPrice     *catalogeditor.WBInitialPrice // Set only by the server after checking the price approval.
	ArticleSelections  map[string]string             `json:"articleSelections,omitempty"`
	PriceSyncExcluded  []string                      `json:"priceSyncExcluded,omitempty"`
	PriceMode          string                        `json:"priceMode,omitempty"`
	Flowwow            EditorChannel                 `json:"flowwow"`
	VariantID          int64                         `json:"variantId"`
	Saby               EditorSaby                    `json:"saby"`
	Marketplace        EditorMarketplace             `json:"marketplace"`
	OzonPrice          string                        `json:"ozonPrice"`
	WBPrice            string                        `json:"wbPrice"`
}

func (v EditorVariantPlan) selectsNewArticle(channel string, ch EditorChannel) bool {
	return ch.CreatesConfirmedArticle() && v.ArticleSelections[channel] == "new:"+ch.ConfirmedNewArticle
}

// A retained external identity is still used by stock and order history after
// a manager clears this destination in the editor.
func (v EditorVariantPlan) PublicationPaused(channel string) bool {
	switch channel {
	case "wb":
		return v.Marketplace.WB.PublicationPaused
	case "ozon":
		return v.Marketplace.Ozon.PublicationPaused
	case "flowwow":
		return v.Flowwow.PublicationPaused
	default:
		return false
	}
}

type EditorPlan struct {
	Variants []EditorVariantPlan `json:"variants"`
}
type EditorPublication struct {
	CanCheckCurrent      bool                    `json:"canCheckCurrent,omitempty"`
	Stage                string                  `json:"stage,omitempty"`
	SentPhotos           []string                `json:"sentPhotos,omitempty"`
	CanRestorePhotoOrder bool                    `json:"canRestorePhotoOrder,omitempty"`
	CanRetryRead         bool                    `json:"canRetryRead,omitempty"`
	ExternalIDs          catalogeditor.RemoteIDs `json:"externalIds"`
	ExecutionMode        string                  `json:"executionMode"`
	VariantID            int64                   `json:"variantId"`
	Channel              string                  `json:"channel"`
	Status               string                  `json:"status"`
	Message              string                  `json:"message"`
}
type EditorPlanView struct {
	PriceChecks        map[int64]map[string]MarketplacePriceObservation `json:"priceChecks,omitempty"`
	PriceCheckMessages map[int64]map[string]string                      `json:"priceCheckMessages,omitempty"`
	ArticleCandidates  map[int64]map[string][]string                    `json:"articleCandidates,omitempty"`
	Articles           map[int64]map[string]string                      `json:"articles"`
	SabyLinks          map[int64]EditorSabyLink                         `json:"sabyLinks"`
	Links              map[int64]map[string]string                      `json:"links"`
	Config             EditorPlan                                       `json:"config"`
	Publications       []EditorPublication                              `json:"publications"`
	Barcodes           map[int64]string                                 `json:"barcodes"`
	PublicationMode    string                                           `json:"publicationMode"`
}

func (r *PostgresRepository) ReadEditorPlan(ctx context.Context, productID int64) (EditorPlanView, error) {
	view := EditorPlanView{Articles: map[int64]map[string]string{}, Config: EditorPlan{Variants: []EditorVariantPlan{}}, Publications: []EditorPublication{}, Barcodes: map[int64]string{}, PublicationMode: r.editorPublicationMode, Links: map[int64]map[string]string{}}
	var err error
	err = r.pool.QueryRow(ctx, `SELECT COALESCE(jsonb_object_agg(variant_id,messages),'{}'),COALESCE(jsonb_object_agg(variant_id,checks),'{}') FROM (
 SELECT c.variant_id,jsonb_object_agg(c.channel,c.message) FILTER (WHERE c.message<>'') messages,jsonb_object_agg(c.channel,
   CASE WHEN EXISTS (SELECT 1 FROM catalog_editor_price_publications j
      WHERE j.variant_id=c.variant_id AND j.channel=c.channel AND j.execution_mode=$2 AND j.status='needs_attention')
   THEN c.observation||'{"status":"needs_attention"}'::jsonb ELSE c.observation END) checks FROM marketplace_price_checks c
 JOIN product_variants v ON v.id=c.variant_id WHERE v.product_id=$1 AND (c.message<>'' OR c.observation<>'{}'::jsonb) AND marketplace_price_auto_enabled(v.id,c.channel)
 GROUP BY c.variant_id) checks`, productID, r.editorPublicationMode).Scan(&view.PriceCheckMessages, &view.PriceChecks)
	if err != nil {
		return view, err
	}
	view.SabyLinks, err = r.readEditorSabyLinks(ctx, productID)
	if err != nil {
		return view, err
	}
	err = r.pool.QueryRow(ctx, `SELECT config FROM catalog_editor_plans WHERE product_id=$1`, productID).Scan(&view.Config)
	if err != nil && err != pgx.ErrNoRows {
		return view, err
	}
	for i := range view.Config.Variants {
		view.Config.Variants[i].markMarketplaceCovers()
	}
	// Diagnose old stopped jobs from their stored data. Opening the editor
	// must never lease a job or send a request to the channel.
	const legacySabyMessage = "Подтверждение подготовленного сохранения СБИС не совпало. Запрос не отправлен."
	rows, err := r.pool.Query(ctx, `SELECT variant_id,channel,
        CASE WHEN blocked_price THEN 'blocked' ELSE status END,
        CASE WHEN blocked_price THEN 'Обмен остановлен до проверки цены площадки' ELSE message END,ids,execution_mode,
		CASE WHEN inspect THEN payload END, CASE WHEN inspect THEN progress END, remote, offer,
		COALESCE(progress->>'stage',''),
		CASE WHEN channel IN ('wb','flowwow') THEN progress->'photoWrite' END, pending_payload IS NOT NULL,
		CASE WHEN channel IN ('flowwow','wb') AND inspect THEN pending_payload END,
		CASE WHEN channel IN ('flowwow','wb') AND inspect THEN COALESCE(pending_fingerprint,'') ELSE '' END
	FROM (
		SELECT p.*, p.status IN ('prepared','queued') AND EXISTS (
            SELECT 1 FROM catalog_editor_price_publications j
            WHERE j.variant_id=p.variant_id AND j.channel=p.channel AND j.execution_mode=p.execution_mode
             AND j.status='needs_attention' AND (COALESCE(j.payload#>>'{price,afterContent}','false')<>'true'
               OR j.progress->>'stage'='price-verify')) AS blocked_price, COALESCE(p.progress->'ids','{}'::jsonb) AS ids,
			(p.channel IN ('wb','ozon') AND p.status='failed' AND COALESCE(p.progress->>'stage','')='' OR p.channel='saby' AND p.status='needs_attention' AND p.message=$2 OR p.channel='flowwow' AND (p.status='failed' OR p.status IN ('queued','needs_attention') AND (p.progress->>'stage' IN ('verify','update','check-current-gallery','gallery-conflict') OR p.status='needs_attention' AND p.progress->>'stage'='gallery-conflict' AND p.pending_payload IS NULL AND p.message=$3)) OR p.channel='wb' AND (p.status='needs_attention' OR p.status='failed' AND p.progress->>'stage' IN ('wb-linked-gallery-readback','check-current-gallery','media'))) AS inspect, COALESCE(l.remote_id,'') AS remote, COALESCE(l.offer_id,'') AS offer
		FROM catalog_editor_publications p JOIN product_variants v ON v.id=p.variant_id
        LEFT JOIN catalog_editor_remote_links l USING(variant_id,channel,execution_mode)
		WHERE v.product_id=$1 AND v.archived_at IS NULL
	) pub ORDER BY variant_id,channel`, productID, legacySabyMessage, catalogeditor.FlowwowUnknownCover)
	if err != nil {
		return view, err
	}
	type lookupReceipt struct {
		raw      []byte
		progress catalogeditor.Progress
	}
	lookups := map[int]lookupReceipt{}
	for rows.Next() {
		var p EditorPublication
		var payload, progress []byte
		var remote, offer string
		var pending bool
		var flowwowPending []byte
		var flowwowHash string
		if err = rows.Scan(&p.VariantID, &p.Channel, &p.Status, &p.Message, &p.ExternalIDs, &p.ExecutionMode, &payload, &progress, &remote, &offer, &p.Stage, &p.SentPhotos, &pending, &flowwowPending, &flowwowHash); err != nil {
			rows.Close()
			return view, err
		}
		if !pending && p.Status == "failed" && p.ExecutionMode == r.editorPublicationMode && failedInitialLookup(p.Channel, p.Message) && len(payload) > 0 {
			var receipt catalogeditor.Progress
			if json.Unmarshal(progress, &receipt) == nil {
				lookups[len(view.Publications)] = lookupReceipt{payload, receipt}
			}
		}
		if p.Channel != "saby" && p.ExecutionMode == r.editorPublicationMode && len(payload) > 0 {
			var receipt catalogeditor.Progress
			if json.Unmarshal(progress, &receipt) == nil {
				p.CanCheckCurrent = !pending && currentGalleryCheck(productID, p.VariantID, p.Channel, p.Status, p.Message, remote, offer, payload, receipt)
				if p.Channel == "wb" && !p.CanCheckCurrent {
					_, p.CanCheckCurrent = wbCurrentUpdate(productID, p.VariantID, p.Status, p.Message, remote, offer, payload, flowwowPending, flowwowHash, receipt)
				}
				if p.Channel == "wb" && canCheckWBPlan(productID, p.VariantID, p.Status, p.Message, remote, offer, payload, flowwowPending, flowwowHash, receipt) {
					for _, v := range view.Config.Variants {
						if v.VariantID == p.VariantID && v.PhotoOrder == nil && catalogeditor.MatchesWBPlan(v.Marketplace.WB, receipt.IDs) {
							p.CanCheckCurrent = true
						}
					}
				}
				if pending && p.Channel == "flowwow" {
					p.CanCheckCurrent = canCheckPendingFlowwow(productID, p.VariantID, p.Status, p.Message, remote, offer, payload, flowwowPending, flowwowHash, receipt)
				}
				if !pending && p.Channel == "flowwow" {
					p.CanRestorePhotoOrder = canRestoreFlowwowPhotoOrder(productID, p.VariantID, p.Status, p.Message, remote, offer, payload, receipt)
				}
				if !pending || (p.Message != catalogeditor.WBVideoProtected && !flowwowSellerCorrection(p.Message) && receipt.Stage != catalogeditor.FlowwowRetryObservedGallery) {
					_, p.CanRetryRead = linkedReadRetry(productID, p.VariantID, p.Channel, p.Status, p.Message, remote, offer, payload, receipt)
				}
			}
		}
		// During creation the verified draft may have a remote link before
		// the final Saby ID is promoted to the variant.
		if p.Channel == "saby" && p.ExecutionMode == "live" && p.ExecutionMode == r.editorPublicationMode &&
			p.Status == "needs_attention" && (p.Stage == "media-unknown" || p.Stage == "saby-check-media" || p.Stage == "verify") &&
			view.SabyLinks[p.VariantID].ID == "" && remote != "" && offer != "" &&
			p.ExternalIDs.ProductID == remote && p.ExternalIDs.OfferID == offer && p.ExternalIDs.UUID != "" {
			p.CanRetryRead = true
		}
		if p.Channel == "saby" && len(payload) > 0 {
			if problem := integration.StoredSabySaveProblem(payload, progress, r.editorSabyPriceListID); problem != "" {
				p.Message = problem
			}
		}
		view.Publications = append(view.Publications, p)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return view, err
	}
	rows, err = r.pool.Query(ctx, `SELECT id,generated_barcode FROM product_variants WHERE product_id=$1 AND archived_at IS NULL AND generated_barcode IS NOT NULL`, productID)
	if err != nil {
		return view, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var code string
		if err = rows.Scan(&id, &code); err != nil {
			return view, err
		}
		view.Barcodes[id] = code
	}
	if err = rows.Err(); err != nil {
		return view, err
	}
	rows.Close()
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return view, err
	}
	defer tx.Rollback(ctx)
	ids, err := tx.Query(ctx, `SELECT id FROM product_variants WHERE product_id=$1 AND archived_at IS NULL`, productID)
	if err != nil {
		return view, err
	}
	variants := []int64{}
	for ids.Next() {
		var id int64
		if err = ids.Scan(&id); err != nil {
			ids.Close()
			return view, err
		}
		variants = append(variants, id)
	}
	err = ids.Err()
	ids.Close()
	if err != nil {
		return view, err
	}
	for _, id := range variants {
		links, e := editorLinkedChannels(ctx, tx, id, r.editorPublicationMode)
		if e != nil {
			return view, e
		}
		for index, saved := range lookups {
			entry := &view.Publications[index]
			if entry.VariantID == id {
				entry.CanRetryRead = retryInitialLookup(productID, id, entry.Channel, links[entry.Channel], saved.raw, saved.progress)
			}
		}
		view.Links[id] = links
		articles := map[string]string{}
		for _, channel := range []string{"wb", "ozon"} {
			if links[channel] == "!ambiguous" {
				var wb, ozon []string
				if err := tx.QueryRow(ctx, `SELECT wb_articles,ozon_articles FROM canonical_product_directory WHERE variant_id=$1`, id).Scan(&wb, &ozon); err != nil {
					return view, err
				}
				if view.ArticleCandidates == nil {
					view.ArticleCandidates = map[int64]map[string][]string{}
				}
				if view.ArticleCandidates[id] == nil {
					view.ArticleCandidates[id] = map[string][]string{}
				}
				if channel == "ozon" {
					view.ArticleCandidates[id][channel] = ozon
				} else {
					view.ArticleCandidates[id][channel] = wb
				}
				continue
			}
			if links[channel] == "" {
				continue
			}
			article, err := editorLinkedArticle(ctx, tx, id, channel, r.editorPublicationMode)
			if err != nil {
				return view, err
			}
			if article != "" {
				articles[channel] = article
			}
		}
		view.Articles[id] = articles
	}
	view.Config.Variants = slices.DeleteFunc(view.Config.Variants, func(v EditorVariantPlan) bool {
		_, active := view.Links[v.VariantID]
		return !active
	})
	return view, nil
}
func ValidateEditorPlan(plan EditorPlan, submit bool) error {
	if len(plan.Variants) > 100 {
		return editorInvalid("plan_limit", "Допускается до 100 вариантов в настройках площадок.")
	}
	seen := map[int64]bool{}
	for _, v := range plan.Variants {
		if v.VariantID <= 0 || seen[v.VariantID] {
			return fmt.Errorf("%w: проверьте варианты товара", ErrInvalidInput)
		}
		seen[v.VariantID] = true
		for _, channel := range v.PriceSyncExcluded {
			if channel != "wb" && channel != "ozon" && channel != "flowwow" {
				return editorInvalid("price_sync_channel", "Проверьте список площадок, исключённых из синхронизации цен.")
			}
		}
		if v.PhotoOrder != nil {
			if len(*v.PhotoOrder) > 500 {
				return fmt.Errorf("%w: допускается до 500 фотографий размера", ErrInvalidInput)
			}
			if err := validateEditorPhotoURLs(editorOrderedURLs(v.PhotoOrder, false)); err != nil {
				return err
			}
		}
		if v.PriceMode != "" && v.PriceMode != "auto" && v.PriceMode != "manual" {
			return editorInvalid("price_mode", "Выберите ручной или автоматический режим цены.")
		}
		for _, mode := range []string{v.Saby.Mode, v.Marketplace.Ozon.Mode, v.Marketplace.WB.Mode, v.Flowwow.Mode} {

			if mode != "" && mode != "create" && mode != "link" {
				return editorInvalid("link_mode", "Выберите создание карточки или привязку существующей.")
			}
		}
		for channel, cover := range v.PhotoCovers {
			if channel != "ozon" && channel != "wb" && !(channel == "flowwow" && v.VariantPhotosOnly && v.PhotoOrder != nil) {
				return fmt.Errorf("%w: выбор обложки недоступен для %s", ErrInvalidInput, channel)
			}
			gallery := v.publicationGallery(channel, *v.galleryChannel(channel))
			if cover == "" || gallery == nil || !slices.Contains(*gallery, cover) {
				return fmt.Errorf("%w: выберите обложку %s из текущей галереи размера", ErrInvalidInput, channel)
			}
		}
		for _, channel := range v.PreserveGalleries {
			if !excludesSiteCover(channel) {
				return editorInvalid("preserve_gallery", "Проверьте список площадок для сохранения текущих фотографий.")
			}
		}
		for channel, ch := range map[string]EditorChannel{"ozon": v.Marketplace.Ozon, "wb": v.Marketplace.WB, "flowwow": v.Flowwow} {
			if slices.Contains(v.PreserveGalleries, channel) {
				continue
			}
			if v.PhotoOrder != nil && !ch.Enabled {
				continue
			}
			hadSavedOzonGallery := channel == "ozon" && ch.Gallery != nil && len(*ch.Gallery) > 0
			ch.Gallery = v.publicationGallery(channel, ch)
			if hadSavedOzonGallery && ch.Gallery != nil && len(*ch.Gallery) == 0 {
				continue
			}
			if channel == "flowwow" && v.VariantPhotosOnly && v.PhotoOrder != nil && ch.Gallery != nil && len(*ch.Gallery) == 0 {
				// An existing card can keep its photos when no visible shot remains.
				continue
			}
			if excludesSiteCover(channel) && v.PhotoOrder != nil && len(*v.PhotoOrder) > 0 && ch.Gallery != nil && len(*ch.Gallery) == 0 {
				// The save transaction distinguishes a new card from an existing link.
				continue
			}
			if err := validateEditorChannelGallery(channel, ch); err != nil {
				return err
			}
		}
		if submit && v.Flowwow.Enabled {
			if v.Flowwow.Mode == "link" && strings.TrimSpace(v.Flowwow.ExistingID) == "" {
				return fmt.Errorf("%w: укажите ID карточки Flowwow", ErrInvalidInput)
			}
			if v.Flowwow.Mode != "link" && v.Flowwow.Category.ID == "" {
				return fmt.Errorf("%w: выберите подкатегорию Flowwow", ErrInvalidInput)
			}
		}
		if v.Marketplace.Units < 0 {
			return editorInvalid("negative_units", "Количество единиц товара не может быть отрицательным.")
		}
		if !submit {
			continue
		}
		for name, ch := range map[string]EditorChannel{"Ozon": v.Marketplace.Ozon, "Wildberries": v.Marketplace.WB} {
			if !ch.Enabled {
				continue
			}

			if ch.Mode == "link" {
				if strings.TrimSpace(ch.ExistingID) == "" {
					return fmt.Errorf("%w: укажите артикул существующего товара %s", ErrInvalidInput, name)
				}
				continue
			}
			if name == "Ozon" && ch.Category.TypeID <= 0 {
				return fmt.Errorf("%w: выберите тип товара Ozon", ErrInvalidInput)
			}
			if ch.Category.ID == "" {
				return fmt.Errorf("%w: выберите категорию %s", ErrInvalidInput, name)
			}
			m := v.Marketplace
			if name == "Ozon" && (strings.TrimSpace(m.Model) == "" || m.Units < 1) {
				return fmt.Errorf("%w: укажите название модели и количество единиц для Ozon", ErrInvalidInput)
			}

			if name == "Wildberries" {
				if m.SellerArticle("wb") == "" {
					return fmt.Errorf("%w: заполните артикул Wildberries", ErrInvalidInput)
				}
				continue // WB brand is optional and its subject schema controls TN VED.
			}
			if m.SellerArticle("ozon") == "" || strings.TrimSpace(m.Brand) == "" || strings.TrimSpace(m.TNVED) == "" {
				return fmt.Errorf("%w: заполните артикул, бренд и ТН ВЭД для %s", ErrInvalidInput, name)
			}
		}
	}
	return nil
}
func (r *PostgresRepository) SaveEditorPlan(ctx context.Context, actor Actor, productID int64, plan EditorPlan, submit bool) (EditorPlanView, error) {
	return r.saveEditorPlanWithCodes(ctx, actor, productID, plan, submit, nil)
}

func (r *PostgresRepository) saveEditorPlanWithCodes(ctx context.Context, actor Actor, productID int64, plan EditorPlan, submit bool, hits []editorSabyHit) (EditorPlanView, error) {
	if !Can(actor.Role, PermissionProductsManage) {
		return EditorPlanView{}, ErrForbidden
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return EditorPlanView{}, err
	}
	defer tx.Rollback(ctx)
	if err := checkEditorRevision(ctx, tx, actor.EditorRevision, productID, false); err != nil {
		return EditorPlanView{}, err
	}
	if submit {
		if hits == nil {
			fresh, e := r.refreshEditorCodes(ctx, tx, &plan)
			if e != nil {
				return EditorPlanView{}, e
			}
			if len(fresh) > 0 {
				return r.saveEditorPlanWithCodes(ctx, actor, productID, plan, submit, fresh)
			}
		} else if err = applyEditorCodes(ctx, tx, hits); err != nil {
			return EditorPlanView{}, err
		}
	}
	if err = r.saveEditorPlanTx(ctx, tx, actor, productID, plan, submit, false); err != nil {
		return EditorPlanView{}, err
	}
	if err = commitEditorRevision(ctx, tx, actor.EditorRevision); err != nil {
		return EditorPlanView{}, err
	}
	return r.ReadEditorPlan(ctx, productID)
}

func (r *PostgresRepository) saveEditorPlanTx(ctx context.Context, tx pgx.Tx, actor Actor, productID int64, plan EditorPlan, submit, resumeFailed bool) error {
	plan = canonicalEditableEditorPlan(plan)
	mode := r.editorPublicationMode
	if mode != "live" && mode != "mock" {
		mode = "disabled"
	}
	var err error
	var sharedName, sharedDescription string
	if err = tx.QueryRow(ctx, `SELECT name,description FROM products WHERE id=$1 FOR UPDATE`, productID).Scan(&sharedName, &sharedDescription); err != nil {
		return err
	}
	var stored EditorPlan
	if err := tx.QueryRow(ctx, `SELECT config FROM catalog_editor_plans WHERE product_id=$1`, productID).Scan(&stored); err != nil && err != pgx.ErrNoRows {
		return err
	}
	for i := range plan.Variants {
		v := &plan.Variants[i]
		for _, channel := range v.PreserveGalleries {
			if !excludesSiteCover(channel) {
				return editorInvalid("preserve_gallery", "Проверьте список площадок для сохранения текущих фотографий.")
			}
			ch := v.galleryChannel(channel)
			ch.Gallery, ch.GalleryBase = nil, nil
		}
	}
	inheritEditorChannelGalleries(&plan, stored)
	for i := range plan.Variants {
		plan.Variants[i].markMarketplaceCovers()
	}
	if err := ValidateEditorPlan(plan, false); err != nil {
		return err
	}
	for _, v := range plan.Variants {
		var productName, description string
		if err = tx.QueryRow(ctx, `SELECT COALESCE(content_overrides->>'name',$2),COALESCE(content_overrides->>'description',$3) FROM product_variants WHERE id=$1 AND product_id=$4`, v.VariantID, sharedName, sharedDescription, productID).Scan(&productName, &description); err != nil {
			return err
		}
		var sabyID, sku, sizeLabel string
		var price int64
		var attrs map[string]any
		if err = tx.QueryRow(ctx, `SELECT COALESCE(saby_id,''),sku,base_price_minor,label,COALESCE((SELECT jsonb_object_agg(d.code,a.value) FROM variant_attribute_values a JOIN attribute_definitions d ON d.id=a.attribute_id WHERE a.variant_id=v.id),'{}'::jsonb) FROM product_variants v WHERE id=$1 AND product_id=$2 FOR UPDATE`, v.VariantID, productID).Scan(&sabyID, &sku, &price, &sizeLabel, &attrs); err != nil {
			return fmt.Errorf("%w: вариант не принадлежит карточке", ErrInvalidInput)
		}
		if err := excludeEditorMarketplaceCovers(ctx, tx, productID, v, r.editorSiteURL); err != nil {
			return err
		}
		if v.PhotoOrder != nil {
			if err := retainMarketplaceGalleryUploads(ctx, tx, actor, productID, editorOrderedURLs(v.PhotoOrder, false)); err != nil {
				return err
			}
			if err := checkEditorPhotoProjection(ctx, tx, productID, v, r.editorSiteURL); err != nil {
				return err
			}
		}
		for _, ch := range []EditorChannel{v.Marketplace.Ozon, v.Marketplace.WB, v.Flowwow} {
			if v.PhotoOrder == nil && ch.Gallery != nil {
				if err := retainMarketplaceGalleryUploads(ctx, tx, actor, productID, *ch.Gallery); err != nil {
					return err
				}
			}
		}
		if submit {
			if err = catalogeditor.GuardContentPriceConflict(ctx, tx, v.VariantID, mode); err != nil {
				return fmt.Errorf("%w: %v", ErrInvalidInput, err)
			}
		}
		linked, err := editorLinkedChannels(ctx, tx, v.VariantID, r.editorPublicationMode)
		if err != nil {
			return err
		}
		replacing := map[string]bool{}
		for channel, ch := range map[string]EditorChannel{"wb": v.Marketplace.WB, "ozon": v.Marketplace.Ozon} {
			if ch.StaleLinkID != "" && (channel != "wb" || !ch.ReplaceLink || ch.Article == nil || linked[channel] != ch.StaleLinkID) {
				return fmt.Errorf("%w: связь площадки изменилась; откройте карточку заново", ErrInvalidInput)
			}
			if linked[channel] == "!ambiguous" || !ch.ReplaceLink || ch.Article == nil {
				continue
			}
			if strings.TrimSpace(*ch.Article) == "" {
				return fmt.Errorf("%w: укажите артикул продавца %s", ErrInvalidInput, channel)
			}
			article, err := editorLinkedArticle(ctx, tx, v.VariantID, channel, r.editorPublicationMode)
			if err != nil {
				return err
			}
			replacing[channel] = article != strings.TrimSpace(*ch.Article)
			if channel == "wb" && ch.StaleLinkID != "" {
				if submit && !resumeFailed {
					return fmt.Errorf("%w: подтвердите цену восстановления через сохранение редактора", ErrInvalidInput)
				}
				if _, err := strconv.ParseUint(ch.StaleLinkID, 10, 64); err != nil || ch.StaleLinkID != linked[channel] || article != strings.TrimSpace(*ch.Article) {
					return fmt.Errorf("%w: связь Wildberries изменилась; откройте карточку заново", ErrInvalidInput)
				}
				replacing[channel] = true
			}
		}
		if ch := v.Flowwow; ch.ReplaceLink && ch.Article != nil {
			replacing["flowwow"] = linked["flowwow"] != "" && linked["flowwow"] != strings.TrimSpace(*ch.Article)
		}
		// If a seller reused an article, the ID chosen by the manager must win
		// over an older receipt for the same offer. Recheck it through link.
		for channel, ch := range map[string]EditorChannel{"wb": v.Marketplace.WB, "ozon": v.Marketplace.Ozon, "flowwow": v.Flowwow} {
			if linked[channel] == "!ambiguous" || linked[channel] == "" || ch.Mode != "link" || ch.Article == nil || *ch.Article == "" {
				continue
			}
			target := ch.ExistingID
			if channel == "ozon" {
				var stable bool
				target, stable = strings.CutPrefix(target, "id:")
				if !stable {
					continue
				}
			}
			if id, e := strconv.ParseInt(target, 10, 64); e != nil || id <= 0 {
				continue
			}
			var current string
			if err := tx.QueryRow(ctx, `SELECT COALESCE((SELECT remote_id FROM catalog_editor_remote_links WHERE variant_id=$1 AND channel=$2 AND execution_mode=$3),'')`, v.VariantID, channel, r.editorPublicationMode).Scan(&current); err != nil {
				return err
			}
			if current != target {
				replacing[channel] = true
			}
		}
		validation := v
		if linked["wb"] == "" && validation.Marketplace.WB.Mode == "link" {
			validation.Marketplace.WB.Enabled = true
		}
		if linked["ozon"] == "" && validation.Marketplace.Ozon.Mode == "link" {
			validation.Marketplace.Ozon.Enabled = true
		}
		if linked["wb"] != "" {
			validation.Marketplace.WB.Enabled = v.Marketplace.WB.Enabled && replacing["wb"] || v.Marketplace.WB.StaleLinkID != "" || linked["wb"] == "!ambiguous" && v.selectsNewArticle("wb", v.Marketplace.WB)
		}
		if linked["ozon"] != "" {
			validation.Marketplace.Ozon.Enabled = v.Marketplace.Ozon.Enabled && replacing["ozon"] || linked["ozon"] == "!ambiguous" && v.selectsNewArticle("ozon", v.Marketplace.Ozon)
		}
		// A replacement can resolve to an existing Flowwow card, whose category
		// is then authoritative. The adapter requires a category before creating.
		if linked["flowwow"] != "" && !replacing["flowwow"] {
			validation.Flowwow.Enabled = false
		}
		if replacing["flowwow"] && v.Flowwow.Mode != "link" && v.Flowwow.Category.ID == "" {
			validation.Flowwow.Enabled = false
		}
		if err = ValidateEditorPlan(EditorPlan{Variants: []EditorVariantPlan{validation}}, true); err != nil {
			return fmt.Errorf("размер %s: %w", sizeLabel, err)
		}
		var packaging catalogeditor.Packaging
		if submit || validation.Flowwow.Enabled && validation.Flowwow.Mode != "link" {
			if err = tx.QueryRow(ctx, `SELECT COALESCE((SELECT value FROM settings WHERE key='cdek.packaging_season'),'summer'),COALESCE(shipping_package_dimension($1,'package_length_cm'),0),COALESCE(shipping_package_dimension($1,'package_width_cm'),0),COALESCE(shipping_package_dimension($1,'package_height_cm'),0),COALESCE(variant_numeric_attribute($1,'package_weight_grams'),0)`, v.VariantID).Scan(&packaging.Season, &packaging.Length, &packaging.Width, &packaging.Height, &packaging.Weight); err != nil {
				return err
			}
		}
		content := catalogeditor.Request{Packaging: packaging, Name: productName, Description: description, Marketplace: v.Marketplace, SiteAttributes: attrs}
		if err = validateEditorDictionaries(ctx, tx, validation, r.editorPublicationMode, content, submit); err != nil {
			return fmt.Errorf("размер %s: %w", sizeLabel, err)
		}
		if validation.Flowwow.Enabled && validation.Flowwow.Mode != "link" {
			if err = r.validateFlowwowCreation(ctx, tx, productID, validation, content); err != nil {
				return fmt.Errorf("размер %s: %w", sizeLabel, err)
			}
		}
		for channel, ch := range map[string]EditorChannel{"wb": v.Marketplace.WB, "ozon": v.Marketplace.Ozon, "flowwow": v.Flowwow} {
			activeLink := ch.Mode == "link" || linked[channel] != "" && linked[channel] != "!ambiguous" && !replacing[channel]
			if !ch.PublicationPaused && activeLink {
				if err := r.validateLinkedRequiredEdits(ctx, tx, channel, ch, attrs); err != nil {
					return fmt.Errorf("размер %s: %w", sizeLabel, err)
				}
			}
		}
		if !submit {
			continue
		}

		if !v.retiredSabyLink && v.Saby.Mode == "link" {
			code := strings.TrimSpace(v.Saby.ExistingCode)
			if code == "" {
				return fmt.Errorf("%w: укажите код существующего товара СБИС", ErrInvalidInput)
			}
			var id string
			var matches int
			if err = tx.QueryRow(ctx, `SELECT count(*),coalesce(min(saby_id),'') FROM saby_nomenclature
   WHERE lower(code)=lower($1) AND missing_since IS NULL`, code).Scan(&matches, &id); err != nil {
				return err
			}
			if matches > 1 {
				return fmt.Errorf("%w: найдено несколько записей с этим кодом СБИС", ErrInvalidInput)
			}
			if sabyID != "" && id != sabyID {
				// Older variants may keep a numeric ID while their current mirror uses
				// an explicit alias. Never let a retired code override a current exact ID.
				var same bool
				if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM product_external_ids e
    WHERE e.product_id=$1 AND e.variant_id=$2 AND provider='saby' AND id_type='code' AND status='active' AND lower(external_id)=lower($3))
    AND NOT EXISTS(SELECT 1 FROM saby_nomenclature WHERE saby_id=$4 AND missing_since IS NULL)
    AND ($5='' OR EXISTS(SELECT 1 FROM saby_nomenclature n WHERE n.saby_id=$5 AND
     ($4=ANY(n.external_ids) OR EXISTS(SELECT 1 FROM product_external_ids a WHERE a.variant_id=$2 AND
     a.provider='saby' AND a.status='active' AND a.id_type IN ('id','alias') AND
     (a.external_id=n.saby_id OR a.external_id=ANY(n.external_ids))))))`, productID, v.VariantID, code, sabyID, id).Scan(&same); err != nil {
					return err
				}
				if same {
					id = sabyID
				}
			}
			if id == "" {
				return fmt.Errorf("%w: код СБИС не найден в загруженном справочнике", ErrInvalidInput)
			}

			var occupied bool
			if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM products WHERE saby_id=$1 AND id<>$3) OR EXISTS(SELECT 1 FROM product_variants WHERE saby_id=$1 AND id<>$2) OR EXISTS(SELECT 1 FROM product_external_ids WHERE provider='saby' AND id_type='id' AND external_id=$1 AND (product_id<>$3 OR variant_id IS NOT NULL AND variant_id<>$2))`, id, v.VariantID, productID).Scan(&occupied); err != nil {
				return err
			}
			if occupied || sabyID != "" && sabyID != id {
				return fmt.Errorf("%w: связь СБИС уже занята; требуется проверка перед заменой", ErrInvalidInput)
			}
			if _, err = tx.Exec(ctx, `UPDATE product_variants SET saby_id=$2 WHERE id=$1`, v.VariantID, id); err != nil {
				return err
			}
			claimed, err := tx.Exec(ctx, `INSERT INTO product_external_ids(product_id,variant_id,provider,id_type,external_id,source) VALUES($1,$2,'saby','id',$3,'manual') ON CONFLICT(provider,id_type,external_id) DO UPDATE SET variant_id=EXCLUDED.variant_id WHERE product_external_ids.product_id=EXCLUDED.product_id AND (product_external_ids.variant_id IS NULL OR product_external_ids.variant_id=EXCLUDED.variant_id)`, productID, v.VariantID, id)
			if err != nil {
				return err
			}
			if claimed.RowsAffected() != 1 {
				return fmt.Errorf("%w: связь СБИС уже занята", ErrInvalidInput)
			}
			if resumeFailed && sabyID == "" && price > 0 {
				// A manual link chosen in this card save did not exist when the site variant was saved.
				var confirmedCode string
				if err = tx.QueryRow(ctx, `SELECT code FROM saby_nomenclature WHERE saby_id=$1 AND missing_since IS NULL`, id).Scan(&confirmedCode); err != nil {
					return err
				}
				if err = stageEditorPrice(ctx, tx, actor, productID, v.VariantID, "saby", confirmedCode, price, price, nil, "explicit"); err != nil {
					return err
				}
			}
			sabyID = id
		}
		sabySelected := sabyID != "" || v.Saby.Mode == "link" || v.Saby.Category.ID != "" || v.Saby.Folder.ID != ""
		if sabySelected && sabyID == "" && (v.Saby.Category.ID == "" || v.Saby.Folder.ID == "") {
			return fmt.Errorf("%w: выберите категорию и раздел СБИС", ErrInvalidInput)
		}
		var sabyUUID string
		if !v.retiredSabyLink && sabyID != "" {
			var uuids []string
			if err = tx.QueryRow(ctx, `SELECT ARRAY(SELECT DISTINCT alias FROM (
			 SELECT external_id alias FROM product_external_ids WHERE product_id=$1 AND variant_id=$2 AND provider='saby' AND id_type='alias' AND status='active'
			 UNION SELECT unnest(external_ids) FROM saby_nomenclature WHERE saby_id=$3 AND missing_since IS NULL
			 ) candidates WHERE alias~*'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')`, productID, v.VariantID, sabyID).Scan(&uuids); err != nil {
				return err
			}
			if len(uuids) > 1 {
				return fmt.Errorf("%w: найдено несколько UUID связи СБИС; проверьте соответствие карточки", ErrInvalidInput)
			}
			if len(uuids) == 1 {
				sabyUUID = uuids[0]
			}
		}
		var barcode string
		if err = tx.QueryRow(ctx, `UPDATE product_variants SET generated_barcode=COALESCE(generated_barcode,catalog_editor_barcode()) WHERE id=$1 RETURNING generated_barcode`, v.VariantID).Scan(&barcode); err != nil {
			return err
		}
		images := []string{}
		seenImages := map[string]bool{}
		rows, e := tx.Query(ctx, `SELECT COALESCE(m.large_url,p.object_key) FROM product_media p LEFT JOIN media_mirror m ON m.source_url=p.object_key WHERE p.product_id=$1 AND (p.variant_id IS NULL OR p.variant_id=$2) ORDER BY (p.variant_id IS NULL AND p.is_primary<>0) DESC,p.is_primary DESC,p.sort_order,p.id`, productID, v.VariantID)
		if e != nil {
			return e
		}
		for rows.Next() {
			var url string
			if e = rows.Scan(&url); e != nil {
				rows.Close()
				return e
			}
			parsed, parseErr := urlpkg.Parse(url)
			if parseErr == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") && !editorVideoURL(parsed.Path) && !seenImages[url] {
				seenImages[url] = true
				images = append(images, url)
			}
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return e
		}
		_, siteCover, err := editorSitePhotosWithCover(ctx, tx, productID, v.VariantID, r.editorSiteURL, 1)
		if err != nil {
			return err
		}
		name := editorSabyName(productName, attrs)
		for channel, ch := range map[string]EditorChannel{"saby": {Enabled: sabySelected}, "ozon": v.Marketplace.Ozon, "wb": v.Marketplace.WB, "flowwow": v.Flowwow} {
			if channel == "saby" && v.retiredSabyLink || catalogeditor.SabyArchivePaused(channel, v.VariantID) {
				continue
			}
			newFromConflict := linked[channel] == "!ambiguous" && v.selectsNewArticle(channel, ch)
			if newFromConflict {
				var known bool
				if err := tx.QueryRow(ctx, `SELECT $3=ANY(CASE WHEN $2='ozon' THEN ozon_articles ELSE wb_articles END) FROM canonical_product_directory WHERE variant_id=$1`, v.VariantID, channel, ch.ConfirmedNewArticle).Scan(&known); err != nil {
					return err
				}
				if known {
					return fmt.Errorf("%w: этот артикул уже значится у размера; проверьте связь или введите новый", ErrInvalidInput)
				}
			}
			if linked[channel] == "!ambiguous" && !ch.PublicationPaused {
				if !newFromConflict && (ch.ConfirmedArticleID(channel) == "" || !ch.ReplaceLink || v.ArticleSelections[channel] != ch.ExistingID) {
					continue
				}
				replacing[channel] = true
			}
			if ch.PublicationPaused {
				// Drop follow-up payloads and cancel unclaimed writes. An already
				// claimed request retains its receipt for verification.
				if _, err = tx.Exec(ctx, `UPDATE catalog_editor_publications
 SET pending_payload=NULL,pending_fingerprint=NULL,
 status=CASE WHEN attempts=0 AND status IN ('queued','prepared') THEN 'cancelled' ELSE status END,
 message=CASE WHEN attempts=0 AND status IN ('queued','prepared') THEN 'Артикул очищен до отправки' ELSE message END,
 updated_at=now() WHERE variant_id=$1 AND channel=$2 AND execution_mode=$3
 AND (pending_payload IS NOT NULL OR (attempts=0 AND status IN ('queued','prepared')))`, v.VariantID, channel, mode); err != nil {
					return err
				}
				continue
			}
			action := "create"
			existing := linked[channel]
			if channel == "saby" {
				existing = sabyID
			}
			if newFromConflict {
				existing = ""
			} else if replacing[channel] {
				action = "resolve"
				existing = ""
				ch.Enabled = true
				if ch.Mode == "link" && ch.ExistingID != "" && ch.StaleLinkID == "" {
					action = "link"
				} else {
					if ch.StaleLinkID == "" || ch.Mode != "link" {
						ch.ExistingID = ""
					}
					ch.Mode = "create"
				}
			} else if channel == "saby" && v.verifySabyLinkOnly {
				action = "link"
			} else if existing != "" {
				action = "update"
				ch.Enabled = true
			} else if ch.Mode == "link" {
				ch.Enabled = true
				action = "link"
			}
			if !ch.Enabled {
				if _, err = tx.Exec(ctx, `UPDATE catalog_editor_publications SET status='cancelled',message='Площадка отключена до отправки',updated_at=NOW() WHERE variant_id=$1 AND channel=$2 AND status IN ('prepared','queued')`, v.VariantID, channel); err != nil {
					return err
				}
				continue
			}
			preserveGallery := slices.Contains(v.PreserveGalleries, channel)
			if preserveGallery && action != "update" {
				return fmt.Errorf("%w: сохранение галереи доступно только для связанной карточки %s", ErrInvalidInput, channel)
			}
			channelImages := images
			if preserveGallery {
				ch.Gallery, ch.GalleryBase = nil, nil
				channelImages = nil
			} else if channel == "saby" {
				channelImages, err = editorSitePhotos(ctx, tx, productID, v.VariantID, r.editorSiteURL, 0)
				if err != nil {
					return err
				}
				if action != "link" {
					ch.Gallery = &channelImages
				}
			} else {
				ch.Gallery = v.publicationGallery(channel, ch)
				if channel == "flowwow" && v.VariantPhotosOnly && v.PhotoOrder == nil {
					// Legacy channel overrides may contain hidden slides and the storefront cover.
					ch.Gallery, ch.GalleryBase = nil, nil
				}
				if excludesSiteCover(channel) || channel == "flowwow" && v.VariantPhotosOnly {
					channelImages = withoutSiteCover(channelImages, siteCover)
					if channel == "ozon" {
						channelImages = catalogeditor.OzonPhotos(channelImages)
					}
					if ch.Gallery != nil {
						eligible := withoutSiteCover(*ch.Gallery, siteCover)
						if len(eligible) == 0 && action == "update" {
							ch.Gallery, ch.GalleryBase = nil, nil
							channelImages = eligible
						} else {
							if len(eligible) == 0 {
								return fmt.Errorf("%w: добавьте фото для %s помимо главного фото сайта", ErrInvalidInput, channel)
							}
							ch.Gallery = &eligible
						}
					}
				}
				if err := validateEditorChannelGallery(channel, ch); err != nil {
					return err
				}
			}
			if channel == "wb" && action == "link" && ch.ExcludeDocuments != nil {
				ch.UpdateLinkedContent = true
			}
			if ch.Gallery != nil {
				channelImages = *ch.Gallery
				if action == "link" {
					ch.UpdateLinkedContent = true
				}
			} else if channel == "flowwow" {
				if v.VariantPhotosOnly {
					channelImages, err = editorFlowwowGallery(ctx, tx, productID, v.VariantID)
				} else {
					channelImages, err = editorSitePhotos(ctx, tx, productID, v.VariantID, "", catalogeditor.FlowwowGalleryLimit)
				}
				if err != nil {
					return err
				}
			}
			if excludesSiteCover(channel) && action == "create" && len(channelImages) == 0 {
				return fmt.Errorf("%w: добавьте фото для %s помимо главного фото сайта", ErrInvalidInput, channel)
			}
			if channel != "saby" && (action == "create" || channel == "wb" && ch.StaleLinkID != "" && ch.ExistingID == "") {
				if price <= 0 || len(channelImages) == 0 {
					return fmt.Errorf("%w: для площадки нужны цена и фото", ErrInvalidInput)
				}
			}
			// An atomic save takes automatic prices from its confirmed server preview.
			// Unopened variants may have no browser estimate. Manual Ozon and the
			// standalone plan API still stage their explicit drafts.
			stageDraft := !resumeFailed || channel == "ozon" && v.PriceMode != "auto"
			if existing != "" && (channel == "wb" || channel == "ozon") && stageDraft {
				text := v.WBPrice
				if channel == "ozon" {
					text = v.OzonPrice
				}
				value, e := strconv.ParseFloat(text, 64)
				minor, amountErr := money.Minor(value)
				if e != nil || amountErr != nil || minor <= 0 {
					return fmt.Errorf("%w: проверьте цену %s для артикула %s", ErrInvalidInput, channel, sku)
				}
				var strike float64
				if e = tx.QueryRow(ctx, "SELECT marketplace_strike_markup::float8 FROM procurement_pricing_settings WHERE id=1").Scan(&strike); e != nil {
					return e
				}
				compare := procurement.CompareAtPrice(int64(math.Ceil(value)), strike) * 100
				origin := "explicit"
				wanted, formulaCompare, available, e := catalogeditor.PriceFormula(ctx, tx, v.VariantID, channel, price)
				if e != nil {
					return e
				}
				if v.PriceMode == "auto" {
					if !available || wanted != minor {
						return fmt.Errorf("%w: формула цены изменилась; пересчитайте цену %s перед сохранением", ErrInvalidInput, channel)
					}
					origin, compare = "formula", formulaCompare
				}
				if e = stageEditorPrice(ctx, tx, actor, productID, v.VariantID, channel, existing, price, minor, &compare, origin); e != nil {
					return e
				}
			}
			if channel == "wb" && action == "update" {
				article, e := wbUpdateArticle(ctx, tx, v.VariantID, r.editorPublicationMode, linked, ch, sku, false)
				if e != nil {
					return e
				}
				if article != "" {
					ch.Article = &article
				}
			}
			channelBarcode := barcode
			if action == "resolve" || newFromConflict {
				// A replacement card cannot reuse a barcode still owned by the old card.
				article := v.Marketplace.SellerArticle(channel)
				if ch.Article != nil {
					article = strings.TrimSpace(*ch.Article)
				}
				e := tx.QueryRow(ctx, `SELECT payload->>'barcode' FROM catalog_editor_publications WHERE variant_id=$1 AND channel=$2 AND payload->>'action'=$4 AND payload->'channel'->>'article'=$3`, v.VariantID, channel, article, action).Scan(&channelBarcode)
				if e == pgx.ErrNoRows {
					e = tx.QueryRow(ctx, `SELECT catalog_editor_barcode()`).Scan(&channelBarcode)
				}
				if e != nil {
					return e
				}
			}
			payload := map[string]any{"variantId": v.VariantID, "productId": productID, "name": name, "description": description, "priceMinor": price, "barcode": channelBarcode, "sku": sku, "sabyId": sabyID, "sabyUUID": sabyUUID, "saby": v.Saby, "marketplace": v.Marketplace, "channel": ch, "ozonPrice": v.OzonPrice, "wbPrice": v.WBPrice, "attributes": attrs, "images": channelImages, "vat": "0", "season": "shared", "actorId": actor.CustomerID}
			if excludesSiteCover(channel) && len(channelImages) == 0 {
				payload["preserveChannelGallery"] = true
			}
			if channel == "wb" && v.wbInitialPrice != nil && action == "resolve" {
				payload["wbInitialPrice"] = v.wbInitialPrice
			}
			if channel == "saby" {
				parts, err := snapshotSabyBundle(ctx, tx, v.VariantID, r.editorPublicationMode)
				if err != nil {
					return err
				}
				if len(parts) > 0 {
					payload["sabyBundle"] = parts
				}
				payload["action"], payload["existingId"] = action, existing
			}
			if channel != "saby" {
				schema := []catalogeditor.Attribute{}
				if action == "create" && channel != "flowwow" {
					schema, err = editorSchema(ctx, tx, channel, ch, r.editorPublicationMode)
					if err != nil {
						return err
					}
				}
				payload["action"] = action
				payload["existingId"] = existing
				payload["schema"] = schema
				payload["packaging"] = packaging
				payload["name"] = productName
			}
			if channel == "flowwow" {
				payload["name"], payload["description"] = productName, description
				// For resolve the adapter uses this price only when no existing card is found.
				if action == "create" || action == "resolve" {
					if action == "resolve" && ch.Category.ID == "" {
						// Only an existing remote card can be linked without its category.
						payload["priceMinor"] = int64(0)
					} else {
						categoryID, err := strconv.ParseInt(ch.Category.ID, 10, 64)
						if err != nil || categoryID <= 0 {
							return fmt.Errorf("%w: выберите подкатегорию Flowwow", ErrInvalidInput)
						}
						if price <= 0 {
							return fmt.Errorf("%w: для первой цены Flowwow нужна положительная цена сайта", ErrInvalidInput)
						}
						amount, err := catalogeditor.FlowwowFirstPrice(ctx, tx, r.editorFlowwowShop, categoryID, price)
						if errors.Is(err, catalogeditor.ErrFlowwowFirstPriceUnavailable) {
							if action != "resolve" {
								return fmt.Errorf("%w: %w", ErrInvalidInput, err)
							}
							// Resolution may link an existing card without setting its price.
							// A zero price prevents creating an unpriced replacement.
						} else if err != nil {
							return err
						}
						payload["priceMinor"] = amount
					}
				}
			}
			// Persist the complete immutable request. Sending is separate from saving;
			// configured providers consume this durable plan without re-reading a draft.
			var priorStatus, priorHash, priorMode, priorMessage string
			var pendingProtected bool
			var priorProgress catalogeditor.Progress
			var priorPayload []byte
			priorErr := tx.QueryRow(ctx, `SELECT status,fingerprint,execution_mode,progress,payload,message,
				COALESCE(pending_payload->>'procurementMeasurements','false')='true' OR COALESCE(pending_payload->>'packagingOnly','false')='true'
				FROM catalog_editor_publications WHERE variant_id=$1 AND channel=$2 FOR UPDATE`, v.VariantID, channel).Scan(&priorStatus, &priorHash, &priorMode, &priorProgress, &priorPayload, &priorMessage, &pendingProtected)
			if priorErr != nil && priorErr != pgx.ErrNoRows {
				return priorErr
			}
			if channel != "saby" && action == "update" && priorMode == mode && priorErr == nil {
				var previous catalogeditor.Request
				finished := priorStatus == "synced" || priorStatus == "linked" || priorStatus == "created" || priorStatus == "simulated"
				if json.Unmarshal(priorPayload, &previous) == nil && previous.ProductID == productID && previous.VariantID == v.VariantID && editorSyncTargetMatches(channel, existing, previous, priorProgress, finished) {
					editorSiteTextIntent(payload, previous, productName, description, !finished)
				}
			}
			if channel != "saby" && ch.Gallery != nil {
				var previous catalogeditor.Request
				resumingTarget := action == "update" && priorMode == mode && priorErr == nil && json.Unmarshal(priorPayload, &previous) == nil &&
					ch.SameGallery(previous.Channel) &&
					(priorStatus == "synced" || priorStatus == "linked" || priorStatus == "created" || priorStatus == "simulated" || previous.PreserveChannelGallery) &&
					editorSyncTargetMatches(channel, existing, previous, priorProgress, true)
				if resumingTarget {
					payload["preserveChannelGallery"] = true
				} else if err := verifyEditorGalleryTarget(channel, action, existing, ch); err != nil {
					return err
				}
			}
			raw, _ := json.Marshal(payload)
			hash := editorPublicationFingerprint(channel, raw)
			if priorErr == nil && priorMode != mode {
				finished := priorStatus == "created" || priorStatus == "synced" || priorStatus == "linked" || priorStatus == "simulated"
				if !finished && (priorProgress.CreateAttempted || priorProgress.Ambiguous || priorStatus == "processing" || priorStatus == "queued" || priorStatus == "needs_attention") {
					return fmt.Errorf("%w: предыдущая отправка площадки не завершена; сначала проверьте её результат", ErrInvalidInput)
				}
			}
			retry := resumeFailed && mode != "disabled" && priorMode == mode && (priorStatus == "failed" || priorStatus == "needs_attention")
			stopped := stoppedContentUpdate(channel, priorStatus, priorMessage, priorPayload, priorProgress)
			if stopped {
				retry = false
			}
			sameContent := priorHash == hash || (priorStatus == "synced" || stopped) && !pendingProtected &&
				sameEditorUpdate(channel, priorPayload, raw)
			if sameContent && priorMode == mode && priorStatus != "cancelled" {
				if retry {
					if err = resumeEditorPublication(ctx, tx, v.VariantID, channel, priorStatus, priorProgress, priorPayload); err != nil {
						return err
					}
				}
				// Leave successful receipts, active leases, and their backoff intact.
				// The current save is also authoritative when reverting a pending edit.
				if _, err = tx.Exec(ctx, `UPDATE catalog_editor_publications SET pending_payload=NULL,pending_fingerprint=NULL WHERE variant_id=$1 AND channel=$2 AND pending_payload IS NOT NULL AND COALESCE(pending_payload->>'procurementMeasurements','false')<>'true' AND COALESCE(pending_payload->>'packagingOnly','false')<>'true'`, v.VariantID, channel); err != nil {
					return err
				}
				continue
			}
			uncertainWB := channel == "wb" && priorStatus == "failed" && (priorProgress.Ambiguous || priorProgress.CreateAttempted && priorProgress.IDs.ProductID == "")
			resetProgress := []byte(`{}`)
			sabyRevision := false
			if channel == "saby" && priorStatus == "failed" && priorHash != hash && priorMode == mode {
				var previous, next catalogeditor.Request
				if json.Unmarshal(priorPayload, &previous) == nil && json.Unmarshal(raw, &next) == nil {
					if retry, ok := catalogeditor.SabyPublicationRevision(priorStatus, previous, next, priorProgress); ok {
						resetProgress, _ = json.Marshal(retry)
						sabyRevision = true
					}
				}
			}
			uncertainSaby := channel == "saby" && priorStatus == "failed" && !sabyRevision && (priorProgress.Ambiguous || priorProgress.CreateAttempted || priorProgress.IDs.ProductID != "")
			uncertainOzon := channel == "ozon" && priorStatus == "failed" && catalogeditor.OzonReapplyOutcomeUnknown(priorProgress)
			// A stopped pre-write gallery check can only be superseded by a new
			// selection authorized against the same remote card and variant.
			galleryRevision := resumeFailed && !pendingProtected && canReviseEditorGallery(channel, priorStatus, priorMessage, priorProgress, ch)
			if priorHash != "" && priorHash != hash && priorMode == mode && (priorStatus == "processing" || priorStatus == "queued" || (priorStatus == "needs_attention" && !galleryRevision) || uncertainWB || uncertainSaby || uncertainOzon) {
				if _, err = tx.Exec(ctx, `UPDATE catalog_editor_publications SET pending_payload=$3,pending_fingerprint=$4,updated_at=NOW() WHERE variant_id=$1 AND channel=$2`, v.VariantID, channel, raw, hash); err != nil {
					return err
				}
				// Keep the blocked gallery receipt and the full pending edit intact.
				if channel == "wb" && priorStatus == "needs_attention" && priorMessage == catalogeditor.WBVideoProtected && !pendingProtected && mode == "live" {
					var previous, next catalogeditor.Request
					if json.Unmarshal(priorPayload, &previous) == nil && json.Unmarshal(raw, &next) == nil && canSendWBTitle(previous, next, priorProgress) {
						priorProgress.Stage, priorProgress.WBSiteTitle = catalogeditor.WBTitleWrite, next.Name
						priorProgress.WBSiteHeight = wbTitleHeight(next)
						state, err := json.Marshal(priorProgress)
						if err != nil {
							return err
						}
						if _, err = tx.Exec(ctx, `UPDATE catalog_editor_publications SET status='queued',progress=$2,attempts=0,next_attempt_at=NOW(),message='Проверяем название WB без изменения медиа' WHERE variant_id=$1 AND channel='wb'`, v.VariantID, state); err != nil {
							return err
						}
						continue
					}
				}
				if retry {
					if err = resumeEditorPublication(ctx, tx, v.VariantID, channel, priorStatus, priorProgress, priorPayload); err != nil {
						return err
					}
				}
				continue
			}
			if channel == "ozon" && priorStatus == "failed" && priorHash != hash && priorMode == mode {
				var previous, next catalogeditor.Request
				if json.Unmarshal(priorPayload, &previous) == nil && json.Unmarshal(raw, &next) == nil {
					if retry, ok := catalogeditor.OzonCreationRetry(previous, next, priorProgress); ok {
						resetProgress, _ = json.Marshal(retry)
					}
				}
			}
			if action == "update" && priorMode == mode && !replacing[channel] {
				var previous, next catalogeditor.Request
				var progress catalogeditor.Progress
				if json.Unmarshal(priorPayload, &previous) == nil && json.Unmarshal(raw, &next) == nil {
					_ = json.Unmarshal(resetProgress, &progress)
					progress.SitePhotos = catalogeditor.CarrySitePhotos(channel, priorStatus, previous, next, priorProgress)
					resetProgress, _ = json.Marshal(progress)
				}
			}
			if _, err = tx.Exec(ctx, `INSERT INTO catalog_editor_publications(variant_id,channel,fingerprint,payload,status,message,execution_mode) VALUES($1,$2,$3,$4,'prepared','Подготовлено к созданию',$5) ON CONFLICT(variant_id,channel) DO UPDATE SET fingerprint=EXCLUDED.fingerprint,payload=EXCLUDED.payload,execution_mode=EXCLUDED.execution_mode,pending_payload=NULL,pending_fingerprint=NULL,progress=CASE WHEN catalog_editor_publications.fingerprint=EXCLUDED.fingerprint AND catalog_editor_publications.execution_mode=EXCLUDED.execution_mode THEN catalog_editor_publications.progress ELSE $6::jsonb END,next_attempt_at=NOW(),status=CASE WHEN catalog_editor_publications.fingerprint=EXCLUDED.fingerprint AND catalog_editor_publications.execution_mode=EXCLUDED.execution_mode AND catalog_editor_publications.status<>'cancelled' THEN catalog_editor_publications.status ELSE 'prepared' END,message=CASE WHEN catalog_editor_publications.fingerprint=EXCLUDED.fingerprint AND catalog_editor_publications.execution_mode=EXCLUDED.execution_mode THEN catalog_editor_publications.message ELSE EXCLUDED.message END,updated_at=NOW()`, v.VariantID, channel, hash, raw, mode, resetProgress); err != nil {
				return err
			}
		}
	}
	// A choice authorizes this save only, never a later save of the restored plan.
	for i := range plan.Variants {
		plan.Variants[i].ArticleSelections = nil
		plan.Variants[i].PreserveGalleries = nil
		plan.Variants[i].Marketplace.WB.StaleLinkID = ""
	}
	raw, _ := json.Marshal(plan)
	if _, err = tx.Exec(ctx, `INSERT INTO catalog_editor_plans(product_id,config) VALUES($1,catalog_editor_canonical_plan($2)) ON CONFLICT(product_id) DO UPDATE SET config=EXCLUDED.config,updated_at=NOW()`, productID, raw); err != nil {
		return err
	}
	if err = insertAudit(ctx, tx, actor, "catalog.editor.plan.save", "product", fmt.Sprint(productID), nil, plan); err != nil {
		return err
	}
	return nil
}

func editorVideoURL(path string) bool {
	if parsed, err := urlpkg.Parse(path); err == nil {
		path = parsed.Path
	}
	p := strings.ToLower(path)
	return strings.HasSuffix(p, ".mp4") || strings.HasSuffix(p, ".mov") || strings.HasSuffix(p, ".webm") || strings.HasSuffix(p, ".m3u8")
}

// Compare only the content of an established destination. Original fingerprints
// still bind in-flight writes, creations, links and explicit gallery baselines.
func sameEditorUpdate(channel string, before, after []byte) bool {
	if channel != "wb" && channel != "ozon" && channel != "flowwow" {
		return false
	}
	content := func(raw []byte) string {
		var payload map[string]any
		if json.Unmarshal(raw, &payload) != nil || payload["action"] != "update" ||
			payload["price"] != nil || payload["packagingOnly"] == true || payload["procurementMeasurements"] == true {
			return ""
		}
		target, _ := payload["existingId"].(string)
		if target == "" {
			return ""
		}
		// Prices for linked products have a separately approved command.
		delete(payload, "priceMinor")
		delete(payload, "ozonPrice")
		delete(payload, "wbPrice")
		if channel == "flowwow" {
			delete(payload, "marketplace")
		} else if market, ok := payload["marketplace"].(map[string]any); ok {
			if channel == "wb" {
				delete(market, "ozon")
			} else {
				delete(market, "wb")
			}
		}
		normalized, _ := json.Marshal(payload)
		return target + "/" + editorPublicationFingerprint(channel, normalized)
	}
	first := content(before)
	return first != "" && first == content(after)
}

// editorPublicationFingerprint keeps content sync and owner submission idempotent.
func editorPublicationFingerprint(channel string, raw []byte) string {
	fingerprintPayload := map[string]any{}
	_ = json.Unmarshal(raw, &fingerprintPayload)
	if channel == "saby" {
		// Reconcile old append-only receipts once, even when site photos did
		// not change. Images already encode the ordered contents.
		if ch, ok := fingerprintPayload["channel"].(map[string]any); ok && ch["gallery"] != nil {
			fingerprintPayload["replaceSiteGallery"] = true
		}
		for _, key := range []string{"action", "existingId", "sabyId", "sabyUUID", "actorId", "marketplace", "channel", "ozonPrice", "wbPrice", "vat", "season"} {
			delete(fingerprintPayload, key)
		}
		if config, ok := fingerprintPayload["saby"].(map[string]any); ok {
			delete(config, "mode")
			delete(config, "existingCode")
			for _, field := range []string{"category", "folder"} {
				if category, ok := config[field].(map[string]any); ok {
					delete(category, "name")
				}
			}
		}
	}
	if channel != "saby" {
		for _, key := range []string{"action", "existingId", "schema", "saby", "sabyId", "sabyUUID", "actorId", "barcode", "preserveChannelGallery", "applySiteName", "applySiteDescription"} {
			delete(fingerprintPayload, key)
		}
		if c, ok := fingerprintPayload["channel"].(map[string]any); ok {
			delete(c, "enabled")
			delete(c, "replaceLink")
			// A repeated choice of the same article can identify a different
			// remote card. Keep an explicitly selected target in its receipt.
			if (c["mode"] == "link" || channel == "wb" && c["staleLinkId"] != nil && c["existingId"] != nil) && c["article"] != nil && (channel == "ozon" || channel == "wb") {
				fingerprintPayload["confirmedLink"] = c["existingId"]
			}
			delete(c, "existingId")
		}
		if m, ok := fingerprintPayload["marketplace"].(map[string]any); ok {
			for _, key := range []string{"wb", "ozon"} {
				if c, ok := m[key].(map[string]any); ok {
					delete(c, "gallery")
					delete(c, "galleryBase")
					delete(c, "updateLinkedContent")
					delete(c, "enabled")
					delete(c, "replaceLink")
					delete(c, "existingId")
				}
			}
		}
	}
	fingerprintRaw, _ := json.Marshal(fingerprintPayload)
	sum := sha256.Sum256(fingerprintRaw)
	return hex.EncodeToString(sum[:])
}

func canSendWBTitle(old, next catalogeditor.Request, s catalogeditor.Progress) bool {
	return s.Stage == "media" && !s.Ambiguous && !s.ReapplyPayload &&
		old.ProductID == next.ProductID && old.VariantID == next.VariantID &&
		next.Action == "update" && next.ExistingID != "" && next.ExistingID == s.IDs.ProductID &&
		s.IDs.OfferID != "" && next.SellerArticle("wb") == s.IDs.OfferID &&
		next.Channel.UpdateLinkedContent && !next.Channel.PublicationPaused && next.Channel.Name == nil &&
		next.Marketplace.Name == "" && next.Price == nil && !next.PackagingOnly && !next.ProcurementMeasurements &&
		strings.TrimSpace(next.Name) != "" && len([]rune(next.Name)) <= 60 &&
		(next.Name != s.WBTitleConfirmed && (old.Name != next.Name || s.WBTitleConfirmed != "") ||
			next.Name == s.WBTitleConfirmed && wbTitleHeight(next) > 0 && wbTitleHeight(next) != s.WBHeightConfirmed)
}

// Only reconcile an explicit plant height in the title with the saved site measurement.
func wbTitleHeight(r catalogeditor.Request) int {
	h, err := strconv.Atoi(fmt.Sprint(r.SiteAttributes["height_cm"]))
	if err != nil || h <= 0 || !strings.HasSuffix(r.Name, fmt.Sprintf(", %d см", h)) {
		return 0
	}
	return h
}
