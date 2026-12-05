CREATE TABLE order_cancellation_refunds (
    order_id BIGINT PRIMARY KEY REFERENCES orders(id) ON DELETE CASCADE,
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE FUNCTION queue_order_cancellation_refund() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO order_cancellation_refunds(order_id)
    SELECT NEW.id WHERE EXISTS (
        SELECT 1 FROM payments WHERE order_id = NEW.id AND status = 'paid' AND provider_payment_id <> ''
    ) ON CONFLICT DO NOTHING;
    RETURN NEW;
END;
$$;

CREATE TRIGGER order_cancellation_refund
AFTER UPDATE OF status ON orders FOR EACH ROW
WHEN (OLD.status IS DISTINCT FROM NEW.status AND NEW.status = 'cancelled')
EXECUTE FUNCTION queue_order_cancellation_refund();
