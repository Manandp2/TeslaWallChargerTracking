package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"time"
)

type Vitals struct {
	SessionEnergyWh float64 `json:"energy_wh"`
}

type HourlyPrice struct {
	MillisUTC string `json:"millisUTC"`
	PriceStr  string `json:"price"`
}

// httpClient has a timeout so that an unresponsive server cannot hang the cron job
var httpClient = &http.Client{Timeout: 30 * time.Second}

// getJSON fetches url and decodes the JSON response into out. Any status other than 200 is an error.
func getJSON(url string, out any) error {
	resp, err := httpClient.Get(url)
	if err != nil {
		return fmt.Errorf("http get error: %w", err)
	}
	defer func(Body io.ReadCloser) {
		_ = Body.Close()
	}(resp.Body)

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected http status: %s", resp.Status)
	}
	if err = json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("json decode error: %w", err)
	}
	return nil
}

// getPreviousHourAverage fetches 5-minute intervals, averages them for the previous hour,
// and returns the average price and the timestamp for the start of that hour.
func getPreviousHourAverage() (float64, time.Time, error) {
	now := time.Now()

	// Truncate the hour
	currentHourTop := time.Date(
		now.Year(), now.Month(), now.Day(),
		now.Hour(), 0, 0, 0, now.Location(),
	)

	// Go to the previous hour
	startWindow := currentHourTop.Add(-1 * time.Hour)
	endWindow := currentHourTop

	fmt.Printf("Calculating average for window: %s to %s\n", startWindow.Format("15:04"), endWindow.Format("15:04"))

	// Get the data
	var fiveMinutePrices []HourlyPrice
	if err := getJSON("https://hourlypricing.comed.com/api?type=5minutefeed", &fiveMinutePrices); err != nil {
		return 0, startWindow, err
	}

	// Calculate the previous hour average
	totalPrice := 0.0
	count := 0

	for _, p := range fiveMinutePrices {
		millis, err := strconv.ParseInt(p.MillisUTC, 10, 64)
		if err != nil {
			continue
		}

		// Convert API time to local time structure
		dataTime := time.Unix(millis/1000, (millis%1000)*1000000)

		// If time is in the window, use it
		if (dataTime.Equal(startWindow) || dataTime.After(startWindow)) && dataTime.Before(endWindow) {
			priceVal, err := strconv.ParseFloat(p.PriceStr, 64)
			if err != nil {
				continue
			}

			totalPrice += priceVal
			count++
		}
	}

	if count == 0 {
		return 0, startWindow, fmt.Errorf("no data points found for window %s", startWindow.Format("15:04"))
	}

	average := totalPrice / float64(count)
	fmt.Printf("Average price for %s: %.2f cents (based on %d data points)\n",
		startWindow.Format("3 PM"), average, count)

	return average, startWindow, nil
}

func getVitals() (Vitals, error) {
	var vitals Vitals
	if err := getJSON("http://192.168.20.5/api/1/lifetime", &vitals); err != nil {
		return Vitals{}, err
	}
	// Saving a missing or zero lifetime total would make the next reading's difference enormous
	if vitals.SessionEnergyWh <= 0 {
		return Vitals{}, fmt.Errorf("invalid energy_wh: %v", vitals.SessionEnergyWh)
	}
	return vitals, nil
}

func main() {

	if len(os.Args) != 2 {
		log.Fatal("usage: TeslaWallChargerTracking tesla|price")
	}
	switch os.Args[1] {
	// should be called at the end of each hour (00:59) for tracking charging for that hour
	case "tesla":
		vitals, err := getVitals()
		if err != nil {
			log.Printf("Error getting vitals: %s\n", err)
			return
		}
		RecordCharging(&vitals)
	// should be called at the beginning of each hour (00:05) for tracking price for the previous hour
	case "price":
		price, hour, err := getPreviousHourAverage()
		if err != nil {
			log.Printf("Error getting price: %s\n", err)
			return
		}
		RecordPrice(price, hour)
	default:
		log.Fatalf("unknown command %q", os.Args[1])
	}
}
