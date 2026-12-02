package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
)

type CollectionRule struct {
	Attribute string `json:"attribute"`
	Operator  string `json:"operator"`
	Value     any    `json:"value,omitempty"`
}

type CollectionDefinition struct {
	ID            int64            `json:"id"`
	Slug          string           `json:"slug"`
	Title         string           `json:"title"`
	Note          string           `json:"note"`
	CoverURL      string           `json:"coverUrl"`
	CoverPosition string           `json:"coverPosition"`
	ShowOnHome    bool             `json:"showOnHome"`
	SortOrder     int              `json:"sortOrder"`
	Active        bool             `json:"active"`
	Mode          string           `json:"mode"`
	Rules         []CollectionRule `json:"rules"`
	Products      []int64          `json:"products"`
}

type CollectionDefinitionInput struct {
	Products      *[]int64         `json:"products,omitempty"`
	Slug          string           `json:"slug"`
	Title         string           `json:"title"`
	Note          string           `json:"note"`
	CoverURL      string           `json:"coverUrl"`
	CoverPosition *string          `json:"coverPosition,omitempty"`
	ShowOnHome    *bool            `json:"showOnHome,omitempty"`
	SortOrder     int              `json:"sortOrder"`
	Active        bool             `json:"active"`
	Mode          string           `json:"mode"`
	Rules         []CollectionRule `json:"rules"`
}

var collectionSlugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
var collectionCoverPositionPattern = regexp.MustCompile(`^(left|center|right)( (top|center|bottom|100%|[0-9]{1,2}%))?$`)

func validateCollectionDefinition(input *CollectionDefinitionInput) error {
	input.Slug = strings.ToLower(strings.TrimSpace(input.Slug))
	input.Title = strings.TrimSpace(input.Title)
	input.Note = strings.TrimSpace(input.Note)
	input.CoverURL = strings.TrimSpace(input.CoverURL)
	if input.CoverPosition != nil {
		position := strings.TrimSpace(*input.CoverPosition)
		if !collectionCoverPositionPattern.MatchString(position) {
			return fmt.Errorf("%w: некорректное кадрирование обложки", ErrInvalidInput)
		}
		input.CoverPosition = &position
	}
	input.Mode = strings.ToLower(strings.TrimSpace(input.Mode))
	if input.Mode == "" {
		input.Mode = "manual"
	}
	if input.Title == "" || !collectionSlugPattern.MatchString(input.Slug) {
		return fmt.Errorf("%w: заполните название и slug латиницей", ErrInvalidInput)
	}
	if input.Mode != "manual" && input.Mode != "dynamic" {
		return fmt.Errorf("%w: неизвестный режим подборки", ErrInvalidInput)
	}
	if input.Mode == "manual" {
		input.Rules = []CollectionRule{}
		return nil
	}
	if len(input.Rules) == 0 {
		return fmt.Errorf("%w: для динамической подборки нужно хотя бы одно правило", ErrInvalidInput)
	}
	if len(input.Rules) > 32 {
		return fmt.Errorf("%w: не более 32 условий", ErrInvalidInput)
	}
	allowed := map[string]bool{"eq": true, "neq": true, "in": true, "contains": true, "gte": true, "lte": true, "exists": true}
	for index := range input.Rules {
		rule := &input.Rules[index]
		rule.Attribute = strings.TrimSpace(rule.Attribute)
		rule.Operator = strings.ToLower(strings.TrimSpace(rule.Operator))
		if rule.Attribute == "" || !allowed[rule.Operator] {
			return fmt.Errorf("%w: некорректное правило подборки", ErrInvalidInput)
		}
	}
	return nil
}

// PreviewCollectionRules uses the exact database matcher used by saved and
// public collections. It does not save the draft or alter membership.
func (repository *PostgresRepository) PreviewCollectionRules(ctx context.Context, rules []CollectionRule) ([]int64, error) {
	input := CollectionDefinitionInput{Slug: "preview", Title: "Предпросмотр", Mode: "dynamic", Rules: rules}
	if err := validateCollectionDefinition(&input); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(input.Rules)
	if err != nil {
		return nil, err
	}
	rows, err := repository.pool.Query(ctx, `SELECT id FROM products WHERE collection_rules_match_product(id,$1::jsonb) ORDER BY id`, string(raw))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (repository *PostgresRepository) ListCollectionDefinitions(ctx context.Context) ([]CollectionDefinition, error) {
	rows, err := repository.pool.Query(ctx, `
		SELECT collection.id,collection.slug,collection.title,collection.note,collection.cover_url,collection.cover_position,collection.show_on_home,collection.sort_order,
			collection.is_active<>0,collection.mode,collection.rules,
			CASE WHEN collection.mode='dynamic' THEN
				COALESCE((SELECT ARRAY_AGG(product.id ORDER BY product.id)
					FROM products product
					WHERE collection_rules_match_product(product.id,collection.rules)),ARRAY[]::BIGINT[])
			ELSE COALESCE((SELECT ARRAY_AGG(member.product_id ORDER BY member.sort_order,member.product_id)
				FROM collection_products member WHERE member.collection_id=collection.id),ARRAY[]::BIGINT[])
			END
		FROM collections collection ORDER BY collection.sort_order,collection.id
	`)
	if err != nil {
		return nil, fmt.Errorf("list collection definitions: %w", err)
	}
	defer rows.Close()
	items := make([]CollectionDefinition, 0)
	for rows.Next() {
		var item CollectionDefinition
		var raw []byte
		if err := rows.Scan(&item.ID, &item.Slug, &item.Title, &item.Note, &item.CoverURL, &item.CoverPosition, &item.ShowOnHome, &item.SortOrder, &item.Active, &item.Mode, &raw, &item.Products); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &item.Rules); err != nil {
			return nil, fmt.Errorf("decode collection rules: %w", err)
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (repository *PostgresRepository) CreateCollectionDefinition(ctx context.Context, actor Actor, input CollectionDefinitionInput) (CollectionDefinition, error) {
	if !Can(actor.Role, PermissionProductsEdit) {
		return CollectionDefinition{}, ErrForbidden
	}
	if err := validateCollectionDefinition(&input); err != nil {
		return CollectionDefinition{}, err
	}
	if input.CoverURL == "" {
		return CollectionDefinition{}, fmt.Errorf("%w: добавьте обложку подборки", ErrInvalidInput)
	}
	raw, _ := json.Marshal(input.Rules)
	var id int64
	if err := repository.pool.QueryRow(ctx, `
		INSERT INTO collections(slug,title,note,cover_url,sort_order,is_active,mode,rules,cover_position,show_on_home,updated_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8::jsonb,COALESCE($9,'center'),COALESCE($10,TRUE),CURRENT_TIMESTAMP) RETURNING id
	`, input.Slug, input.Title, input.Note, input.CoverURL, input.SortOrder, boolToSmallInt(input.Active), input.Mode, string(raw), input.CoverPosition, input.ShowOnHome).Scan(&id); err != nil {
		return CollectionDefinition{}, fmt.Errorf("create collection: %w", err)
	}
	items, err := repository.ListCollectionDefinitions(ctx)
	if err != nil {
		return CollectionDefinition{}, err
	}
	for _, item := range items {
		if item.ID == id {
			return item, nil
		}
	}
	return CollectionDefinition{}, pgx.ErrNoRows
}

// ReorderCollectionDefinitions saves the complete visible order atomically.
func (repository *PostgresRepository) ReorderCollectionDefinitions(ctx context.Context, actor Actor, ids []int64) ([]CollectionDefinition, error) {
	if !Can(actor.Role, PermissionProductsEdit) {
		return nil, ErrForbidden
	}
	if len(ids) == 0 {
		return nil, fmt.Errorf("%w: порядок подборок пуст", ErrInvalidInput)
	}
	seen := map[int64]bool{}
	for _, id := range ids {
		if id <= 0 || seen[id] {
			return nil, fmt.Errorf("%w: некорректный порядок подборок", ErrInvalidInput)
		}
		seen[id] = true
	}
	tx, err := repository.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var total int
	if err = tx.QueryRow(ctx, `SELECT COUNT(*) FROM collections`).Scan(&total); err != nil {
		return nil, err
	}
	if total != len(ids) {
		return nil, fmt.Errorf("%w: передайте все подборки", ErrInvalidInput)
	}
	for index, id := range ids {
		tag, updateErr := tx.Exec(ctx, `UPDATE collections SET sort_order=$2,updated_at=CURRENT_TIMESTAMP WHERE id=$1`, id, (index+1)*10)
		if updateErr != nil {
			return nil, fmt.Errorf("reorder collections: %w", updateErr)
		}
		if tag.RowsAffected() != 1 {
			return nil, fmt.Errorf("%w: подборка не найдена", ErrInvalidInput)
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return repository.ListCollectionDefinitions(ctx)
}

func (repository *PostgresRepository) UpdateCollectionDefinition(ctx context.Context, actor Actor, id int64, input CollectionDefinitionInput) (CollectionDefinition, error) {
	if !Can(actor.Role, PermissionProductsEdit) {
		return CollectionDefinition{}, ErrForbidden
	}
	if err := validateCollectionDefinition(&input); err != nil {
		return CollectionDefinition{}, err
	}
	raw, _ := json.Marshal(input.Rules)
	tx, err := repository.pool.Begin(ctx)
	if err != nil {
		return CollectionDefinition{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	tag, err := tx.Exec(ctx, `
		UPDATE collections SET slug=$2,title=$3,note=$4,cover_url=$5,sort_order=$6,is_active=$7,mode=$8,rules=$9::jsonb,
		 cover_position=COALESCE($10,cover_position),show_on_home=COALESCE($11,show_on_home),updated_at=CURRENT_TIMESTAMP
		WHERE id=$1
	`, id, input.Slug, input.Title, input.Note, input.CoverURL, input.SortOrder, boolToSmallInt(input.Active), input.Mode, string(raw), input.CoverPosition, input.ShowOnHome)
	if err != nil {
		return CollectionDefinition{}, fmt.Errorf("update collection: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return CollectionDefinition{}, pgx.ErrNoRows
	}
	if input.Products != nil && input.Mode == "manual" {
		ids := *input.Products
		for _, productID := range ids {
			var exists bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM products WHERE id=$1)", productID).Scan(&exists); err != nil {
				return CollectionDefinition{}, err
			}
			if !exists {
				return CollectionDefinition{}, fmt.Errorf("%w: товар %d не найден", ErrInvalidInput, productID)
			}
		}
		if _, err := tx.Exec(ctx, "DELETE FROM collection_products WHERE collection_id=$1", id); err != nil {
			return CollectionDefinition{}, err
		}
		for index, productID := range ids {
			if _, err := tx.Exec(ctx, "INSERT INTO collection_products(collection_id,product_id,sort_order) VALUES($1,$2,$3) ON CONFLICT DO NOTHING", id, productID, index); err != nil {
				return CollectionDefinition{}, err
			}
		}
	}
	if err := insertAudit(ctx, tx, actor, "collection.updated", "collection", fmt.Sprint(id), nil, input); err != nil {
		return CollectionDefinition{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return CollectionDefinition{}, err
	}
	items, err := repository.ListCollectionDefinitions(ctx)
	if err != nil {
		return CollectionDefinition{}, err
	}
	for _, item := range items {
		if item.ID == id {
			return item, nil
		}
	}
	return CollectionDefinition{}, pgx.ErrNoRows
}

func (repository *PostgresRepository) DeleteCollectionDefinition(ctx context.Context, actor Actor, id int64) error {
	if !Can(actor.Role, PermissionDelete) {
		return ErrForbidden
	}
	tag, err := repository.pool.Exec(ctx, `DELETE FROM collections WHERE id=$1`, id)
	if err != nil {
		return fmt.Errorf("delete collection: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return pgx.ErrNoRows
	}
	return nil
}

func (repository *PostgresRepository) SetCollectionCover(ctx context.Context, actor Actor, id int64, coverURL string) (CollectionDefinition, error) {
	if !Can(actor.Role, PermissionProductsEdit) {
		return CollectionDefinition{}, ErrForbidden
	}
	coverURL = strings.TrimSpace(coverURL)
	if coverURL == "" {
		return CollectionDefinition{}, fmt.Errorf("%w: пустой адрес обложки", ErrInvalidInput)
	}
	tag, err := repository.pool.Exec(ctx, `UPDATE collections SET cover_url=$2,updated_at=CURRENT_TIMESTAMP WHERE id=$1`, id, coverURL)
	if err != nil {
		return CollectionDefinition{}, fmt.Errorf("update collection cover: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return CollectionDefinition{}, pgx.ErrNoRows
	}
	items, err := repository.ListCollectionDefinitions(ctx)
	if err != nil {
		return CollectionDefinition{}, err
	}
	for _, item := range items {
		if item.ID == id {
			return item, nil
		}
	}
	return CollectionDefinition{}, pgx.ErrNoRows
}

// SetProductCollectionMembership changes only one manual membership, preserving
// other products and collection settings, even when editors save concurrently.
func (repository *PostgresRepository) SetProductCollectionMembership(ctx context.Context, actor Actor, productID, collectionID int64, included bool) error {
	if !Can(actor.Role, PermissionProductsEdit) {
		return ErrForbidden
	}
	if productID <= 0 || collectionID <= 0 {
		return ErrInvalidInput
	}
	tx, err := repository.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := checkEditorRevision(ctx, tx, actor.EditorRevision, productID, false); err != nil {
		return err
	}
	if err := setMembershipTx(ctx, tx, actor, productID, collectionID, included); err != nil {
		return err
	}
	return commitEditorRevision(ctx, tx, actor.EditorRevision)
}
func setMembershipTx(ctx context.Context, tx pgx.Tx, actor Actor, productID, collectionID int64, included bool) error {
	var err error
	var mode string
	if err := tx.QueryRow(ctx, "SELECT mode FROM collections WHERE id=$1 FOR UPDATE", collectionID).Scan(&mode); err != nil {
		return err
	}
	if mode != "manual" {
		return fmt.Errorf("%w: состав этой подборки определяется автоматически", ErrInvalidInput)
	}
	var id int64
	if err := tx.QueryRow(ctx, "SELECT id FROM products WHERE id=$1 FOR KEY SHARE", productID).Scan(&id); err != nil {
		return err
	}
	if included {
		_, err = tx.Exec(ctx, `INSERT INTO collection_products(collection_id,product_id,sort_order)
   SELECT $1,$2,COALESCE(MAX(sort_order),-1)+1 FROM collection_products WHERE collection_id=$1
   ON CONFLICT DO NOTHING`, collectionID, productID)
	} else {
		_, err = tx.Exec(ctx, "DELETE FROM collection_products WHERE collection_id=$1 AND product_id=$2", collectionID, productID)
	}
	if err != nil {
		return err
	}
	if err := insertAudit(ctx, tx, actor, "collection.membership.updated", "collection", fmt.Sprint(collectionID), nil, map[string]any{"productId": productID, "included": included}); err != nil {
		return err
	}
	return nil
}
