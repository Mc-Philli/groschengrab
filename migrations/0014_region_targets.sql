-- Ziel-Aufteilung des Depots je Region in Prozent (zusammen 100).
CREATE TABLE region_targets (
    region TEXT PRIMARY KEY,
    pct REAL NOT NULL CHECK (pct > 0 AND pct <= 100)
);
