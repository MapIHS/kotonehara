package config

import "testing"

func TestDBPoolSize(t *testing.T) {
	cases := []struct {
		name, driver, raw string
		open, idle        int
	}{
		// Heroku Postgres essential-0 allows 20 connections: 10 leaves room for
		// a restarting dyno's old pool and for pg:psql.
		{"postgres default", "postgres", "", 10, 5},
		{"postgres override", "postgres", "15", 15, 7},
		{"postgres minimum", "postgres", "1", 1, 1},
		{"invalid falls back", "postgres", "abc", 10, 5},
		{"zero falls back", "postgres", "0", 10, 5},
		{"too large falls back", "postgres", "1000", 10, 5},
		{"sqlite always one", "sqlite", "15", 1, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			open, idle := dbPoolSize(tc.driver, tc.raw)
			if open != tc.open || idle != tc.idle {
				t.Fatalf("dbPoolSize(%q, %q) = %d, %d; want %d, %d", tc.driver, tc.raw, open, idle, tc.open, tc.idle)
			}
		})
	}
}

func TestLoadReadsDBMaxConns(t *testing.T) {
	t.Setenv("DB_DRIVER", "postgres")
	t.Setenv("DB_MAX_CONNS", "12")
	cfg := Load()
	if cfg.DBMaxOpenConns != 12 || cfg.DBMaxIdleConns != 6 {
		t.Fatalf("pool = %d/%d, want 12/6", cfg.DBMaxOpenConns, cfg.DBMaxIdleConns)
	}
}
