package main

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"time"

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

// openDB opens the SQLite database at SQLITE_PATH and creates the schema if needed.
func openDB() (*sql.DB, error) {
	path := os.Getenv("SQLITE_PATH")
	if path == "" {
		return nil, errors.New("SQLITE_PATH is not set")
	}

	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	if _, err = db.Exec(sqliteSchema); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// RecordCharging writes the kwh consumed in the previous hour
func RecordCharging(vitals *Vitals) {
	db, err := openDB()
	if err != nil {
		fmt.Printf("Unable to open database: %v\n", err)
		return
	}
	defer db.Close()

	// Get the previous wh reading
	var prevWh float64
	err = db.QueryRow("SELECT total_wh FROM charging_history ORDER BY time DESC LIMIT 1").Scan(&prevWh)

	if errors.Is(err, sql.ErrNoRows) {
		prevWh = vitals.SessionEnergyWh // First run, set a baseline
	} else if err != nil {
		fmt.Printf("SELECT Error: %s\n", err)
		return
	}
	whInLastHour := max(vitals.SessionEnergyWh-prevWh, 0)

	// Insert the history
	_, err = db.Exec(`INSERT INTO charging_history (time, total_wh, wh_difference) VALUES (?, ?, ?)`,
		time.Now().Unix(), vitals.SessionEnergyWh, whInLastHour)
	if err != nil {
		fmt.Printf("INSERT charging_history Error: %s\n", err)
	} else {
		fmt.Printf("Inserted history: %.2f Wh diff\n", whInLastHour)
	}
}

// RecordPrice writes the electricity price for the previous hour
func RecordPrice(price float64, hour time.Time) {
	db, err := openDB()
	if err != nil {
		fmt.Printf("Unable to open database: %v\n", err)
		return
	}
	defer db.Close()

	// Replace on conflict so that rerunning an hour does not fail or duplicate it
	_, err = db.Exec(`INSERT OR REPLACE INTO comed_price (time, price) VALUES (?, ?)`, hour.Unix(), price)
	if err != nil {
		fmt.Printf("INSERT comed_price Error: %s\n", err)
	} else {
		fmt.Printf("Inserted price %.2f for time %s\n", price, hour.Format("15:04"))
	}
}
