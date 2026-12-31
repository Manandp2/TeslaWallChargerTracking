package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/jackc/pgx/v5"
	_ "modernc.org/sqlite"
)

// Times are stored as Unix seconds (UTC).
const sqliteSchema = `
CREATE TABLE IF NOT EXISTS charging_history (
	time          INTEGER PRIMARY KEY,
	total_wh      REAL NOT NULL,
	wh_difference REAL NOT NULL
);
CREATE TABLE IF NOT EXISTS comed_price (
	time  INTEGER PRIMARY KEY,
	price REAL NOT NULL
);
CREATE VIEW IF NOT EXISTS tesla_cost_view AS
SELECT cs.time - cs.time % 3600 AS time, cp.time AS price_time,
      cs.wh_difference, cp.price,
      (cp.price + 6) * cs.wh_difference / 100000 AS cost
FROM charging_history cs
JOIN comed_price cp ON cs.time - cs.time % 3600 = cp.time - cp.time % 3600;
`

// writeSQLite mirrors one write into SQLite. It does nothing if SQLITE_PATH is unset,
// and only logs errors so that a SQLite problem never affects Postgres.
func writeSQLite(query string, args ...any) {
	path := os.Getenv("SQLITE_PATH")
	if path == "" {
		return
	}

	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		fmt.Printf("SQLite open Error: %s\n", err)
		return
	}
	defer db.Close()

	if _, err = db.Exec(sqliteSchema); err != nil {
		fmt.Printf("SQLite schema Error: %s\n", err)
		return
	}
	if _, err = db.Exec(query, args...); err != nil {
		fmt.Printf("SQLite write Error: %s\n", err)
		return
	}
	fmt.Println("Wrote to SQLite")
}

// RecordCharging writes the kwh consumed in the previous hour
func RecordCharging(vitals *Vitals) {
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, os.Getenv("TIMESCALE_DB_URI"))
	if err != nil {
		fmt.Printf("Unable to connect to database: %v\n", err)
		return
	}
	defer conn.Close(ctx)

	// Get the previous wh reading (Postgres is the source of truth for now)
	var prevWh float64
	err = conn.QueryRow(ctx, "SELECT total_wh FROM charging_history ORDER BY time DESC LIMIT 1").Scan(&prevWh)

	if errors.Is(err, pgx.ErrNoRows) {
		prevWh = vitals.SessionEnergyWh // First run, set a baseline
	} else if err != nil {
		fmt.Printf("SELECT Error: %s\n", err)
		return
	}
	whInLastHour := max(vitals.SessionEnergyWh-prevWh, 0)
	now := time.Now()

	// Insert the history
	insertHistoryQuery := `INSERT INTO charging_history (time, total_wh, wh_difference) VALUES ($1, $2, $3)`
	_, err = conn.Exec(ctx, insertHistoryQuery, now, vitals.SessionEnergyWh, whInLastHour)
	if err != nil {
		fmt.Printf("INSERT charging_history Error: %s\n", err)
	} else {
		fmt.Printf("Inserted history: %.2f Wh diff\n", whInLastHour)
	}

	writeSQLite(`INSERT OR REPLACE INTO charging_history (time, total_wh, wh_difference) VALUES (?, ?, ?)`,
		now.Unix(), vitals.SessionEnergyWh, whInLastHour)
}

// RecordPrice writes the electricity price for the previous hour
func RecordPrice(price float64, hour time.Time) {
	// Written first so that a Postgres outage does not lose the SQLite copy
	writeSQLite(`INSERT OR REPLACE INTO comed_price (time, price) VALUES (?, ?)`, hour.Unix(), price)

	ctx := context.Background()
	conn, err := pgx.Connect(ctx, os.Getenv("TIMESCALE_DB_URI"))
	if err != nil {
		fmt.Printf("Unable to connect to database: %v\n", err)
		return
	}
	defer conn.Close(ctx)

	insertPriceQuery := `INSERT INTO comed_price (time, price) VALUES ($1, $2)`
	_, err = conn.Exec(ctx, insertPriceQuery, hour, price)
	if err != nil {
		fmt.Printf("INSERT comed_price Error: %s\n", err)
	} else {
		fmt.Printf("Inserted price %.2f for time %s\n", price, hour.Format("15:04"))
	}
}
