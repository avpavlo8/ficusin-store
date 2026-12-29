package order

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/avpavlo8/ficusin-store/backend/internal/integration"
	"github.com/avpavlo8/ficusin-store/backend/internal/payment"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestGiftCheckoutLiveDatabase(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	key := fmt.Sprintf("gift-checkout-%d", time.Now().UnixNano())
	email := key + "@example.invalid"
	var productID, variantID int64
	var sku string
	if err := pool.QueryRow(ctx, `INSERT INTO products(name,slug,status,category_id)
		SELECT 'Тест сертификата',$1,'published',id FROM categories ORDER BY id LIMIT 1 RETURNING id`, key).Scan(&productID); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, e := pool.Exec(ctx, `DELETE FROM products WHERE id=$1`, productID); e != nil {
			t.Error(e)
		}
	}()
	if err := pool.QueryRow(ctx, `INSERT INTO product_variants(product_id,label,base_price_minor)
		VALUES($1,'D12',99999) RETURNING id,sku`, productID).Scan(&variantID, &sku); err != nil {
		t.Fatal(err)
	}
	defer func() {
		for _, statement := range []string{
			`DELETE FROM cashier_stock_layers WHERE reservation_id IN (SELECT r.id FROM cashier_stock_reservations r JOIN orders o ON o.id=r.order_id WHERE o.email=$1)`,
			`DELETE FROM cashier_stock_reservations WHERE order_id IN (SELECT id FROM orders WHERE email=$1)`,
			`DELETE FROM consent_events WHERE order_id IN (SELECT id FROM orders WHERE email=$1)`,
			`DELETE FROM orders WHERE email=$1`,
			`DELETE FROM outbox WHERE recipient=$1`,
		} {
			if _, err := pool.Exec(ctx, statement, email); err != nil {
				t.Error(err)
			}
		}
	}()
	number := "001"
	var staff int64
	if err := pool.QueryRow(ctx, `INSERT INTO customers(email,phone,full_name,consent_at,retail_discount_bps) VALUES($1,$2,'test',now(),500) RETURNING id`, email, "+7"+key[len(key)-10:]).Scan(&staff); err != nil {
		t.Fatal(err)
	}
	var issuedCode string
	defer func() {
		pool.Exec(ctx, `DELETE FROM gift_actions WHERE code=$1`, issuedCode)
		pool.Exec(ctx, "DELETE FROM gift_cards WHERE code=$1", issuedCode)
		pool.Exec(ctx, `DELETE FROM customers WHERE id=$1`, staff)
	}()
	svc := NewService(pool, nil, nil, quietLogger())
	receipt := fmt.Sprint(time.Now().UnixNano())[:16] + "/"
	req := GiftRequest{Kind: "issue", Saby: number, Receipt: receipt + "1", Amount: 300000}
	action := func(in GiftRequest) Gift {
		t.Helper()
		g, e := svc.GiftAction(ctx, staff, true, in)
		if e != nil {
			t.Fatal(in.Kind, e)
		}
		return g
	}
	reject := func(in GiftRequest) {
		t.Helper()
		if _, e := svc.GiftAction(ctx, staff, true, in); e == nil {
			t.Fatal("unexpected success", in.Kind)
		}
	}
	t.Run("blocked card recovery", func(t *testing.T) {
		orig := req
		orig.Saby = "00072"
		orig.Receipt = receipt + "81"
		test := action(orig)
		defer pool.Exec(ctx, "DELETE FROM gift_cards WHERE code=$1", test.Code)
		defer pool.Exec(ctx, "DELETE FROM gift_actions WHERE code=$1", test.Code)
		fix := GiftRequest{Kind: "reconcile", GiftKey: GiftKey{Code: test.Code}, Version: test.Version, Saby: "0072", Receipt: receipt + "82", Amount: orig.Amount}
		reject(fix)
		locked := action(GiftRequest{Kind: "block", GiftKey: fix.GiftKey, Version: test.Version})
		fix.Version = locked.Version
		reject(fix)
		fix.Evidence = []integration.GiftSale{{Number: fix.Saby, Time: "10:01", Receipt: orig.Receipt, Amount: orig.Amount}, {PaymentOrder: "test", Time: "10:02", Receipt: fix.Receipt, Amount: orig.Amount}}
		if _, e := svc.GiftAction(ctx, staff, false, fix); e == nil {
			t.Fatal("owner required")
		}
		fixed := action(fix)
		if !fixed.Blocked || fixed.Balance != 0 || fixed.Saby != fix.Saby || fixed.Events[0].Previous != orig.Saby || fixed.Events[0].Kind != "spend" {
			t.Fatal("reconciliation mismatch")
		}
		reject(fix)
	})
	gift := action(req)
	issuedCode = gift.Code
	links, e := svc.GiftSaleLinks(ctx, []integration.GiftSale{{Number: "0001", Receipt: req.Receipt}, {Number: number, Receipt: receipt + "2"}})
	if e != nil || len(links) != 1 || links[req.Receipt] != number {
		t.Fatal("receipt mismatch", links, e)
	}
	defer pool.Exec(ctx, "DELETE FROM gift_holds WHERE code=$1", gift.Code)
	if !giftNumber.MatchString(gift.Code) || !giftPin.MatchString(gift.Pin) || gift.Saby != number || gift.Balance != 300000 {
		t.Fatal("invalid issue")
	}
	reject(req)
	req.Saby += "1"
	reject(req)
	if _, err := svc.CheckGift(ctx, GiftKey{gift.Code, "bad"}); err == nil {
		t.Fatal("bad PIN")
	}
	keyGift := gift.GiftKey
	req.Saby = gift.Code
	req.Receipt = receipt + "9"
	reject(req)
	for _, q := range []string{number, gift.Code} {
		cards, err := svc.Gifts(ctx, staff, q)
		if err != nil || len(cards) != 1 || cards[0].Saby != number || cards[0].Code != gift.Code || cards[0].Pin != "" {
			t.Fatal("search", err)
		}
		if value, err := svc.CheckGift(ctx, GiftKey{q, gift.Pin}); err != nil || value != gift.Balance {
			t.Fatal("preview", err)
		}
	}
	reprint := GiftRequest{Kind: "reprint", GiftKey: keyGift, Version: gift.Version}
	if copy := action(reprint); copy.GiftKey != keyGift || copy.Saby != number || copy.Version != gift.Version || copy.Balance != gift.Balance {
		t.Fatal("reprint")
	}
	reprint.Pin = "invalid"
	reject(reprint)
	printed := GiftKey{number, gift.Pin}
	view := func() Gift { return action(GiftRequest{GiftKey: GiftKey{Code: gift.Code}, Kind: "view"}) }
	input := CreateInput{Customer: CustomerInput{Name: "Анна", Phone: "+79991234567", Email: email}, Delivery: "pickup", PaymentMethod: payment.MethodOnDelivery, Consent: true, OfferAccepted: true, Items: []ItemInput{{ID: sku, Quantity: 2}}, Gift: &GiftReservation{printed, 199998}}
	input.PaymentMethod = payment.MethodOnline
	input.OnlinePaymentReady = true
	if _, e := svc.Create(ctx, input); e == nil {
		t.Fatal("combined with full online charge")
	}
	input.PaymentMethod = payment.MethodOnDelivery
	input.Gift.ExpectedMinor++
	if _, err := svc.Create(ctx, input); err == nil {
		t.Fatal("changed amount accepted")
	}
	input.Gift.ExpectedMinor--
	created, e := svc.Create(ctx, input)
	if e != nil {
		t.Fatal(e)
	}
	g := view()
	if g.Order != created.OrderNumber || g.Held != 199998 || g.Pin != "" || g.Saby != number || g.Balance != 300000 {
		t.Fatal("hold", g)
	}
	if _, e = svc.Create(ctx, input); e == nil {
		t.Fatal("double reservation")
	}
	if _, e = pool.Exec(ctx, "UPDATE orders SET status='cancelled' WHERE order_number=$1", created.OrderNumber); e != nil {
		t.Fatal(e)
	}
	g = view()
	if g.Held != 0 || g.Events[0].Kind != "cancel" {
		t.Fatal("cancel", g)
	}
	claim := GiftRequest{Kind: "claim", GiftKey: keyGift, Amount: 100000, Version: g.Version}
	results := make(chan error, 2)
	for range 2 {
		go func() { _, e := svc.GiftAction(ctx, staff, false, claim); results <- e }()
	}
	e1, e2 := <-results, <-results
	if (e1 == nil) == (e2 == nil) {
		t.Fatal("concurrent claims", e1, e2)
	}
	g = view()
	if !g.Mine || g.Saby != number || g.Held != 100000 {
		t.Fatal("claim", g)
	}
	spend := GiftRequest{Kind: "spend", GiftKey: keyGift, Version: g.Version, Receipt: receipt + "1"}
	reject(spend)
	spend.Receipt = receipt + "2"
	auto := spend
	auto.Kind = "receiptSpend"
	reject(auto)
	auto.Evidence = []integration.GiftSale{{PaymentOrder: "1234", Amount: g.Held + 1, Receipt: spend.Receipt}}
	reject(auto)
	auto.Evidence[0].Amount = g.Held
	unlinked, er := svc.UnlinkedPayments(ctx, auto.Evidence)
	if er != nil || len(unlinked) != 1 {
		t.Fatal("missing receipt", er)
	}
	g = action(auto)
	if g.Events[0].Kind != "spend" {
		t.Fatal("expected spend")
	}
	unlinked, er = svc.UnlinkedPayments(ctx, auto.Evidence)
	if er != nil || len(unlinked) != 0 {
		t.Fatal("duplicate receipt", er)
	}
	reject(spend)
	if g.Held != 0 || g.Balance != 200000 || g.Saby != number {
		t.Fatal("spend", g)
	}
	restore := GiftRequest{Kind: "restore", Amount: 100001, GiftKey: keyGift, Version: g.Version, Receipt: receipt + "3"}
	reject(restore)
	restore.Amount = 50000
	if _, e = svc.GiftAction(ctx, staff, false, restore); e == nil {
		t.Fatal("unauthorized restore")
	}
	g = action(restore)
	if g.Balance != 250000 {
		t.Fatal(g)
	}
	next := action(GiftRequest{Kind: "repin", GiftKey: keyGift, Version: g.Version})
	if _, e = svc.CheckGift(ctx, keyGift); e == nil {
		t.Fatal("prior PIN accepted")
	}
	if v, e := svc.CheckGift(ctx, next.GiftKey); e != nil || v != 250000 {
		t.Fatal(v, e)
	}
	input.Gift = &GiftReservation{next.GiftKey, 199998}
	created, e = svc.Create(ctx, input)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = pool.Exec(ctx, "UPDATE orders SET status='ready' WHERE order_number=$1", created.OrderNumber); e != nil {
		t.Fatal(e)
	}
	g = view()
	claim.GiftKey = next.GiftKey
	claim.Amount = g.Held
	claim.Version = g.Version
	g = action(claim)
	if _, e = pool.Exec(ctx, "UPDATE orders SET status='cancelled' WHERE order_number=$1", created.OrderNumber); e != nil {
		t.Fatal(e)
	}
	if view().Held != 199998 {
		t.Fatal("released after POS claim")
	}
	g = action(GiftRequest{Kind: "release", GiftKey: next.GiftKey, Version: g.Version})
	if g.Held != 0 || g.Balance != 250000 {
		t.Fatal(g)
	}

	created, e = svc.Create(ctx, input)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = pool.Exec(ctx, "UPDATE orders SET status='ready' WHERE order_number=$1", created.OrderNumber); e != nil {
		t.Fatal(e)
	}
	claim.Version = view().Version
	g = action(claim)
	spend.Version = g.Version
	spend.Receipt = receipt + "4"
	g = action(spend)
	if g.Held != 0 || g.Balance != 50002 || g.Events[0].Order != created.OrderNumber {
		t.Fatal("order settlement", g)
	}
	if _, e = pool.Exec(ctx, "UPDATE orders SET status='completed',payment_status='paid' WHERE order_number=$1", created.OrderNumber); e != nil {
		t.Fatal(e)
	}
}

func TestGiftWidgetLiveDatabase(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err = pool.Exec(ctx, "CREATE TEMP TABLE settings (LIKE public.settings INCLUDING ALL)"); err != nil {
		t.Fatal(err)
	}
	svc := NewService(pool, nil, nil, quietLogger())
	if on, err := svc.GiftWidget(ctx, nil); err != nil || on {
		t.Fatal("not disabled", err)
	}
	for _, value := range []bool{true, false} {
		if on, err := svc.GiftWidget(ctx, &value); err != nil || on != value {
			t.Fatal("switch", err)
		}
		if on, err := svc.GiftWidget(ctx, nil); err != nil || on != value {
			t.Fatal("readback", err)
		}
	}
}
