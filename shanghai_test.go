package chanlun

import (
	"bytes"
	"context"
	"encoding/json"
	"image/png"
	"math"
	"os"
	"os/exec"
	"path/filepath"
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
	for _, tt := range []struct {
		asOf, strokeEnd, segmentEnd       string
		strokeDivergent, segmentDivergent bool
	}{
		{"2024-02-29", "2024-02-28", "2022-04-27", false, false},
		{"2024-04-30", "2024-04-30", "2024-02-05", true, true},
		{"2024-05-31", "2024-05-30", "2024-02-05", false, true},
		{"2026-11-27", "2026-11-26", "2025-04-07", false, false},
	} {
		t.Run("last divergence as of "+tt.asOf, func(t *testing.T) {
			end := 0
			for end < len(candles) && candles[end].Date.Format("2006-01-02") <= tt.asOf {
				end++
			}
			if end == 0 || candles[end-1].Date.Format("2006-01-02") != tt.asOf {
				t.Fatalf("missing Shanghai data for %s", tt.asOf)
			}
			historical, err := Analyze(candles[:end])
			if err != nil {
				t.Fatal(err)
			}
			if len(historical.Strokes) < 3 || len(historical.Segments) < 3 {
				t.Fatal("expected at least three strokes and segments")
			}
			stroke := historical.Strokes[len(historical.Strokes)-1]
			segment := historical.Segments[len(historical.Segments)-1]
			if got := candles[stroke.End.Index].Date.Format("2006-01-02"); got != tt.strokeEnd {
				t.Errorf("last stroke ends on %s, want %s", got, tt.strokeEnd)
			}
			if got := candles[segment.End.Index].Date.Format("2006-01-02"); got != tt.segmentEnd {
				t.Errorf("last segment ends on %s, want %s", got, tt.segmentEnd)
			}
			if got := IsLastStrokeDivergent(historical.Strokes); got != tt.strokeDivergent {
				t.Errorf("last stroke divergence = %v, want %v", got, tt.strokeDivergent)
			}
			if got := IsLastSegmentDivergent(historical.Segments); got != tt.segmentDivergent {
				t.Errorf("last segment divergence = %v, want %v", got, tt.segmentDivergent)
			}
		})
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
	img, err := png.Decode(&pngData)
	if err != nil {
		t.Fatalf("decode PNG: %v", err)
	}
	segmentMoves := segmentStrengths(result.Segments)
	divergences := segmentDivergences(segmentMoves)
	if len(divergences) == 0 {
		t.Fatal("expected a segment divergence")
	}
	maxMagnitude := 0.0
	for _, strength := range segmentMoves {
		maxMagnitude = math.Max(maxMagnitude, strength.Magnitude)
	}
	segment := segmentMoves[divergences[len(divergences)-1].SegmentIndex]
	x := plotLeft + int(math.Round(float64(segment.End.Index)*float64(plotRight-plotLeft)/float64(len(candles)-1)))
	bottom := 900 - 55 - 110 - 90 + 50 + 90 - 8
	top := bottom - int(math.Round((0.3+0.7*math.Sqrt(segment.Magnitude/maxMagnitude))*float64(82-46)))
	if got := img.At(x, top+1); got != chartPending {
		t.Errorf("segment divergence arrow missing at (%d,%d): %v", x, top+1, got)
	}
	if err := RenderHTML(&htmlData, candles, "上证指数"); err != nil {
		t.Fatal(err)
	}
	t.Run("stroke center display", func(t *testing.T) {
		first := 0
		for first < len(candles) && candles[first].Date.Format("2006-01-02") < "2023-11-27" {
			first++
		}
		for _, fixture := range []struct {
			name    string
			candles []Candle
		}{
			{"full history", candles},
			{"three years", candles[first:]},
		} {
			t.Run(fixture.name, func(t *testing.T) {
				var output bytes.Buffer
				if err := RenderHTML(&output, fixture.candles, "上证指数"); err != nil {
					t.Fatal(err)
				}
				data := parseHTMLChartData(t, output.String(), 0)
				for _, expected := range []struct {
					date, end                 string
					displayLow, displayHigh   float64
					analysisLow, analysisHigh float64
				}{
					{"2023-12-21", "2024-02-05", 2882.02, 2976.27, 2882.02, 2976.27},
					{"2024-03-19", "2024-09-18", 2984.12, 3174.27, 2984.12, 3090.05},
				} {
					t.Run(expected.date, func(t *testing.T) {
						for _, center := range data.StrokeCenters {
							start := fixture.candles[center.Start.Index].Date.Format("2006-01-02")
							end := fixture.candles[center.DisplayEnd].Date.Format("2006-01-02")
							if start > expected.date || end < expected.date {
								continue
							}
							if end != expected.end {
								t.Fatalf("display endpoint = %s, want %s", end, expected.end)
							}
							if center.DisplayLow != expected.displayLow || center.DisplayHigh != expected.displayHigh {
								t.Fatalf("display bounds = %v..%v, want %v..%v", center.DisplayLow, center.DisplayHigh, expected.displayLow, expected.displayHigh)
							}
							if center.Low != expected.analysisLow || center.High != expected.analysisHigh {
								t.Fatalf("analysis bounds changed: %v..%v", center.Low, center.High)
							}
							if browser := os.Getenv("CHAN_CHROMIUM"); browser != "" {
								testStrokeCenterInBrowser(t, browser, output.String(), center.Start.Index, center.DisplayEnd, center.DisplayHigh, center.DisplayLow)
							}
							return
						}
						t.Fatalf("stroke center containing %s not found", expected.date)
					})
				}
			})
		}
	})
	if !bytes.Contains(htmlData.Bytes(), []byte("1990-12-19")) ||
		!bytes.Contains(htmlData.Bytes(), []byte(candles[len(candles)-1].Date.Format("2006-01-02"))) {
		t.Error("HTML does not contain the full date range")
	}
	if browser := os.Getenv("CHAN_CHROMIUM"); browser != "" {
		testShanghaiSegmentDivergenceHTML(t, browser, htmlData.String())
	}
	t.Logf("%d candles, %d strokes, %d segments, %d stroke centers, %d segment centers",
		len(candles), len(result.Strokes), len(result.Segments), len(result.StrokeCenters), len(result.Centers))
}

func testShanghaiSegmentDivergenceHTML(t *testing.T, browser, chart string) {
	t.Helper()
	const setup = `<script>
window.requestAnimationFrame = callback => { callback(performance.now()); return 0; };
window.marks = []; window.bars = []; window.arrows = [];
const fillText = CanvasRenderingContext2D.prototype.fillText;
CanvasRenderingContext2D.prototype.fillText = function(text, x, y, ...args) {
  if (text === "背驰") window.marks.push({x, y});
  if (this.textAlign === "right" && this.textBaseline === "middle") window.plotLeft = x + 6;
  return fillText.call(this, text, x, y, ...args);
};
const fillRect = CanvasRenderingContext2D.prototype.fillRect;
CanvasRenderingContext2D.prototype.fillRect = function(x, y, w, h) {
  if (this.fillStyle === "#cd2b2b" || this.fillStyle === "#008b58") window.bars.push({x, y, w, h});
  return fillRect.call(this, x, y, w, h);
};
const lineTo = CanvasRenderingContext2D.prototype.lineTo;
CanvasRenderingContext2D.prototype.lineTo = function(x, y) {
  if (this.fillStyle === "#8c32b4") window.arrows.push({x, y});
  return lineTo.call(this, x, y);
};
</script>`
	const check = `<script>
window.addEventListener("load", () => {
  const root = document.querySelector(".chanlun-chart"), canvas = root.querySelector("canvas");
  const data = JSON.parse(root.querySelector('[data-role="chart-data"]').textContent);
  const start = root.querySelector('[data-role="date-start"]').value;
  const first = data.candles.findIndex(c => c.date.startsWith(start));
  const count = data.candles.length - first;
  const height = canvas.clientHeight;
  const area = Math.min(Math.max(56, Math.min(140, Math.round(height * 0.16))), Math.max(28, height - 120));
  const segmentBottom = height - 38 - 2 * area + 24 + area - 8;
  const width = canvas.clientWidth - 10 - window.plotLeft;
  const leftInset = first === 0 ? Math.min(24, width / 4) : 0, rightInset = Math.min(8, width / 4);
  const visible = data.segmentDivergences.filter(d => d.End.Index >= first);
  const found = visible.some(d => {
    const x = Math.round(window.plotLeft + leftInset + (d.End.Index - first) * (width - leftInset - rightInset) / (count - 1));
    return window.bars.some(bar => x === bar.x + Math.floor(bar.w / 2) &&
      Math.abs(bar.y + bar.h - segmentBottom) < 0.1 &&
      window.marks.some(mark => Math.abs(mark.x - x) < 0.1 && Math.abs(mark.y - (bar.y - 17)) < 0.1) &&
      window.arrows.some(arrow => Math.abs(arrow.x - x) < 0.1 && Math.abs(arrow.y - (bar.y + 1)) < 0.1));
  });
  document.body.dataset.segmentDivergenceTest = found ? "ok" : "missing";
});
</script>`
	html := `<!doctype html><html><head><meta charset="utf-8">` + setup + `</head><body>` + chart + check + `</body></html>`
	dir := t.TempDir()
	path := filepath.Join(dir, "shanghai.html")
	if err := os.WriteFile(path, []byte(html), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, browser, "--headless", "--disable-gpu", "--disable-dev-shm-usage",
		"--user-data-dir="+filepath.Join(dir, "profile"), "--virtual-time-budget=5000", "--dump-dom", "file://"+path)
	dom, err := cmd.Output()
	if err != nil {
		t.Fatalf("browser failed: %v", err)
	}
	if !bytes.Contains(dom, []byte(`data-segment-divergence-test="ok"`)) {
		t.Fatal("segment divergence marker missing from HTML chart")
	}
}
