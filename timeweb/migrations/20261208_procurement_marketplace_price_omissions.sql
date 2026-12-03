-- Keep the reasons displayed beside each published price list as they were at preparation.
ALTER TABLE procurement_action_batches ADD COLUMN price_omissions JSONB NOT NULL DEFAULT '[]';
