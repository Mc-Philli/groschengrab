-- Push-Nachrichten: ein Eintrag pro Gerät, das Benachrichtigungen erlaubt hat.
CREATE TABLE push_subscriptions (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id INTEGER NOT NULL REFERENCES users(id),
    endpoint TEXT NOT NULL UNIQUE,
    p256dh TEXT NOT NULL,
    auth TEXT NOT NULL,
    device TEXT,
    created_at TEXT NOT NULL DEFAULT (datetime('now'))
);

-- Einfache Schlüssel/Wert-Einstellungen der App (VAPID-Schlüssel,
-- Benachrichtigungs-Schalter, wann zuletzt woran erinnert wurde).
CREATE TABLE app_settings (
    key TEXT PRIMARY KEY,
    value TEXT NOT NULL
);
