DELETE FROM household_settings;
DELETE FROM category_i18n WHERE category_id IN (SELECT id FROM categories WHERE slug IN ('groceries','utilities','transport','dining','tickets','health'));
DELETE FROM categories WHERE slug IN ('groceries','utilities','transport','dining','tickets','health');
