package catalogeditor

import (
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestCompletedWBChoiceIsConsumedOnlyForSameVariantAndTarget(t *testing.T) {
	dsn := os.Getenv("CRM_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("CRM_TEST_DATABASE_URL is not set")
	}
	ctx := t.Context()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `CREATE TEMP TABLE catalog_editor_plans(product_id bigint, config jsonb);
		INSERT INTO catalog_editor_plans VALUES (7,'{"variants":[
			{"variantId":81,"marketplace":{"wb":{"article":"plant","existingId":"82","excludeDocuments":false}}},
			{"variantId":85,"marketplace":{"wb":{"article":"other","excludeDocuments":true}}}
		]}')`)
	if err != nil {
		t.Fatal(err)
	}

	article, flag := "plant", true
	request := Request{Channel: Channel{Article: &article, ExcludeDocuments: &flag}}
	for _, tc := range []struct {
		product, offer string
		flag, consumed bool
	}{
		{"82", "plant", true, false},  // newer choice
		{"83", "plant", false, false}, // relinked target
		{"82", "other", false, false},
		{"82", "plant", false, true},
	} {
		flag = tc.flag
		if err := consumeWBDocumentSelection(ctx, tx, 7, 81, request, RemoteIDs{ProductID: tc.product, OfferID: tc.offer}); err != nil {
			t.Fatal(err)
		}
		var consumed, other bool
		err := tx.QueryRow(ctx, `SELECT config#>'{variants,0,marketplace,wb,excludeDocuments}' IS NULL,
			config#>'{variants,1,marketplace,wb,excludeDocuments}'='true'::jsonb FROM catalog_editor_plans`).Scan(&consumed, &other)
		if err != nil || consumed != tc.consumed || !other {
			t.Fatalf("%+v: consumed=%v other=%v err=%v", tc, consumed, other, err)
		}
	}
}
