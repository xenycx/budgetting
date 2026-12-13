-- name: ListCategories :many
SELECT c.id, c.slug, c.color_slot, c.icon, c.sort,
       COALESCE(ka.name, c.slug)::text AS name_ka,
       COALESCE(en.name, c.slug)::text AS name_en
FROM categories c
LEFT JOIN category_i18n ka ON ka.category_id = c.id AND ka.locale = 'ka'
LEFT JOIN category_i18n en ON en.category_id = c.id AND en.locale = 'en'
WHERE NOT c.archived
ORDER BY c.sort, c.slug;

-- name: GetCategoryBySlug :one
SELECT * FROM categories WHERE slug = $1;

-- name: GetCategory :one
SELECT * FROM categories WHERE id = $1;
