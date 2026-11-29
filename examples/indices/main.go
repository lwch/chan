// Command indices renders the Shanghai and Shenzhen indices on one HTML page.
// Run from the repository root: go run ./examples/indices
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"html"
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

func renderIndex(summaries *bytes.Buffer, page *chanlun.HTMLPage, candles []chanlun.Candle, name string) error {
	result, err := chanlun.Analyze(candles)
	if err != nil {
		return fmt.Errorf("%s: analyze: %w", name, err)
	}
	strokeStatus, segmentStatus := "未到三笔", "未到三段"
	if len(result.Strokes) >= 3 {
		strokeStatus = "未背驰"
		if chanlun.IsLastStrokeDivergent(result.Strokes) {
			strokeStatus = "背驰"
		}
	}
	if len(result.Segments) >= 3 {
		segmentStatus = "未背驰"
		if chanlun.IsLastSegmentDivergent(result.Segments) {
			segmentStatus = "背驰"
		}
	}
	if len(candles) == 0 {
		return fmt.Errorf("%s: no candles", name)
	}
	fmt.Fprintf(summaries, `<p class="index-summary">%s · 日期 %s（全部数据）<br>最近笔: %s　|　最近线段: %s</p>`+"\n",
		html.EscapeString(name), candles[len(candles)-1].Date.Format("2006-01-02"), strokeStatus, segmentStatus)
	if err := page.AddChart(candles, name); err != nil {
		return fmt.Errorf("%s: add chart: %w", name, err)
	}
	return nil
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
	page := chanlun.NewHTMLPage()
	var summaries bytes.Buffer
	var output bytes.Buffer
	output.WriteString("<!doctype html>\n<html lang=\"zh-CN\"><head><meta charset=\"utf-8\"><meta name=\"viewport\" content=\"width=device-width, initial-scale=1\"><title>上证指数与深证成指</title><style>.index-summary { max-width: 1736px; margin: 24px auto 0; padding: 12px 16px; border-radius: 8px; background: #f4f7fb; color: #2d323a; font: 14px/1.6 ChartDivergence, ChartChinese, sans-serif; }</style></head><body>\n")
	if err := renderIndex(&summaries, page, shanghai, "上证指数"); err != nil {
		log.Fatal(err)
	}
	if err := renderIndex(&summaries, page, shenzhen, "深证成指"); err != nil {
		log.Fatal(err)
	}
	output.Write(summaries.Bytes())
	if err := page.RenderHTML(&output); err != nil {
		log.Fatal(err)
	}
	output.WriteString("\n</body></html>\n")
	if err := os.WriteFile(*outputPath, output.Bytes(), 0644); err != nil {
		log.Fatal(err)
	}
}
