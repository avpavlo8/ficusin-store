package integration

import (
	"context"
	"errors"
)

// ReadAttachCard searches the configured shop's current catalogue by exact ID.
func (c *FlowwowClient) ReadAttachCard(ctx context.Context, id int64) (*FlowwowProduct, error) {
	items, _, err := c.Products(ctx, map[string]any{
		"productIds": []int64{id}, "extended": true, "withArchive": false, "limit": 2,
	})
	if err != nil || len(items) == 0 {
		return nil, err
	}
	if len(items) != 1 || items[0].ProductID != id {
		return nil, errors.New("Flowwow: ответ не соответствует запрошенной карточке")
	}
	return &items[0], nil
}

// AssignAttachOffer only assigns an unclaimed SKU to the exact seller card.
// The caller persists the exclusive pair before this request and reads it back.
func (c *FlowwowClient) AssignAttachOffer(ctx context.Context, id int64, offer string) error {
	owner, err := c.find(ctx, offer, "")
	if err != nil {
		return err
	}
	if owner != nil {
		if owner.ProductID == id {
			return nil
		}
		return &FlowwowValidationError{Message: "Этот артикул уже назначен другой карточке Flowwow"}
	}
	response, err := c.batch(ctx, "POST", "products/offersMappings", "offers", map[string]any{
		"offerId": offer, "productId": id,
	})
	if err == nil && response.Data[0].ProductID != id {
		return errors.New("Flowwow: ответ не подтвердил ID карточки при назначении артикула")
	}
	return err
}
