package chanlun

import (
	"bytes"
	"encoding/json"
	"image/png"
	"math"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestShanghaiIndex(t *testing.T) {
	path := os.Getenv("CHAN_SHANGHAI_DATA")
	if path == "" {
		path = "testdata/shanghai-index.json"
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	var response struct {
		RC   int `json:"rc"`
		Data struct {
			Code   string   `json:"code"`
			Market int      `json:"market"`
			Klines []string `json:"klines"`
		} `json:"data"`
	}
	if err := json.NewDecoder(file).Decode(&response); err != nil {
		t.Fatalf("decode Shanghai index data: %v", err)
	}
	if response.RC != 0 || response.Data.Code != "000001" || response.Data.Market != 1 || len(response.Data.Klines) == 0 {
		t.Fatal("data is empty, the request failed, or the index is not Shanghai Composite")
	}
	candles := make([]Candle, 0, len(response.Data.Klines))
	for i, line := range response.Data.Klines {
		fields := strings.Split(line, ",")
		if len(fields) < 5 {
			t.Fatalf("record %d: expected date, open, close, high, low: %q", i, line)
		}
		date, err := time.Parse("2006-01-02", fields[0])
		if err != nil {
			t.Fatalf("record %d: invalid date: %v", i, err)
		}
		if len(candles) > 0 && !date.After(candles[len(candles)-1].Date) {
			t.Fatalf("record %d: dates are not strictly increasing", i)
		}
		var values [4]float64
		for j := range values {
			values[j], err = strconv.ParseFloat(fields[j+1], 64)
			if err != nil {
				t.Fatalf("record %d: invalid price: %v", i, err)
			}
		}
		candles = append(candles, Candle{Date: date, Open: values[0], Close: values[1], High: values[2], Low: values[3]})
	}
	if candles[0].Date.Format("2006-01-02") != "1990-12-19" ||
		candles[len(candles)-1].Date.Before(time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)) {
		t.Fatal("expected full daily history from 1990-12-19 through at least 2026-11-27")
	}

	result, err := Analyze(candles)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Strokes) == 0 || len(result.Segments) == 0 || len(result.Centers) == 0 || len(result.StrokeCenters) == 0 {
		t.Fatal("expected strokes, segments, and both kinds of centers")
	}
	for i, s := range result.Strokes {
		if s.Start.Index < 0 || s.End.Index >= len(candles) || s.Start.Index >= s.End.Index {
			t.Fatalf("stroke %d: invalid indices: %+v", i, s)
		}
		if i > 0 && (result.Strokes[i-1].End != s.Start || result.Strokes[i-1].Direction == s.Direction) {
			t.Fatalf("stroke %d: discontinuity or repeated direction", i)
		}
		start, end := candles[s.Start.Index], candles[s.End.Index]
		if (s.Direction != Up && s.Direction != Down) ||
			(s.Direction == Up && (s.Start.Price != start.Low || s.End.Price != end.High)) ||
			(s.Direction == Down && (s.Start.Price != start.High || s.End.Price != end.Low)) {
			t.Fatalf("stroke %d: endpoints do not match candles: %+v", i, s)
		}
	}
	for i, s := range result.Segments {
		if s.StartStroke < 0 || s.EndStroke >= len(result.Strokes) || s.EndStroke < s.StartStroke ||
			s.Start != result.Strokes[s.StartStroke].Start || s.End != result.Strokes[s.EndStroke].End {
			t.Fatalf("segment %d: invalid stroke range or endpoints: %+v", i, s)
		}
		if i > 0 && (result.Segments[i-1].EndStroke+1 != s.StartStroke || result.Segments[i-1].Direction == s.Direction) {
			t.Fatalf("segment %d: discontinuity or repeated direction", i)
		}
		low, high := math.Min(s.Start.Price, s.End.Price), math.Max(s.Start.Price, s.End.Price)
		for j := s.StartStroke; j <= s.EndStroke; j++ {
			stroke := result.Strokes[j]
			if math.Min(stroke.Start.Price, stroke.End.Price) < low || math.Max(stroke.Start.Price, stroke.End.Price) > high {
				t.Fatalf("segment %d: stroke %d exceeds its endpoints", i, j)
			}
		}
	}
	for i, c := range result.Centers {
		if c.StartSegment < 0 || c.EndSegment >= len(result.Segments) || c.EndSegment-c.StartSegment < 2 {
			t.Fatalf("center %d: invalid segment range: %+v", i, c)
		}
		low, high := math.Inf(-1), math.Inf(1)
		for j := c.StartSegment; j < c.StartSegment+3; j++ {
			s := result.Segments[j]
			low = math.Max(low, math.Min(s.Start.Price, s.End.Price))
			high = math.Min(high, math.Max(s.Start.Price, s.End.Price))
		}
		if c.Low != low || c.High != high || low >= high ||
			c.Start != result.Segments[c.StartSegment].Start || c.End != result.Segments[c.EndSegment].End {
			t.Fatalf("center %d: invalid overlap or endpoints: %+v", i, c)
		}
		for j := c.StartSegment + 3; j <= c.EndSegment; j++ {
			s := result.Segments[j]
			if math.Max(s.Start.Price, s.End.Price) <= low || math.Min(s.Start.Price, s.End.Price) >= high {
				t.Fatalf("center %d: segment %d does not overlap", i, j)
			}
		}
		for i, c := range result.StrokeCenters {
			if c.StartStroke < 0 || c.EndStroke >= len(result.Strokes) || c.EndStroke-c.StartStroke < 2 {
				t.Fatalf("stroke center %d: invalid stroke range: %+v", i, c)
			}
			low, high := math.Inf(-1), math.Inf(1)
			for j := c.StartStroke; j < c.StartStroke+3; j++ {
				s := result.Strokes[j]
				low = math.Max(low, math.Min(s.Start.Price, s.End.Price))
				high = math.Min(high, math.Max(s.Start.Price, s.End.Price))
			}
			if c.Low != low || c.High != high || low >= high ||
				c.Start != result.Strokes[c.StartStroke].Start || c.End != result.Strokes[c.EndStroke].End {
				t.Fatalf("stroke center %d: invalid overlap or endpoints: %+v", i, c)
			}
			for j := c.StartStroke + 3; j <= c.EndStroke; j++ {
				s := result.Strokes[j]
				if math.Max(s.Start.Price, s.End.Price) <= low || math.Min(s.Start.Price, s.End.Price) >= high {
					t.Fatalf("stroke center %d: stroke %d does not overlap", i, j)
				}
			}
		}
	}
	want := []struct {
		start, end           string
		startPrice, endPrice float64
	}{
		{"2018-01-29", "2019-01-04", 3587.03, 2440.91},
		{"2022-04-27", "2022-07-05", 2863.65, 3424.84},
		{"2022-07-05", "2024-02-05", 3424.84, 2635.09},
		{"2024-02-05", "2024-10-08", 2635.09, 3674.40},
	}
	for _, w := range want {
		found := false
		for _, s := range result.Segments {
			if candles[s.Start.Index].Date.Format("2006-01-02") == w.start &&
				candles[s.End.Index].Date.Format("2006-01-02") == w.end &&
				s.Start.Price == w.startPrice && s.End.Price == w.endPrice {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("missing segment %s %.2f -> %s %.2f", w.start, w.startPrice, w.end, w.endPrice)
		}
	}
	var pngData, htmlData bytes.Buffer
	if err := RenderPNG(&pngData, candles, 1600, 900); err != nil {
		t.Fatal(err)
	}
	if _, err := png.Decode(&pngData); err != nil {
		t.Fatalf("decode PNG: %v", err)
	}
	if err := RenderHTML(&htmlData, candles, "上证指数"); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(htmlData.Bytes(), []byte("1990-12-19")) ||
		!bytes.Contains(htmlData.Bytes(), []byte(candles[len(candles)-1].Date.Format("2006-01-02"))) {
		t.Error("HTML does not contain the full date range")
	}
	t.Logf("%d candles, %d strokes, %d segments, %d stroke centers, %d segment centers",
		len(candles), len(result.Strokes), len(result.Segments), len(result.StrokeCenters), len(result.Centers))
}
