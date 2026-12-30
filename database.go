package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/jackc/pgx/v5"
)

// RecordCharging writes the kwh consumed in the previous hour
func RecordCharging(vitals *Vitals) {
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, os.Getenv("TIMESCALE_DB_URI"))
	if err != nil {
		fmt.Printf("Unable to connect to database: %v\n", err)
		return
	}
	defer conn.Close(ctx)

	// Get the previous wh reading
	var prevWh float64
	err = conn.QueryRow(ctx, "SELECT total_wh FROM charging_history ORDER BY time DESC LIMIT 1").Scan(&prevWh)

	if errors.Is(pgx.ErrNoRows, err) {
		prevWh = vitals.SessionEnergyWh // First run, set a baseline
	} else if err != nil {
		fmt.Printf("SELECT Error: %s\n", err)
		return
	}
	whInLastHour := max(vitals.SessionEnergyWh-prevWh, 0)

	// Insert the history
	insertHistoryQuery := `INSERT INTO charging_history (time, total_wh, wh_difference) VALUES ($1, $2, $3)`
	_, err = conn.Exec(ctx, insertHistoryQuery, time.Now(), vitals.SessionEnergyWh, whInLastHour)
	if err != nil {
		fmt.Printf("INSERT charging_history Error: %s\n", err)
	} else {
		fmt.Printf("Inserted history: %.2f Wh diff\n", whInLastHour)
	}
}

// RecordPrice writes the electricity price for the previous hour
func RecordPrice(price float64, time time.Time) {
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, os.Getenv("TIMESCALE_DB_URI"))
	if err != nil {
		fmt.Printf("Unable to connect to database: %v\n", err)
		return
	}
	defer conn.Close(ctx)

	insertPriceQuery := `INSERT INTO comed_price (time, price) VALUES ($1, $2)`
	_, err = conn.Exec(ctx, insertPriceQuery, time, price)
	if err != nil {
		fmt.Printf("INSERT comed_price Error: %s\n", err)
	} else {
		fmt.Printf("Inserted price %.2f for time %s\n", price, time.Format("15:04"))
	}
}
