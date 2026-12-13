-- More colour themes, and a first-run guide flag per user.
ALTER TABLE user_preferences DROP CONSTRAINT user_preferences_theme_check;
ALTER TABLE user_preferences ADD CONSTRAINT user_preferences_theme_check
    CHECK (theme IN ('obsidian', 'dusk', 'wine', 'sea', 'moss', 'honey', 'plum', 'river', 'snow', 'contrast'));

-- NULL = the first-run guide has not been finished or skipped yet.
ALTER TABLE user_preferences ADD COLUMN onboarded_at TIMESTAMPTZ;

-- Everyone who already uses the app has, in effect, finished onboarding.
UPDATE user_preferences SET onboarded_at = now();
INSERT INTO user_preferences (user_id, locale, onboarded_at)
SELECT u.id, CASE WHEN u.locale IN ('ka', 'en') THEN u.locale ELSE 'ka' END, now()
FROM users u
WHERE NOT EXISTS (SELECT 1 FROM user_preferences p WHERE p.user_id = u.id);
