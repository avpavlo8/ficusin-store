package integration

import (
	"context"
	"errors"
	"github.com/avpavlo8/ficusin-store/backend/internal/money"
	"net/mail"
	"regexp"
)

// Generated and persisted server-side before the first payment request.
// A retry must reuse the snapshot, including its fiscal settings.
type GiftAttempt struct {
	ID    string
	Minor int64
}

var giftID = regexp.MustCompile("^[a-zA-Z0-9_-]{1,48}$")

func (a GiftAttempt) valid() bool {
	return giftID.MatchString(a.ID) && a.Minor >= 100 && a.Minor <= 100000000 && a.Minor%100 == 0
}

func (client *YooKassaClient) GiftRequest(a GiftAttempt, email string) (PaymentRequest, error) {
	address, err := mail.ParseAddress(email)
	if !client.Configured() || !a.valid() || err != nil || address.Address != email {
		return PaymentRequest{}, errors.New("не удалось подготовить оплату сертификата")
	}
	const name = "Подарочный сертификат Фикусин"
	amount := money.Rubles(a.Minor)
	return client.SnapshotReceipt(PaymentRequest{
		IdempotenceKey: "gift-" + a.ID, Amount: amount, Email: email, Description: name,
		ReturnURL: "https://ficusin.ru/certificates",
		Metadata:  map[string]string{"gift_attempt": a.ID},
		Items:     []PaymentItem{{Name: name, Price: amount, Quantity: 1, Subject: "payment", Mode: "advance"}},
	}), nil
}

// Use only the payment ID already stored against the attempt. A redirect,
// authorization hold or notification body cannot authorize issuance.
func (client *YooKassaClient) VerifyGiftPayment(ctx context.Context, a GiftAttempt, paymentID string) error {
	if !a.valid() || !giftID.MatchString(paymentID) {
		return errors.New("некорректная попытка оплаты")
	}
	p, err := client.FetchPayment(ctx, paymentID)
	if err != nil {
		return err
	}
	amount, err := money.Exact(p.Amount)
	if err != nil || amount != a.Minor || p.ID != paymentID || p.Metadata["gift_attempt"] != a.ID || p.Test == nil || *p.Test || !p.Paid || p.Status != "succeeded" || p.ReceiptStatus != "succeeded" {
		return errors.New("оплата и чек сертификата не подтверждены")
	}
	return nil
}
