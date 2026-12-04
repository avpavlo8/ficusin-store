package admin

import (
	"context"

	"github.com/avpavlo8/ficusin-store/backend/internal/fileassets"
)

type DiscountPlant struct {
	CartKey         string  `json:"cartKey"`
	Description     string  `json:"description"`
	ID              int64   `json:"id"`
	Article         string  `json:"article"`
	Name            string  `json:"name"`
	Label           string  `json:"label"`
	Price           float64 `json:"price"`
	DiscountPercent int     `json:"discountPercent"`
	DiscountedPrice float64 `json:"discountedPrice"`
	Image           string  `json:"image"`
}

func (r *PostgresRepository) DiscountPlants(ctx context.Context) ([]DiscountPlant, error) {
	rows, err := r.pool.Query(ctx, `SELECT return_id,cart_key,article,product_name,label,price_minor::DOUBLE PRECISION/100,discount_percent,
 discounted_price_minor::DOUBLE PRECISION/100,image,description FROM available_discount_plants ORDER BY return_id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []DiscountPlant{}
	for rows.Next() {
		var item DiscountPlant
		if err = rows.Scan(&item.ID, &item.CartKey, &item.Article, &item.Name, &item.Label, &item.Price, &item.DiscountPercent, &item.DiscountedPrice, &item.Image, &item.Description); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}
func (r *PostgresRepository) DiscountPlantPhoto(ctx context.Context, id int64) (string, []byte, error) {
	var mime string
	var image []byte
	var key string
	err := r.pool.QueryRow(ctx, `SELECT f.content_type,COALESCE(f.object_key,'') FROM marketplace_return_photos f JOIN marketplace_returns r ON r.id=f.marketplace_return_id WHERE r.id=$1 AND r.condition='restoring' AND r.discount_percent>0 AND r.deleted_at IS NULL AND f.deleted_at IS NULL ORDER BY f.id LIMIT 1`, id).Scan(&mime, &key)
	if err != nil {
		return "", nil, err
	}
	image, err = fileassets.Read(ctx, r.fileStorage, key)
	return mime, image, err
}
