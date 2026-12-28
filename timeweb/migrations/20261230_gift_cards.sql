-- Saby issues the fiscal advance and settles it. Website holds never record a payment.
CREATE TABLE gift_cards (
 code text PRIMARY KEY CHECK(code ~ '^[0-9]{12}$'),
 pin_hash bytea NOT NULL,
 saby_number text NOT NULL UNIQUE,
 face bigint NOT NULL CHECK(face BETWEEN 100 AND 100000000),
 balance bigint NOT NULL CHECK(balance BETWEEN 0 AND face),
 recipient text NOT NULL, sender text NOT NULL, greeting text NOT NULL,
 blocked boolean NOT NULL DEFAULT false,
 version integer NOT NULL DEFAULT 1,
 created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE gift_actions (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 code text NOT NULL REFERENCES gift_cards(code),
 actor bigint REFERENCES customers(id),
 kind text NOT NULL CHECK(kind IN ('issue','hold','claim','release','cancel','spend','block','unblock','restore','refund','repin')),
 amount bigint NOT NULL CHECK(amount>=0),
 receipt text UNIQUE,
 order_id bigint REFERENCES orders(id),
 created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX gift_actions_card ON gift_actions(code,id);
CREATE INDEX gift_actions_order ON gift_actions(order_id) WHERE order_id IS NOT NULL;
CREATE TABLE gift_holds (
 code text PRIMARY KEY REFERENCES gift_cards(code),
 amount bigint NOT NULL CHECK(amount>0),
 order_id bigint UNIQUE REFERENCES orders(id),
 cashier bigint REFERENCES customers(id),
 created_at timestamptz NOT NULL DEFAULT now(),
 CHECK (order_id IS NOT NULL OR cashier IS NOT NULL)
);
-- Only release unclaimed web reservations. Once claimed, check the fiscal
-- receipt before releasing, even if a workstation disconnects.
CREATE FUNCTION gift_order_cancel() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.status='cancelled' AND OLD.status IS DISTINCT FROM NEW.status THEN
   WITH released AS (DELETE FROM gift_holds WHERE order_id=NEW.id AND cashier IS NULL RETURNING *)
   INSERT INTO gift_actions(code,kind,amount,order_id) SELECT code,'cancel',amount,order_id FROM released;
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER gift_cancel AFTER UPDATE OF status ON orders FOR EACH ROW EXECUTE FUNCTION gift_order_cancel();
