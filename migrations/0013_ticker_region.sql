-- Region je ETF für die Aufteilung im Depot (z. B. Welt, Schweiz, USA).
-- Ohne Eintrag schlägt die App eine Region anhand des Namens vor.
CREATE TABLE ticker_info (
    ticker TEXT PRIMARY KEY,
    region TEXT NOT NULL
);
