// Command indices renders the Shanghai and Shenzhen indices on one HTML page.
// Run from the repository root: go run ./examples/indices
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	chanlun "github.com/lwch/chan"
)

func loadCandles(path, code string, market int) ([]chanlun.Candle, error) {
	input, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var response struct {
		RC   int `json:"rc"`
		Data struct {
			Code   string   `json:"code"`
			Market int      `json:"market"`
			Klines []string `json:"klines"`
		} `json:"data"`
	}
	if err := json.Unmarshal(input, &response); err != nil {
		return nil, fmt.Errorf("decode %s: %w", path, err)
	}
	if response.RC != 0 || response.Data.Code != code || response.Data.Market != market || len(response.Data.Klines) == 0 {
		return nil, fmt.Errorf("%s: empty, failed, or unexpected index data", path)
	}
	candles := make([]chanlun.Candle, 0, len(response.Data.Klines))
	for i, line := range response.Data.Klines {
		fields := strings.Split(line, ",")
		if len(fields) < 5 {
			return nil, fmt.Errorf("%s: record %d: invalid K line", path, i)
		}
		date, err := time.Parse("2006-01-02", fields[0])
		if err != nil {
			return nil, fmt.Errorf("%s: record %d: %w", path, i, err)
		}
		if len(candles) > 0 && !date.After(candles[len(candles)-1].Date) {
			return nil, fmt.Errorf("%s: record %d: dates are not strictly increasing", path, i)
		}
		var values [4]float64
		for j := range values {
			values[j], err = strconv.ParseFloat(fields[j+1], 64)
			if err != nil {
				return nil, fmt.Errorf("%s: record %d: %w", path, i, err)
			}
		}
		candles = append(candles, chanlun.Candle{Date: date, Open: values[0], Close: values[1], High: values[2], Low: values[3]})
	}
	return candles, nil
}

func main() {
	shanghaiPath := flag.String("shanghai", "testdata/shanghai-index.json", "Shanghai index JSON file")
	shenzhenPath := flag.String("shenzhen", "testdata/shenzhen-index.json", "Shenzhen index JSON file")
	outputPath := flag.String("output", "examples/indices.html", "output HTML file")
	flag.Parse()
	shanghai, err := loadCandles(*shanghaiPath, "000001", 1)
	if err != nil {
		log.Fatal(err)
	}
	shenzhen, err := loadCandles(*shenzhenPath, "399001", 0)
	if err != nil {
		log.Fatal(err)
	}
	var output bytes.Buffer
	output.WriteString("<!doctype html>\n<html lang=\"zh-CN\"><head><meta charset=\"utf-8\"><meta name=\"viewport\" content=\"width=device-width, initial-scale=1\"><title>上证指数与深证成指</title></head><body>\n")
	if err := chanlun.RenderHTML(&output, shanghai, "上证指数"); err != nil {
		log.Fatal(err)
	}
	if err := chanlun.RenderHTML(&output, shenzhen, "深证成指"); err != nil {
		log.Fatal(err)
	}
	output.WriteString("\n</body></html>\n")
	if err := os.WriteFile(*outputPath, output.Bytes(), 0644); err != nil {
		log.Fatal(err)
	}
}
