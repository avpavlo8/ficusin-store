package chat

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5/pgxpool"
	"image"
	"image/png"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestValidate(t *testing.T) {
	var photo bytes.Buffer
	_ = png.Encode(&photo, image.NewRGBA(image.Rect(0, 0, 2, 2)))
	valid := Input{ClientID: "0123456789012345", Text: "  Помогите  ", Image: "data:image/png;base64," + base64.StdEncoding.EncodeToString(photo.Bytes())}
	data, kind, err := Validate(&valid)
	if err != nil || kind != "image/png" || len(data) == 0 || valid.Text != "Помогите" {
		t.Fatalf("validate: %s %v", kind, err)
	}
	for _, input := range []Input{{ClientID: valid.ClientID}, {ClientID: "short", Text: "hello"}, {ClientID: valid.ClientID, Text: strings.Repeat("я", 4001)}, {ClientID: valid.ClientID, Text: "x", ContextURL: "//evil.test/"}, {ClientID: valid.ClientID, Text: "x", ContextURL: "/product/\\evil"}, {ClientID: valid.ClientID, Image: "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte("<svg/>"))}} {
		if _, _, err := Validate(&input); !errors.Is(err, ErrInvalid) {
			t.Fatalf("accepted invalid message %#v", input)
		}
	}
}
func testStore(t *testing.T) *Store {
	t.Helper()
	dsn := os.Getenv("CHAT_TEST_DATABASE_URL")
	if dsn == "" {
		dsn = os.Getenv("CRM_TEST_DATABASE_URL")
	}
	if dsn == "" {
		t.Skip("set CHAT_TEST_DATABASE_URL for PostgreSQL acceptance")
	}
	ctx := context.Background()
	root, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("chat_test_%d", time.Now().UnixNano())
	if _, err = root.Exec(ctx, `CREATE SCHEMA `+schema); err != nil {
		t.Fatal(err)
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close(); _, _ = root.Exec(ctx, `DROP SCHEMA `+schema+` CASCADE`); root.Close() })
	if _, err = pool.Exec(ctx, `CREATE TABLE customers(id BIGINT PRIMARY KEY,full_name TEXT); INSERT INTO customers VALUES(1,'Покупатель'),(2,'Сотрудник')`); err != nil {
		t.Fatal(err)
	}
	migration, err := os.ReadFile("../../../timeweb/migrations/20261022_site_chat.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, string(migration)); err != nil {
		t.Fatal(err)
	}
	extra, err := os.ReadFile("../../../timeweb/migrations/20261022_site_chat_attachments.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, string(extra)); err != nil {
		t.Fatal(err)
	}
	extra, err = os.ReadFile("../../../timeweb/migrations/20261022_site_chat_notifications.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, string(extra)); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `CREATE TABLE auth_sessions(token_hash TEXT PRIMARY KEY,customer_id BIGINT,expires_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP+INTERVAL '1 day'); INSERT INTO auth_sessions(token_hash,customer_id) VALUES('buyer-session',1),('staff-session',2); CREATE TABLE admin_users(customer_id BIGINT PRIMARY KEY,role TEXT,is_active BOOLEAN DEFAULT TRUE); INSERT INTO admin_users(customer_id,role) VALUES(2,'manager')`); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"20261112_chat_catalog_attachments.sql", "20261112_chat_private_file_storage.sql"} {
		raw, err := os.ReadFile("../../../timeweb/migrations/" + file)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = pool.Exec(ctx, string(raw)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = pool.Exec(ctx, `CREATE TABLE products(id BIGINT PRIMARY KEY,product_code BIGINT,name TEXT,status TEXT);
		CREATE TABLE product_variants(id BIGINT PRIMARY KEY,product_id BIGINT,is_active INTEGER,archived_at TIMESTAMPTZ,site_gallery_explicit BOOLEAN NOT NULL DEFAULT false);
		CREATE TABLE launch_hidden_extra_plant_variants(variant_id BIGINT PRIMARY KEY);
		CREATE TABLE product_media(id BIGSERIAL PRIMARY KEY,product_id BIGINT,variant_id BIGINT,object_key TEXT,is_primary INTEGER,sort_order INTEGER);CREATE TABLE media_mirror(source_url TEXT PRIMARY KEY,card_url TEXT,large_url TEXT);CREATE TABLE orders(id BIGINT PRIMARY KEY,customer_id BIGINT,order_number TEXT,status TEXT,created_at TIMESTAMPTZ DEFAULT NOW());CREATE TABLE order_items(order_id BIGINT,product_name TEXT);`); err != nil {
		t.Fatal(err)
	}
	return NewStore(pool).WithFileStorage(&chatMemoryFiles{items: map[string][]byte{}})
}
func TestChatDurabilityIsolationAndLogin(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	guest := Identity{GuestHash: "guest-one"}
	other := Identity{GuestHash: "guest-two"}
	input := Input{ClientID: "a-message-client-id", Text: "У фикуса желтеют листья", ConsentVersion: "2026-10-22-chat", IP: "127.0.0.1"}
	if _, err := s.Send(ctx, guest, 0, 0, input); !errors.Is(err, ErrConsent) {
		t.Fatalf("consent: %v", err)
	}
	var count int
	_ = s.pool.QueryRow(ctx, `SELECT count(*) FROM support_conversations`).Scan(&count)
	if count != 0 {
		t.Fatal("consent failure left a conversation")
	}
	input.Consent = true
	id, err := s.Send(ctx, guest, 0, 0, input)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Send(ctx, guest, 0, 0, input); err != nil {
		t.Fatal(err)
	}
	thread, err := NewStore(s.pool).Read(ctx, id, 0)
	if err != nil || len(thread.Messages) != 1 {
		t.Fatalf("durability/idempotency: %#v %v", thread, err)
	}
	if otherID, err := s.Resolve(ctx, other); err != nil || otherID != 0 {
		t.Fatal("guest saw another conversation")
	}
	if n, err := s.Unread(ctx, 0, true); err != nil || n != 1 {
		t.Fatalf("staff unread: %d %v", n, err)
	}
	if err = s.MarkRead(ctx, id, thread.Messages[0].ID, true); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.Unread(ctx, 0, true); n != 0 {
		t.Fatal("read did not clear unread")
	}
	var imageData bytes.Buffer
	_ = png.Encode(&imageData, image.NewRGBA(image.Rect(0, 0, 2, 2)))
	reply := Input{ClientID: "reply-client-identifier", Text: "Пришлите фото", Image: "data:image/png;base64," + base64.StdEncoding.EncodeToString(imageData.Bytes())}
	if _, err = s.Send(ctx, Identity{}, 2, id, reply); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.Unread(ctx, id, false); n != 1 {
		t.Fatal("customer missing unread reply")
	}
	thread, _ = s.Read(ctx, id, 0)
	kind, _, attachmentKind, data, err := s.Attachment(ctx, id, thread.Messages[1].ID)
	if err != nil || kind != "image/png" || attachmentKind != "image" || !bytes.Equal(data, imageData.Bytes()) {
		t.Fatalf("photo not durable %v", err)
	}
	if _, _, _, _, err = s.Attachment(ctx, id+100, thread.Messages[1].ID); err == nil {
		t.Fatal("cross-conversation photo accepted")
	}
	if err = s.SetStatus(ctx, id, "closed"); err != nil {
		t.Fatal(err)
	}
	input.ClientID = "another-client-identifier"
	if _, err = s.Send(ctx, guest, 0, 0, input); err != nil {
		t.Fatal(err)
	}
	thread, _ = s.Read(ctx, id, 0)
	if thread.Status != "open" {
		t.Fatal("customer did not reopen thread")
	}
	account := Identity{CustomerID: 1}
	input.ClientID = "account-client-identifier"
	accountID, err := s.Send(ctx, account, 0, 0, input)
	if err != nil {
		t.Fatal(err)
	}
	merged, err := s.Resolve(ctx, Identity{CustomerID: 1, GuestHash: guest.GuestHash})
	if err != nil || merged != accountID {
		t.Fatalf("merge: %d %v", merged, err)
	}
	thread, _ = s.Read(ctx, accountID, 0)
	if len(thread.Messages) != 4 {
		t.Fatalf("merged history: %d", len(thread.Messages))
	}
	_ = s.pool.QueryRow(ctx, `SELECT count(*) FROM support_consents WHERE conversation_id=$1`, accountID).Scan(&count)
	if count != 1 {
		t.Fatalf("lost guest consent evidence: %d", count)
	}
	if guestID, err := s.Resolve(ctx, guest); err != nil || guestID != 0 {
		t.Fatalf("logout leaked account history: %d %v", guestID, err)
	}
	if crossDevice, err := s.Resolve(ctx, account); err != nil || crossDevice != accountID {
		t.Fatal("account not available across devices")
	}
}
func TestChatConcurrentFirstSendAndHistory(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	who := Identity{GuestHash: "concurrent-guest"}
	errs := make(chan error, 8)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.Send(ctx, who, 0, 0, Input{ClientID: "same-message-identifier", Text: "Один вопрос", Consent: true})
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	id, err := s.Resolve(ctx, who)
	if err != nil {
		t.Fatal(err)
	}
	thread, err := s.Read(ctx, id, 0)
	if err != nil || len(thread.Messages) != 1 {
		t.Fatalf("duplicate concurrent send: %v %v", thread, err)
	}
	for i := 0; i < 55; i++ {
		if _, err = s.Send(ctx, who, 0, 0, Input{ClientID: fmt.Sprintf("history-message-%04d", i), Text: "История"}); err != nil {
			t.Fatal(err)
		}
	}
	thread, _ = s.Read(ctx, id, 0)
	if len(thread.Messages) != 50 || !thread.HasMore {
		t.Fatal("history page size")
	}
	older, err := s.Read(ctx, id, thread.Messages[0].ID)
	if err != nil || older.HasMore || len(older.Messages) != 6 {
		t.Fatalf("history missing: %d %v", len(older.Messages), err)
	}
	_ = s.MarkRead(ctx, id, 1<<60, true)
	if _, err = s.Send(ctx, who, 0, 0, Input{ClientID: "after-future-read-id", Text: "Новое"}); err != nil {
		t.Fatal(err)
	}
	if count, _ := s.Unread(ctx, 0, true); count != 1 {
		t.Fatal("future read swallowed new messages")
	}
}

func TestChatIncrementalCatchupHasNoGaps(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	who := Identity{GuestHash: "catchup-guest"}
	id, err := s.Send(ctx, who, 0, 0, Input{ClientID: "catchup-first-message", Text: "Первое", Consent: true})
	if err != nil {
		t.Fatal(err)
	}
	initial, _ := s.Read(ctx, id, 0)
	after := initial.Messages[0].ID
	for i := 0; i < 125; i++ {
		if _, err = s.Send(ctx, Identity{}, 2, id, Input{ClientID: fmt.Sprintf("catchup-reply-%04d", i), Text: "Ответ"}); err != nil {
			t.Fatal(err)
		}
	}
	seen := 0
	for {
		page, err := s.ReadAfter(ctx, id, after)
		if err != nil {
			t.Fatal(err)
		}
		for _, message := range page.Messages {
			if message.ID <= after {
				t.Fatal("incremental messages unordered")
			}
			after = message.ID
			seen++
		}
		if !page.HasMore {
			break
		}
	}
	if seen != 125 {
		t.Fatalf("lost catchup messages: %d", seen)
	}
}

func TestRegisteredChatNeedsNoRepeatedConsentAndStoresPrivateFiles(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	id, err := s.Send(ctx, Identity{CustomerID: 1}, 0, 0, Input{ClientID: "registered-first-message", Text: "Вопрос без повторного согласия"})
	if err != nil {
		t.Fatal(err)
	}
	var consents int
	_ = s.pool.QueryRow(ctx, `SELECT count(*) FROM support_consents WHERE conversation_id=$1`, id).Scan(&consents)
	if consents != 0 {
		t.Fatal("fabricated a repeated consent for registered account")
	}
	data := []byte("%PDF-1.4\nprivate test attachment\n%%EOF")
	input := Input{ClientID: "registered-file-message", Attachment: &AttachmentInput{Name: "../инструкция.pdf", Data: base64.StdEncoding.EncodeToString(data)}}
	if _, err = s.Send(ctx, Identity{CustomerID: 1}, 0, 0, input); err != nil {
		t.Fatal(err)
	}
	thread, err := s.Read(ctx, id, 0)
	if err != nil {
		t.Fatal(err)
	}
	file := thread.Messages[1]
	if file.HasImage || file.AttachmentKind != "file" || file.AttachmentName != "инструкция.pdf" || file.AttachmentSize != len(data) {
		t.Fatalf("file metadata: %#v", file)
	}
	mimeType, name, kind, stored, err := s.Attachment(ctx, id, file.ID)
	if err != nil || mimeType != "application/octet-stream" || name != "инструкция.pdf" || kind != "file" || !bytes.Equal(stored, data) {
		t.Fatalf("file storage: %s %s %s %v", mimeType, name, kind, err)
	}
	var objectKey string
	var storedBytes []byte
	if err = s.pool.QueryRow(ctx, `SELECT object_key,image_data FROM support_messages WHERE id=$1`, file.ID).Scan(&objectKey, &storedBytes); err != nil || objectKey == "" || len(storedBytes) > 0 {
		t.Fatalf("new file was not stored only in S3: %q %d %v", objectKey, len(storedBytes), err)
	}
	if _, err = NewStore(s.pool).Send(ctx, Identity{CustomerID: 1}, 0, 0, input); err != nil {
		t.Fatalf("duplicate file send depended on available storage: %v", err)
	}
	if _, _, _, _, err = s.Attachment(ctx, id+1, file.ID); err == nil {
		t.Fatal("private file crossed thread boundary")
	}
	// Verified video signatures are inline media; arbitrary HTML remains a download.
	for _, test := range []struct {
		name string
		data []byte
		want string
	}{{"clip.webm", []byte{0x1a, 0x45, 0xdf, 0xa3, 1, 2, 3}, "video/webm"}, {"page.html", []byte("<!DOCTYPE HTML><script>alert(1)</script>"), "application/octet-stream"}} {
		in := Input{ClientID: "file-format-identifier", Attachment: &AttachmentInput{Name: test.name, Data: base64.StdEncoding.EncodeToString(test.data)}}
		_, mimeType, err := Validate(&in)
		if err != nil || mimeType != test.want {
			t.Fatalf("file type %s: %s %v", test.name, mimeType, err)
		}
	}
}

func TestNativeMP4BrandDetection(t *testing.T) {
	for _, test := range []struct {
		name string
		data []byte
		want string
	}{
		{"phone isom", append([]byte{0, 0, 0, 20}, []byte("ftypisom\x00\x00\x00\x01avc1")...), "video/mp4"},
		{"browser fragmented iso5", append([]byte{0, 0, 0, 24}, []byte("ftypiso5\x00\x00\x00\x01isomcmfc")...), "video/mp4"},
		{"compatible brand", append([]byte{0, 0, 0, 20}, []byte("ftypzzzz\x00\x00\x00\x01isom")...), "video/mp4"},
		{"truncated box", append([]byte{0, 0, 0, 32}, []byte("ftypisom\x00\x00\x00\x01")...), "application/octet-stream"},
		{"unknown container", append([]byte{0, 0, 0, 16}, []byte("ftypzzzz\x00\x00\x00\x01")...), "application/octet-stream"},
	} {
		t.Run(test.name, func(t *testing.T) {
			input := Input{ClientID: "native-mp4-validation", Attachment: &AttachmentInput{Name: "recording.mp4", Data: base64.StdEncoding.EncodeToString(test.data)}}
			_, got, err := Validate(&input)
			if err != nil || got != test.want {
				t.Fatalf("format=%s want=%s error=%v", got, test.want, err)
			}
		})
	}
}

type chatMemoryFiles struct {
	items map[string][]byte
	mu    sync.Mutex
}

func (s *chatMemoryFiles) Configured() bool { return true }
func (s *chatMemoryFiles) Put(_ context.Context, key string, data []byte, _ string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.items[key] = append([]byte{}, data...)
	return nil
}
func (s *chatMemoryFiles) Get(_ context.Context, key string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]byte{}, s.items[key]...), nil
}
func (s *chatMemoryFiles) Delete(_ context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.items, key)
	return nil
}
