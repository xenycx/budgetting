-- Seed categories in the §6.3 palette order (colour follows the category).
INSERT INTO categories (slug, color_slot, icon, sort) VALUES
    ('groceries', 1, 'cart',    1),
    ('utilities', 2, 'bolt',    2),
    ('transport', 3, 'bus',     3),
    ('dining',    4, 'cup',     4),
    ('tickets',   5, 'ticket',  5),
    ('health',    6, 'heart',   6);

INSERT INTO category_i18n (category_id, locale, name)
SELECT c.id, v.locale, v.name
FROM categories c
JOIN (VALUES
    ('groceries', 'ka', 'სურსათი'),
    ('groceries', 'en', 'Groceries'),
    ('utilities', 'ka', 'კომუნალურები'),
    ('utilities', 'en', 'Utilities'),
    ('transport', 'ka', 'ტრანსპორტი'),
    ('transport', 'en', 'Transport'),
    ('dining',    'ka', 'კვება'),
    ('dining',    'en', 'Dining'),
    ('tickets',   'ka', 'ბილეთები და გართობა'),
    ('tickets',   'en', 'Tickets & Events'),
    ('health',    'ka', 'ჯანმრთელობა'),
    ('health',    'en', 'Health')
) AS v(slug, locale, name) ON v.slug = c.slug;

INSERT INTO household_settings (id) VALUES (true);
