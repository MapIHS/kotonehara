package config

import (
	"strconv"
	"strings"
)

const defaultDBMaxConns = 10

// dbPoolSize returns the database pool limits. SQLite serializes writes, so it
// gets one connection. For PostgreSQL the default stays at half of Heroku
// essential-0's 20-connection limit, leaving room for the old dyno's pool
// during a restart and for pg:psql; DB_MAX_CONNS (1-100) overrides it.
func dbPoolSize(driver, raw string) (open, idle int) {
	if driver == "sqlite" {
		return 1, 1
	}
	open = defaultDBMaxConns
	if n, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil && n >= 1 && n <= 100 {
		open = n
	}
	return open, max(1, open/2)
}
