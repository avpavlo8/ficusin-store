-- An explicitly empty storefront gallery must not fall back to shared product photos.
ALTER TABLE product_variants ADD COLUMN site_gallery_explicit boolean NOT NULL DEFAULT false;
