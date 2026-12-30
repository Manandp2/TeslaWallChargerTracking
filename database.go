package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/jackc/pgx/v5"
)

// UpdateTimeScaleDb accepts the vitals, the calculated average price, and the timestamp that price belongs to
func UpdateTimeScaleDb(vitals *Vitals, priceVal float64, priceTime time.Time) {
	ctx := context.Background()
	connStr := os.Getenv("TIMESCALE_DB_URI")
	conn, err := pgx.Connect(ctx, connStr)
	if err != nil {
		fmt.Printf("Unable to connect to database: %v\n", err)
		return
	}
	defer func(conn *pgx.Conn, ctx context.Context) {
		_ = conn.Close(ctx)
	}(conn, ctx)

	// Get the previous wh reading
	var prevWh float64
	err = conn.QueryRow(ctx, "SELECT total_wh FROM charging_history ORDER BY time DESC LIMIT 1").Scan(&prevWh)
	if err != nil {
		// Handle case where table is empty (first run)
		fmt.Printf("SELECT Error (might be first run): %s\n", err)
		prevWh = 0
	}

	var whInLastHour float64
	// Handle counter reset or standard diff
	if vitals.SessionEnergyWh-prevWh < 0 {
		whInLastHour = vitals.SessionEnergyWh
	} else {
		whInLastHour = vitals.SessionEnergyWh - prevWh
	}

	// Insert the price using the SPECIFIC timestamp calculated (e.g. 2:00 PM)
	insertPriceQuery := `INSERT INTO comed_price (time, price) VALUES ($1, $2)`
	_, err = conn.Exec(ctx, insertPriceQuery, priceTime, priceVal)
	if err != nil {
		fmt.Printf("INSERT comed_price Error: %s\n", err)
	} else {
		fmt.Printf("Inserted price %.2f for time %s\n", priceVal, priceTime.Format("15:04"))
	}

	// Insert the charging history using NOW (e.g. 3:10 PM) because this is the current meter reading
	insertHistoryQuery := `INSERT INTO charging_history (time, total_wh, wh_difference) VALUES ($1, $2, $3)`
	_, err = conn.Exec(ctx, insertHistoryQuery, time.Now(), vitals.SessionEnergyWh, whInLastHour)
	if err != nil {
		fmt.Printf("INSERT charging_history Error: %s\n", err)
	} else {
		fmt.Printf("Inserted history: %.2f Wh diff\n", whInLastHour)
	}
}
