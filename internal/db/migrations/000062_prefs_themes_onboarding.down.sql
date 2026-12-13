ALTER TABLE user_preferences DROP COLUMN onboarded_at;
UPDATE user_preferences SET theme = 'obsidian'
WHERE theme NOT IN ('obsidian', 'dusk', 'wine', 'sea', 'moss');
ALTER TABLE user_preferences DROP CONSTRAINT user_preferences_theme_check;
ALTER TABLE user_preferences ADD CONSTRAINT user_preferences_theme_check
    CHECK (theme IN ('obsidian', 'dusk', 'wine', 'sea', 'moss'));
