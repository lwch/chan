package chanlun

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode"

	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
)

func htmlTestCandles() []Candle {
	turns := []float64{0, 10, 5, 12, 7, 9, 4, 8, 2, 6, 3, 7, 4, 6, 3}
	prices := []float64{1, turns[0]}
	for i := 1; i < len(turns); i++ {
		for step := 1; step <= 4; step++ {
			prices = append(prices, turns[i-1]+(turns[i]-turns[i-1])*float64(step)/4)
		}
	}
	prices = append(prices, turns[len(turns)-1]+1)
	candles := make([]Candle, len(prices))
	for i, p := range prices {
		candles[i] = Candle{
			Date: time.Date(2024, 1, 1+i, 0, 0, 0, 0, time.UTC),
			Open: p, High: p + 0.1, Low: p - 0.1, Close: p,
		}
	}
	return candles
}

var chartDataScript = regexp.MustCompile(`(?s)<script type="application/json" data-role="chart-data"[^>]*>(.*?)</script>`)

func parseHTMLChartData(t *testing.T, source string, index int) htmlChart {
	t.Helper()
	matches := chartDataScript.FindAllStringSubmatch(source, -1)
	if index < 0 || index >= len(matches) {
		t.Fatalf("chart data block %d missing", index)
	}
	var data htmlChart
	if err := json.Unmarshal([]byte(matches[index][1]), &data); err != nil {
		t.Fatalf("invalid chart data: %v", err)
	}
	return data
}

func TestRenderHTMLData(t *testing.T) {
	candles := htmlTestCandles()
	result, err := Analyze(candles)
	if err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	if err := RenderHTML(&output, candles, `标题 <script>alert("x")</script>`); err != nil {
		t.Fatal(err)
	}
	html := output.String()
	if regexp.MustCompile(`(?i)(<!doctype|</?(html|head|body|title|meta)[\s/>])`).MatchString(html) {
		t.Fatal("HTML fragment must not contain document-level tags")
	}
	if !strings.Contains(html, `data-title="标题 &lt;script&gt;alert(&#34;x&#34;)&lt;/script&gt;"`) {
		t.Fatal("title missing or not HTML-escaped")
	}
	if strings.Contains(html, `data-role="range"`) {
		t.Fatal("HTML fragment must not display the candle count")
	}
	legendStart := strings.Index(html, `<div class="legend">`)
	if legendStart < 0 {
		t.Fatal("chart legend missing")
	}
	legendEnd := strings.Index(html[legendStart:], `</div>`)
	if legendEnd < 0 {
		t.Fatal("chart legend missing")
	}
	legend := html[legendStart : legendStart+legendEnd]
	if strings.Contains(legend, "笔涨跌") || strings.Contains(legend, "背驰") ||
		!strings.Contains(legend, `data-role="stroke-legend"`) {
		t.Fatal("unexpected chart legend")
	}
	if !strings.Contains(html, `data:font/ttf;base64,`) || strings.Contains(html, "ZgotmplZ") ||
		strings.Contains(html, `<script src=`) {
		t.Fatal("HTML must contain a usable embedded font and no external script")
	}
	data := parseHTMLChartData(t, html, 0)
	if len(data.Candles) != len(candles) || data.Candles[0].Date != "2024-01-01" ||
		data.Candles[0].Open != candles[0].Open || data.Candles[0].High != candles[0].High ||
		data.Candles[0].Low != candles[0].Low || data.Candles[0].Close != candles[0].Close {
		t.Fatalf("incorrect candle data: %+v", data.Candles)
	}
	if !reflect.DeepEqual(data.Strokes, result.Strokes) ||
		!reflect.DeepEqual(data.StrokeMoves, strokeStrengths(result.Strokes)) ||
		!reflect.DeepEqual(data.Divergences, strokeDivergences(strokeStrengths(result.Strokes))) ||
		!reflect.DeepEqual(data.Segments, result.Segments) ||
		!reflect.DeepEqual(data.SegmentMoves, segmentStrengths(result.Segments)) ||
		!reflect.DeepEqual(data.SegmentDivergences, segmentDivergences(segmentStrengths(result.Segments))) {
		t.Fatalf("chart structures differ from analysis: %+v", data)
	}
	if len(data.Centers) != len(result.Centers) || len(data.StrokeCenters) != len(result.StrokeCenters) {
		t.Fatal("chart centers differ from analysis")
	}
	for i, center := range data.Centers {
		if center.Center != result.Centers[i] {
			t.Fatalf("chart center %d differs from analysis", i)
		}
	}
	for i, center := range data.StrokeCenters {
		if center.StrokeCenter != result.StrokeCenters[i] {
			t.Fatalf("chart stroke center %d differs from analysis", i)
		}
	}
	startPoint, endPoint, ok := pendingSegment(result.Strokes, result.Segments)
	if !ok || len(data.Pending) != 1 || data.Pending[0].Start != startPoint || data.Pending[0].End != endPoint {
		t.Fatalf("incorrect pending segment: %+v", data.Pending)
	}
}

func TestPendingHTMLMovementComparison(t *testing.T) {
	confirmed := []StrokeStrength{
		movementStrength(Up, Point{0, 60}, Point{5, 85}),
		movementStrength(Down, Point{5, 85}, Point{15, 50}),
		movementStrength(Up, Point{15, 50}, Point{25, 100}),
	}
	for _, tt := range []struct {
		name       string
		start, end Point
		previous   *StrokeStrength
		direction  Direction
		divergent  bool
	}{
		{"rising divergence", Point{15, 80}, Point{20, 90}, &confirmed[0], Up, true},
		{"falling new low", Point{25, 55}, Point{30, 45}, &confirmed[1], Down, true},
		{"no new extreme", Point{25, 80}, Point{30, 95}, &confirmed[2], Up, false},
		{"equal magnitude", Point{25, 75}, Point{30, 125}, &confirmed[2], Up, false},
		{"no earlier match", Point{0, 50}, Point{3, 60}, nil, Up, false},
		{"flat", Point{25, 50}, Point{30, 50}, nil, 0, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := pendingHTMLMovement(tt.start, tt.end, confirmed)
			if got.Direction != tt.direction || got.Start != tt.start || got.End != tt.end ||
				got.Magnitude != math.Abs(tt.end.Price-tt.start.Price) ||
				!reflect.DeepEqual(got.Previous, tt.previous) || got.Divergent != tt.divergent {
				t.Fatalf("pending movement = %+v, previous = %+v", got, got.Previous)
			}
		})
	}
}

func TestCenterDisplayEnd(t *testing.T) {
	for _, tt := range []struct {
		name       string
		start, end float64
		want       int
	}{
		{"leaves above", 5, 11, 1},
		{"leaves below", 5, -1, 1},
		{"leaves from boundary", 10, 11, 1},
		{"ends inside", 5, 8, 2},
		{"ends on boundary", 5, 10, 2},
		{"crosses from outside", -1, 11, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := centerDisplayEnd(Point{1, tt.start}, Point{2, tt.end}, 0, 10)
			if got.Index != tt.want {
				t.Fatalf("display endpoint = %+v, want index %d", got, tt.want)
			}
		})
	}
}

func TestCenterDisplayBounds(t *testing.T) {
	strokes := strokesFromPrices(1, 10, 4, 12, 5, 11, 6, 20)
	end, low, high := centerDisplayBounds(strokes, 4, 10, func(s Stroke) (Point, Point) {
		return s.Start, s.End
	})
	if end != (Point{6, 6}) || low != 4 || high != 12 {
		t.Fatalf("display bounds = (%+v, %v, %v), want (point 6, 4, 12)", end, low, high)
	}
	strokes = strokesFromPrices(1, 10, 4, 8)
	end, low, high = centerDisplayBounds(strokes, 4, 8, func(s Stroke) (Point, Point) {
		return s.Start, s.End
	})
	if end != (Point{3, 8}) || low != 4 || high != 10 {
		t.Fatalf("display bounds without departure = (%+v, %v, %v), want (point 3, 4, 10)", end, low, high)
	}
	strokes = strokesFromPrices(1, 10, 4, 12, 3, 11, -2, 20)
	end, low, high = centerDisplayBounds(strokes, 4, 10, func(s Stroke) (Point, Point) {
		return s.Start, s.End
	})
	if end != (Point{6, -2}) || low != 4 || high != 12 {
		t.Fatalf("display bounds after extension = (%+v, %v, %v), want (point 6, 4, 12)", end, low, high)
	}
	strokes = strokesFromPrices(0, 10, 4, 20)
	end, low, high = centerDisplayBounds(strokes, 4, 10, func(s Stroke) (Point, Point) {
		return s.Start, s.End
	})
	if end != (Point{2, 4}) || low != 4 || high != 10 {
		t.Fatalf("display bounds before departure = (%+v, %v, %v), want (point 2, 4, 10)", end, low, high)
	}
}

func TestShenzhenAprilStrokeCenterDisplayEnd(t *testing.T) {
	input, err := os.ReadFile("testdata/shenzhen-index.json")
	if err != nil {
		t.Fatal(err)
	}
	var response struct {
		Data struct {
			Klines []string `json:"klines"`
		} `json:"data"`
	}
	if err := json.Unmarshal(input, &response); err != nil {
		t.Fatal(err)
	}
	candles := make([]Candle, 0, len(response.Data.Klines))
	for i, line := range response.Data.Klines {
		fields := strings.Split(line, ",")
		if len(fields) < 5 {
			t.Fatalf("record %d: invalid K line", i)
		}
		date, err := time.Parse("2006-01-02", fields[0])
		if err != nil {
			t.Fatal(err)
		}
		var values [4]float64
		for j := range values {
			values[j], err = strconv.ParseFloat(fields[j+1], 64)
			if err != nil {
				t.Fatal(err)
			}
		}
		candles = append(candles, Candle{Date: date, Open: values[0], Close: values[1], High: values[2], Low: values[3]})
	}
	var output bytes.Buffer
	if err := RenderHTML(&output, candles, "深证成指"); err != nil {
		t.Fatal(err)
	}
	data := parseHTMLChartData(t, output.String(), 0)
	for _, center := range data.StrokeCenters {
		if candles[center.Start.Index].Date.Format("2006-01-02") != "2025-04-09" {
			continue
		}
		if got := candles[center.DisplayEnd].Date.Format("2006-01-02"); got != "2025-06-23" {
			t.Fatalf("display endpoint = %s, want 2025-06-23", got)
		}
		if got := candles[center.End.Index].Date.Format("2006-01-02"); got != "2025-10-09" {
			t.Fatalf("analysis endpoint changed: %s", got)
		}
		if center.DisplayHigh != 10418.44 || center.DisplayLow != 9799.65 {
			t.Fatalf("display price bounds = %v..%v, want 9799.65..10418.44", center.DisplayLow, center.DisplayHigh)
		}
		if center.High != 9990.03 || center.Low != 9799.65 {
			t.Fatalf("analysis price bounds changed: %v..%v", center.Low, center.High)
		}
		if browser := os.Getenv("CHAN_CHROMIUM"); browser != "" {
			testStrokeCenterInBrowser(t, browser, output.String(), center.Start.Index, center.DisplayEnd, center.DisplayHigh, center.DisplayLow)
		}
		return
	}
	t.Fatal("April 2025 stroke center not found")
}

func testStrokeCenterInBrowser(t *testing.T, browser, chart string, start, end int, high, low float64) {
	t.Helper()
	const setup = `<script>
window.requestAnimationFrame = callback => { callback(performance.now()); return 0; };
window.centerRects = [];
const fillText = CanvasRenderingContext2D.prototype.fillText;
CanvasRenderingContext2D.prototype.fillText = function(text, x, y, ...args) {
  if (this.textAlign === "right" && this.textBaseline === "middle") window.plotLeft = x + 6;
  return fillText.call(this, text, x, y, ...args);
};
const strokeRect = CanvasRenderingContext2D.prototype.strokeRect;
CanvasRenderingContext2D.prototype.strokeRect = function(x, y, w, h) {
  if (this.strokeStyle === "#0087a5") window.centerRects.push({x, right: x + w, y, bottom: y + h});
  return strokeRect.call(this, x, y, w, h);
};
</script>`
	check := fmt.Sprintf(`<script>
window.addEventListener("load", () => {
  const root = document.querySelector(".chanlun-chart"), canvas = root.querySelector("canvas");
  const data = JSON.parse(root.querySelector('[data-role="chart-data"]').textContent);
  const first = data.candles.findIndex(c => c.date.startsWith(root.querySelector('[data-role="date-start"]').value));
  const width = canvas.clientWidth - 10 - window.plotLeft;
  const leftInset = first === 0 ? Math.min(24, width / 4) : 0, rightInset = Math.min(8, width / 4);
  const x = index => window.plotLeft + leftInset + (index - first) * (width - leftInset - rightInset) / (data.candles.length - first - 1);
  const candles = data.candles.slice(first), max = Math.max(...candles.map(c => c.High)), min = Math.min(...candles.map(c => c.Low));
  const height = canvas.clientHeight, area = Math.min(Math.max(56, Math.min(140, Math.round(height * 0.16))), Math.max(28, height - 120));
  const y = price => 16 + (max - price) / (max - min) * (height - 38 - 2 * area - 16);
  const found = window.centerRects.some(rect => Math.abs(rect.x - x(%d)) < 0.1 && Math.abs(rect.right - x(%d)) < 0.1 &&
    Math.abs(rect.y - y(%g)) < 0.1 && Math.abs(rect.bottom - y(%g)) < 0.1);
  document.body.dataset.centerTest = found ? "ok" : "missing";
});
</script>`, start, end, high, low)
	html := `<!doctype html><html><head><meta charset="utf-8">` + setup + `</head><body>` + chart + check + `</body></html>`
	dir := t.TempDir()
	path := filepath.Join(dir, "shenzhen.html")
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
	if !bytes.Contains(dom, []byte(`data-center-test="ok"`)) {
		t.Fatal("stroke center was not drawn at the expected bounds")
	}
}

func TestHTMLPageSharesAssets(t *testing.T) {
	candles := htmlTestCandles()
	page := NewHTMLPage()
	for _, title := range []string{"第一个图表", "第二个图表"} {
		if err := page.AddChart(candles, title); err != nil {
			t.Fatal(err)
		}
	}
	var output bytes.Buffer
	if err := page.RenderHTML(&output); err != nil {
		t.Fatal(err)
	}
	rendered := output.String()
	if strings.Count(rendered, "<style>") != 1 ||
		strings.Count(rendered, `<template data-role="chart-template">`) != 1 ||
		strings.Count(rendered, `<div class="panel">`) != 1 ||
		strings.Count(rendered, `"use strict";`) != 1 ||
		strings.Count(rendered, `@font-face{font-family:ChartChinese;`) != 1 ||
		strings.Count(rendered, `@font-face{font-family:ChartDivergence;`) != 1 ||
		len(chartDataScript.FindAllStringSubmatch(rendered, -1)) != 2 {
		t.Fatal("page should emit shared assets once and one data block per chart")
	}
	for i, title := range []string{"第一个图表", "第二个图表"} {
		data := parseHTMLChartData(t, rendered, i)
		if len(data.Candles) != len(candles) ||
			!strings.Contains(rendered, `data-title="`+title+`"`) {
			t.Fatalf("chart %d missing title or data", i)
		}
	}
	var first, second bytes.Buffer
	if err := RenderHTML(&first, candles, "第一个图表"); err != nil {
		t.Fatal(err)
	}
	if err := RenderHTML(&second, candles, "第二个图表"); err != nil {
		t.Fatal(err)
	}
	if output.Len() >= first.Len()+second.Len() {
		t.Fatalf("page did not reduce repeated HTML: page %d, separate charts %d",
			output.Len(), first.Len()+second.Len())
	}
}

func TestRenderHTMLErrors(t *testing.T) {
	candles := []Candle{{Open: 1, High: 2, Low: 0, Close: 1}}
	if err := RenderHTML(nil, candles, "标题"); err == nil {
		t.Fatal("expected nil writer error")
	}
	var output bytes.Buffer
	if err := RenderHTML(&output, nil, "标题"); err == nil || output.Len() != 0 {
		t.Fatalf("expected empty-input error without output: %v", err)
	}
	if err := RenderHTML(&output, []Candle{{Open: 3, High: 2, Low: 0}}, "标题"); err == nil || output.Len() != 0 {
		t.Fatalf("expected invalid candle error without output: %v", err)
	}
	if err := RenderHTML(failingWriter{io.ErrClosedPipe}, candles, "标题"); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("expected writer error, got %v", err)
	}
	if err := RenderHTML(&output, candles, ""); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), `data-title="">`) {
		t.Fatal("empty title must remain empty")
	}
	if err := NewHTMLPage().RenderHTML(&output); err == nil {
		t.Fatal("expected empty HTML page error")
	}
}

func TestRenderHTMLConcurrent(t *testing.T) {
	for i := 0; i < 8; i++ {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			t.Parallel()
			title := "chart " + t.Name() + ` <unsafe>`
			var output bytes.Buffer
			if err := RenderHTML(&output, htmlTestCandles(), title); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(output.String(), "chart "+t.Name()+" &lt;unsafe&gt;") {
				t.Fatal("missing or unescaped chart title")
			}
		})
	}
}

func TestRenderHTMLPendingMovementDetails(t *testing.T) {
	browser := os.Getenv("CHAN_CHROMIUM")
	if browser == "" {
		t.Skip("set CHAN_CHROMIUM to run the browser interaction test")
	}
	candles := make([]Candle, 100)
	for i := range candles {
		candles[i] = Candle{Open: 50, High: 100, Low: 0, Close: 50}
	}
	var output bytes.Buffer
	if err := RenderHTML(&output, candles, ""); err != nil {
		t.Fatal(err)
	}
	data := parseHTMLChartData(t, output.String(), 0)
	data.StrokeMoves = []StrokeStrength{
		movementStrength(Up, Point{0, 60}, Point{15, 85}),
		movementStrength(Down, Point{15, 85}, Point{25, 50}),
	}
	data.SegmentMoves = []StrokeStrength{movementStrength(Up, Point{0, 60}, Point{15, 85})}
	pendingStroke := pendingHTMLMovement(Point{35, 80}, Point{45, 90}, data.StrokeMoves)
	data.PendingStroke = &pendingStroke
	data.Pending = []htmlPendingMovement{
		pendingHTMLMovement(Point{50, 70}, Point{60, 90}, data.SegmentMoves),
		pendingHTMLMovement(Point{65, 20}, Point{75, 10}, data.SegmentMoves),
		pendingHTMLMovement(Point{80, 80}, Point{90, 84}, data.SegmentMoves),
	}
	encoded, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	chart := chartDataScript.ReplaceAllStringFunc(output.String(), func(script string) string {
		return script[:strings.Index(script, ">")+1] + string(encoded) + "</script>"
	})
	const setup = `<script>
window.requestAnimationFrame = callback => { callback(performance.now()); return 0; };
window.plotLeft = 0; window.highlights = []; window.highlightBars = 0;
const fillText = CanvasRenderingContext2D.prototype.fillText;
CanvasRenderingContext2D.prototype.fillText = function(text, x, y, ...args) {
  if (this.textAlign === "right" && this.textBaseline === "middle") window.plotLeft = x + 6;
  return fillText.call(this, text, x, y, ...args);
};
const stroke = CanvasRenderingContext2D.prototype.stroke;
CanvasRenderingContext2D.prototype.stroke = function(...args) {
  if (this.strokeStyle === "#e39a00" && this.lineWidth === 3) window.highlights.push(this.getLineDash());
  return stroke.apply(this, args);
};
const fillRect = CanvasRenderingContext2D.prototype.fillRect;
CanvasRenderingContext2D.prototype.fillRect = function(...args) {
  if (this.fillStyle === "#e39a00") window.highlightBars++;
  return fillRect.apply(this, args);
};
</script>`
	const check = `<script>
window.addEventListener("load", () => {
  try {
    const check = (condition, message) => { if (!condition) throw new Error(message); };
    const root = document.querySelector(".chanlun-chart"), el = role => root.querySelector('[data-role="' + role + '"]');
    const canvas = el("chart"), rect = canvas.getBoundingClientRect();
    const data = JSON.parse(el("chart-data").textContent);
    const height = canvas.clientHeight, area = Math.min(Math.max(56, Math.min(140, Math.round(height * 0.16))), Math.max(28, height - 120));
    const bottom = height - 38 - area * 2, width = canvas.clientWidth - 10 - window.plotLeft;
    const x = index => window.plotLeft + Math.min(24, width / 4) + index *
      (width - Math.min(24, width / 4) - Math.min(8, width / 4)) / (data.candles.length - 1);
    const y = price => 16 + (100 - price) / 100 * (bottom - 16);
    canvas.setPointerCapture = () => {};
    function inspect(item, type = "mouse") {
      const px = x((item.Start.Index + item.End.Index) / 2), py = y((item.Start.Price + item.End.Price) / 2);
      const event = kind => canvas.dispatchEvent(new PointerEvent(kind, {pointerId: 7, pointerType: type, button: 0,
        clientX: rect.left + px, clientY: rect.top + py, bubbles: true}));
      window.highlights = []; window.highlightBars = 0;
      if (type === "touch") { event("pointerdown"); event("pointerup"); } else event("pointermove");
    }
    function verify(item, label, previous, divergence) {
      const lines = el("tooltip").textContent.split("\n");
      check(!el("tooltip").hidden && lines[0] === "未确认" + (item.Direction > 0 ? "上涨" : "下跌") + label &&
        lines[1] === "持续周期：" + (item.End.Index - item.Start.Index + 1) &&
        lines[2] === "当前力度：" + item.Magnitude.toFixed(2) &&
        lines[3] === "前一同向" + label + "力度：" + (previous === null ? "--" : previous.toFixed(2)) &&
        lines[4] === "背驰：" + divergence + "（暂定）" && lines.length === 5,
        "incorrect pending details: " + lines.join(" / "));
      check(window.highlights.length === 1 && window.highlights[0].join(",") === "7,5" && window.highlightBars === 0,
        "pending line not highlighted as dashed or created a bar");
    }
    inspect(data.pendingStroke);
    verify(data.pendingStroke, "笔", 25, "是");
    inspect(data.pending[0], "touch");
    verify(data.pending[0], "线段", 25, "是");
    inspect(data.pending[1]);
    verify(data.pending[1], "线段", null, "无法判断");
    inspect(data.pending[2]);
    verify(data.pending[2], "线段", 25, "否");
    inspect(data.pendingStroke);
    el("strokes").closest("label").click();
    check(el("tooltip").hidden, "disabling strokes did not clear pending stroke");
    inspect(data.pendingStroke);
    check(!el("tooltip").textContent.includes("未确认"), "hidden pending stroke responded");
    inspect(data.pending[0]);
    verify(data.pending[0], "线段", 25, "是");
    canvas.dispatchEvent(new PointerEvent("pointerleave", {pointerType: "mouse"}));
    check(el("tooltip").hidden, "pending hover did not clear");
    document.body.dataset.pendingTest = "ok";
  } catch (error) {
    document.body.dataset.pendingTest = "error:" + error.message;
  }
});
</script>`
	html := `<!doctype html><html><head><meta charset="utf-8">` + setup + `</head><body>` + chart + check + `</body></html>`
	dir := t.TempDir()
	path := filepath.Join(dir, "pending.html")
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
	if !bytes.Contains(dom, []byte(`data-pending-test="ok"`)) {
		start := bytes.Index(dom, []byte("data-pending-test="))
		if start >= 0 {
			end := bytes.IndexByte(dom[start:], '>')
			if end > 0 {
				t.Fatalf("browser pending test failed: %s", dom[start:start+end])
			}
		}
		t.Fatal("browser pending test did not complete")
	}
}

func TestRenderHTMLMovementDetails(t *testing.T) {
	browser := os.Getenv("CHAN_CHROMIUM")
	if browser == "" {
		t.Skip("set CHAN_CHROMIUM to run the browser interaction test")
	}
	candles := htmlTestCandles()
	for i := range candles {
		candles[i].Open *= 1.012345
		candles[i].High *= 1.012345
		candles[i].Low *= 1.012345
		candles[i].Close *= 1.012345
	}
	var output bytes.Buffer
	if err := RenderHTML(&output, candles, ""); err != nil {
		t.Fatal(err)
	}
	const setup = `<script>
window.requestAnimationFrame = callback => { callback(performance.now()); return 0; };
window.bars = []; window.numericLabels = []; window.plotLeft = 0;
window.highlights = []; window.highlightLines = []; window.paths = new WeakMap();
const fillText = CanvasRenderingContext2D.prototype.fillText;
CanvasRenderingContext2D.prototype.fillText = function(text, x, y, ...args) {
  if (this.textAlign === "right" && this.textBaseline === "middle") window.plotLeft = x + 6;
  if (this.textBaseline === "bottom" && Number.isFinite(Number(text))) window.numericLabels.push(text);
  return fillText.call(this, text, x, y, ...args);
};
const fillRect = CanvasRenderingContext2D.prototype.fillRect;
CanvasRenderingContext2D.prototype.fillRect = function(x, y, w, h) {
  if (this.fillStyle === "#cd2b2b" || this.fillStyle === "#008b58") window.bars.push({x, y, w, h});
  if (this.fillStyle === "#e39a00" || this.fillStyle === "#ffd54f") window.highlights.push({x, y, w, h, color: this.fillStyle});
  return fillRect.call(this, x, y, w, h);
};
const moveTo = CanvasRenderingContext2D.prototype.moveTo;
CanvasRenderingContext2D.prototype.moveTo = function(x, y) {
  window.paths.set(this, [{x, y}]);
  return moveTo.call(this, x, y);
};
const lineTo = CanvasRenderingContext2D.prototype.lineTo;
CanvasRenderingContext2D.prototype.lineTo = function(x, y) {
  const path = window.paths.get(this);
  if (path) path.push({x, y});
  return lineTo.call(this, x, y);
};
const stroke = CanvasRenderingContext2D.prototype.stroke;
CanvasRenderingContext2D.prototype.stroke = function(...args) {
  if (this.lineWidth === 3 && (this.strokeStyle === "#e39a00" || this.strokeStyle === "#ffd54f")) {
    window.highlightLines.push({color: this.strokeStyle, points: window.paths.get(this)});
  }
  return stroke.apply(this, args);
};
</script>`
	const check = `<script>
window.addEventListener("load", () => {
  try {
    const check = (ok, message) => { if (!ok) throw new Error(message); };
    const root = document.querySelector(".chanlun-chart");
    const el = role => root.querySelector('[data-role="' + role + '"]');
    const canvas = el("chart"), rect = canvas.getBoundingClientRect();
    const data = JSON.parse(el("chart-data").textContent);
    const area = Math.min(Math.max(56, Math.min(140, Math.round(canvas.clientHeight * 0.16))), Math.max(28, canvas.clientHeight - 120));
    const segmentArea = data.segmentStrengths.length ? Math.min(area, Math.max(0, canvas.clientHeight - 120 - area)) : 0;
    const bottom = canvas.clientHeight - 38 - area - segmentArea;
    const width = canvas.clientWidth - 10 - window.plotLeft;
    const x = index => window.plotLeft + Math.min(24, width / 4) + index *
      (width - Math.min(24, width / 4) - Math.min(8, width / 4)) / (data.candles.length - 1);
    const low = Math.min(...data.candles.map(c => c.Low)), high = Math.max(...data.candles.map(c => c.High));
    const y = price => 16 + (high - price) / (high - low) * (bottom - 16);
    canvas.setPointerCapture = () => {};
    function pointer(kind, px, py, type = "mouse") {
      canvas.dispatchEvent(new PointerEvent(kind, {pointerId: 1, pointerType: type, button: 0,
        clientX: rect.left + px, clientY: rect.top + py, bubbles: true}));
    }
    function click(px, py, type = "mouse") {
      pointer("pointerdown", px, py, type);
      pointer("pointerup", px, py, type);
    }
    function barInspect(strengths, index, segment, type = "mouse") {
      const item = strengths[index], barX = Math.round(x(item.End.Index));
      const bar = window.bars.find(b => b.x + Math.floor(b.w / 2) === barX &&
        b.y > bottom + (segment ? 24 : 24 + segmentArea) &&
        b.y + b.h <= (segment ? bottom + 24 + segmentArea : canvas.clientHeight) + 1);
      check(bar, "missing bar " + segment + ":" + index);
      if (type === "touch") click(barX, bar.y + bar.h / 2, type);
      else pointer("pointermove", barX, bar.y + bar.h / 2, type);
      return item;
    }
    function verify(label, strengths, index, divergences) {
      const current = strengths[index], previous = index >= 2 ? strengths[index - 2] : null;
      const text = el("tooltip").textContent, lines = text.split("\n");
      check(!el("tooltip").hidden && lines[0] === (current.Direction > 0 ? "上涨" : "下跌") + label &&
        lines[1] === "持续周期：" + (current.End.Index - current.Start.Index + 1) &&
        lines[2] === "当前力度：" + current.Magnitude.toFixed(2) &&
        lines[3] === "前一同向" + label + "力度：" + (previous ? previous.Magnitude.toFixed(2) : "--") &&
        lines[4] === "背驰：" + (previous ? (divergences.some(d => d.End.Index === current.End.Index) ? "是" : "否") : "无法判断") &&
        lines.length === 5,
        "incorrect details: " + text);
    }
    function verifySegmentHighlight(segment, color) {
      const line = window.highlightLines.at(-1), bar = window.highlights.at(-1);
      const near = (a, b) => Math.abs(a - b) < 0.1;
      check(line && line.color === color && line.points.length === 2 &&
        near(line.points[0].x, x(segment.Start.Index)) && near(line.points[0].y, y(segment.Start.Price)) &&
        near(line.points[1].x, x(segment.End.Index)) && near(line.points[1].y, y(segment.End.Price)) &&
        bar && bar.color === color && bar.x + Math.floor(bar.w / 2) === Math.round(x(segment.End.Index)) &&
        bar.y > bottom + 24 && bar.y + bar.h <= bottom + 24 + segmentArea,
        "segment line or bar not highlighted correctly");
    }
    check(window.numericLabels.length === 0, "strength values still drawn: " + window.numericLabels);
    check(data.strokeStrengths.length >= 3 && data.segmentStrengths.length >= 1 && data.strokeDivergences.length,
      "fixture lacks movements");
    barInspect(data.strokeStrengths, 0, false);
    verify("笔", data.strokeStrengths, 0, data.strokeDivergences);
    pointer("pointermove", x(0), 30);
    check(!el("tooltip").hidden && !el("tooltip").textContent.includes("当前力度"),
      "moving from a bar to a candle did not update details");
    const divergent = data.strokeDivergences[0].StrokeIndex;
    barInspect(data.strokeStrengths, divergent, false, "touch");
    verify("笔", data.strokeStrengths, divergent, data.strokeDivergences);
    const normal = data.strokeStrengths.findIndex((s, i) => i >= 2 && s.Direction < 0 &&
      !data.strokeDivergences.some(d => d.StrokeIndex === i));
    check(normal >= 0, "fixture lacks a non-divergent falling stroke");
    barInspect(data.strokeStrengths, normal, false);
    verify("笔", data.strokeStrengths, normal, data.strokeDivergences);
    window.highlights = []; window.highlightLines = [];
    barInspect(data.segmentStrengths, 0, true);
    verify("线段", data.segmentStrengths, 0, data.segmentDivergences);
    verifySegmentHighlight(data.segmentStrengths[0], "#e39a00");
    window.highlights = []; window.highlightLines = [];
    barInspect(data.segmentStrengths, 0, true, "touch");
    verify("线段", data.segmentStrengths, 0, data.segmentDivergences);
    verifySegmentHighlight(data.segmentStrengths[0], "#e39a00");
    pointer("pointerleave", 0, 0, "touch");
    check(!el("tooltip").hidden, "touch highlight did not persist");
    if (data.segmentStrengths.length >= 3) {
      barInspect(data.segmentStrengths, 2, true);
      verify("线段", data.segmentStrengths, 2, data.segmentDivergences);
    }
    const segment = data.segmentStrengths[0], t = 0.35;
    window.highlights = []; window.highlightLines = [];
    pointer("pointermove", x(segment.Start.Index) * (1 - t) + x(segment.End.Index) * t,
      y(segment.Start.Price) * (1 - t) + y(segment.End.Price) * t);
    verify("线段", data.segmentStrengths, 0, data.segmentDivergences);
    verifySegmentHighlight(segment, "#e39a00");
    window.highlights = []; window.highlightLines = [];
    el("strokes").closest("label").click();
    verifySegmentHighlight(segment, "#e39a00");
    window.highlights = []; window.highlightLines = [];
    el("theme").click();
    verifySegmentHighlight(segment, "#ffd54f");
    el("theme").click();
    el("strokes").closest("label").click();
    const distance = (px, py, s) => {
      const x0 = x(s.Start.Index), y0 = y(s.Start.Price), dx = x(s.End.Index) - x0, dy = y(s.End.Price) - y0;
      const p = Math.max(0, Math.min(1, ((px - x0) * dx + (py - y0) * dy) / (dx * dx + dy * dy)));
      return Math.hypot(px - x0 - p * dx, py - y0 - p * dy);
    };
    const strokeIndex = data.strokeStrengths.findIndex(s => {
      const px = (x(s.Start.Index) + x(s.End.Index)) / 2, py = (y(s.Start.Price) + y(s.End.Price)) / 2;
      return data.segmentStrengths.every(segment => distance(px, py, segment) > 8);
    });
    check(strokeIndex >= 0, "fixture lacks a separately clickable stroke");
    const stroke = data.strokeStrengths[strokeIndex];
    const sx = (x(stroke.Start.Index) + x(stroke.End.Index)) / 2;
    const sy = (y(stroke.Start.Price) + y(stroke.End.Price)) / 2;
    pointer("pointermove", sx, sy);
    verify("笔", data.strokeStrengths, strokeIndex, data.strokeDivergences);
    el("strokes").closest("label").click();
    check(el("tooltip").hidden, "hiding strokes did not close stroke details");
    pointer("pointermove", sx, sy);
    check(!el("tooltip").textContent.includes("当前力度"), "hidden stroke responded to hover");
    el("strokes").closest("label").click();
    barInspect(data.strokeStrengths, normal, false);
    pointer("pointerleave", 0, 0);
    check(el("tooltip").hidden, "leaving the chart did not close hover details");
    barInspect(data.strokeStrengths, normal, false, "touch");
    document.dispatchEvent(new KeyboardEvent("keydown", {key: "Escape", bubbles: true}));
    check(el("tooltip").hidden, "Escape did not close details");
    barInspect(data.strokeStrengths, normal, false);
    el("zoom-in").click();
    check(el("tooltip").hidden, "zoom did not close details");
    el("reset").click();
    click(x(0), 25, "touch");
    check(!el("tooltip").hidden && !el("tooltip").textContent.includes("当前力度"), "candle tap changed");
    document.body.dataset.movementTest = "ok";
  } catch (error) {
    document.body.dataset.movementTest = "error:" + error.message;
  }
});
</script>`
	html := `<!doctype html><html><head><meta charset="utf-8">` + setup + `</head><body>` + output.String() + check + `</body></html>`
	dir := t.TempDir()
	path := filepath.Join(dir, "movement.html")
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
	if !bytes.Contains(dom, []byte(`data-movement-test="ok"`)) {
		start := bytes.Index(dom, []byte("data-movement-test="))
		if start >= 0 {
			end := bytes.IndexByte(dom[start:], '>')
			if end > 0 {
				t.Fatalf("browser movement test failed: %s", dom[start:start+end])
			}
		}
		t.Fatal("browser movement test did not complete")
	}
}

func TestRenderHTMLDenseStrengthBars(t *testing.T) {
	browser := os.Getenv("CHAN_CHROMIUM")
	if browser == "" {
		t.Skip("set CHAN_CHROMIUM to run the browser interaction test")
	}
	for _, tt := range []struct {
		name       string
		extra      int
		aggregated bool
	}{
		{"neighboring bars", 600, false},
		{"same-pixel bars", 1200, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			testHTMLDenseStrengthBars(t, browser, tt.extra, tt.aggregated)
		})
	}
}

func testHTMLDenseStrengthBars(t *testing.T, browser string, extra int, aggregated bool) {
	t.Helper()
	candles := htmlTestCandles()
	last := candles[len(candles)-1]
	for i := range candles {
		candles[i].Date = time.Time{}
	}
	for i := 0; i < extra; i++ {
		candles = append(candles, Candle{Open: last.Close, High: last.High, Low: last.Low, Close: last.Close})
	}
	var output bytes.Buffer
	if err := RenderHTML(&output, candles, ""); err != nil {
		t.Fatal(err)
	}
	const setup = `<style>body { width: 320px; }</style><script>
window.requestAnimationFrame = callback => { callback(performance.now()); return 0; };
window.rects = []; window.highlights = []; window.highlightLines = []; window.plotLeft = 0;
const fillText = CanvasRenderingContext2D.prototype.fillText;
CanvasRenderingContext2D.prototype.fillText = function(text, x, y, ...args) {
  if (this.textAlign === "right" && this.textBaseline === "middle") window.plotLeft = x + 6;
  return fillText.call(this, text, x, y, ...args);
};
const fillRect = CanvasRenderingContext2D.prototype.fillRect;
CanvasRenderingContext2D.prototype.fillRect = function(x, y, w, h) {
  if (this.fillStyle === "#cd2b2b" || this.fillStyle === "#008b58") window.rects.push({x, y, w, h});
  if (this.fillStyle === "#e39a00" || this.fillStyle === "#ffd54f") window.highlights.push({x, y, w, h, color: this.fillStyle});
  return fillRect.call(this, x, y, w, h);
};
const stroke = CanvasRenderingContext2D.prototype.stroke;
CanvasRenderingContext2D.prototype.stroke = function(...args) {
  if (this.lineWidth === 3 && (this.strokeStyle === "#e39a00" || this.strokeStyle === "#ffd54f")) {
    window.highlightLines.push(this.strokeStyle);
  }
  return stroke.apply(this, args);
};
</script>`
	const check = `<script>
window.addEventListener("load", () => {
  try {
    const check = (condition, message) => { if (!condition) throw new Error(message); };
    const root = document.querySelector(".chanlun-chart");
    const el = role => root.querySelector('[data-role="' + role + '"]');
    const canvas = el("chart"), rect = canvas.getBoundingClientRect();
    const data = JSON.parse(el("chart-data").textContent);
    const height = canvas.clientHeight;
    const area = Math.min(Math.max(56, Math.min(140, Math.round(height * 0.16))), Math.max(28, height - 120));
    const segmentArea = data.segmentStrengths.length ? Math.min(area, Math.max(0, height - 120 - area)) : 0;
    const bottom = height - 38 - area - segmentArea;
    const bars = window.rects.filter(r => r.y > bottom + 24 + segmentArea).sort((a, b) => a.x - b.x);
    const width = canvas.clientWidth - 10 - window.plotLeft;
    const leftInset = Math.min(24, width / 4), rightInset = Math.min(8, width / 4);
    const x = index => Math.round(window.plotLeft + leftInset +
      index * (width - leftInset - rightInset) / (data.candles.length - 1));
    const expected = new Map();
    for (const [index, strength] of data.strokeStrengths.entries()) {
      const position = x(strength.End.Index), previous = expected.get(position);
      if (!previous || strength.Magnitude > previous.strength.Magnitude) expected.set(position, {index, strength});
    }
    check(bars.length === expected.size && bars.length >= 5, "unexpected bar count");
    check((expected.size < data.strokeStrengths.length) === __AGGREGATED__, "unexpected same-pixel aggregation");
    const barWidth = Math.max(2, Math.min(10, Math.round(width / (expected.size * 3))));
    check(bars.every(bar => bar.w === barWidth) &&
      bars.some((bar, i) => i > 0 && bars[i - 1].x + bars[i - 1].w > bar.x),
      "fixture does not contain overlapping, fixed-width bars");
    const scene = canvas.getContext("2d").getImageData(0, 0, canvas.width, canvas.height).data;
    for (let i = 0; i < bars.length; i++) {
      const bar = bars[i], position = bar.x + Math.floor(bar.w / 2);
      const item = expected.get(position);
      check(item, "bar is not aligned with its endpoint");
      window.highlights = []; window.highlightLines = [];
      canvas.dispatchEvent(new PointerEvent("pointermove", {pointerType: "mouse",
        clientX: rect.left + bar.x + bar.w / 2, clientY: rect.top + bar.y + bar.h - 0.5}));
      const text = el("tooltip").textContent.split("\n");
      const value = new Intl.NumberFormat("en-US", {minimumFractionDigits: 2, maximumFractionDigits: 2, useGrouping: false});
      check(!el("tooltip").hidden && text[0] === (item.strength.Direction > 0 ? "上涨笔" : "下跌笔") &&
        text[1] === "持续周期：" + (item.strength.End.Index - item.strength.Start.Index + 1) &&
        text[2] === "当前力度：" + value.format(item.strength.Magnitude),
        "incorrect hover target at " + position + ": " + text.join(" / "));
      check(window.highlights.some(highlight => highlight.x === bar.x && highlight.y === bar.y &&
        highlight.w === bar.w && highlight.h === bar.h && highlight.color === "#e39a00") &&
        window.highlightLines.length === 1 && window.highlightLines[0] === "#e39a00",
        "hover did not highlight the selected bar and stroke at " + position);
    }
    canvas.dispatchEvent(new PointerEvent("pointerleave", {pointerType: "mouse"}));
    const restored = canvas.getContext("2d").getImageData(0, 0, canvas.width, canvas.height).data;
    check(el("tooltip").hidden && scene.every((value, i) => value === restored[i]),
      "leaving did not restore the unhighlighted scene");
    const bar = bars[0];
    el("theme").click();
    window.highlights = []; window.highlightLines = [];
    canvas.dispatchEvent(new PointerEvent("pointermove", {pointerType: "mouse",
      clientX: rect.left + bar.x + bar.w / 2, clientY: rect.top + bar.y + bar.h - 0.5}));
    check(window.highlights.some(highlight => highlight.x === bar.x && highlight.y === bar.y &&
      highlight.color === "#ffd54f") && window.highlightLines.includes("#ffd54f"),
      "dark theme did not highlight the selected bar and stroke");
    canvas.dispatchEvent(new PointerEvent("pointerleave", {pointerType: "mouse"}));
    el("theme").click();
    if (__AGGREGATED__) {
      for (let i = 0; i < 6; i++) el("zoom-in").click();
      window.rects = [];
      canvas.dispatchEvent(new WheelEvent("wheel", {deltaX: -10000, cancelable: true,
        clientX: rect.left + canvas.clientWidth / 2, clientY: rect.top + 30}));
      const zoomed = window.rects.filter(r => r.y > bottom + 24 + segmentArea).sort((a, b) => a.x - b.x);
      check(zoomed.length > bars.length, "zoom did not separate aggregated bars");
    }
    document.body.dataset.denseBars = "ok";
  } catch (error) {
    document.body.dataset.denseBars = "error:" + error.message;
  }
});
</script>`
	html := `<!doctype html><html><head><meta charset="utf-8">` + setup + `</head><body>` + output.String() +
		strings.ReplaceAll(check, "__AGGREGATED__", strconv.FormatBool(aggregated)) + `</body></html>`
	dir := t.TempDir()
	path := filepath.Join(dir, "dense-bars.html")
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
	if !bytes.Contains(dom, []byte(`data-dense-bars="ok"`)) {
		start := bytes.Index(dom, []byte("data-dense-bars="))
		if start >= 0 {
			end := bytes.IndexByte(dom[start:], '>')
			if end > 0 {
				t.Fatalf("dense strength bar test failed: %s", dom[start:start+end])
			}
		}
		t.Fatal("dense strength bar test did not complete")
	}
}

func TestRenderHTMLDivergenceMarker(t *testing.T) {
	browser := os.Getenv("CHAN_CHROMIUM")
	if browser == "" {
		t.Skip("set CHAN_CHROMIUM to run the browser interaction test")
	}
	candles := htmlTestCandles()
	result, err := Analyze(candles)
	if err != nil || len(strokeDivergences(strokeStrengths(result.Strokes))) == 0 {
		t.Fatalf("fixture needs a divergence: %v", err)
	}
	var output bytes.Buffer
	if err := RenderHTML(&output, candles, ""); err != nil {
		t.Fatal(err)
	}
	const setup = `<script>
window.requestAnimationFrame = callback => { callback(performance.now()); return 0; };
window.marks = []; window.lines = []; window.rects = []; window.panels = [];
const fillText = CanvasRenderingContext2D.prototype.fillText;
CanvasRenderingContext2D.prototype.fillText = function(text, x, y, ...args) {
  if (text === "背驰") window.marks.push({x, y, font: this.font});
  if ((text === "线段" || text === "笔") && this.textAlign === "center") window.panels.push({text, y});
  if (this.textAlign === "right" && this.textBaseline === "middle") window.plotLeft = x + 6;
  return fillText.call(this, text, x, y, ...args);
};
const fillRect = CanvasRenderingContext2D.prototype.fillRect;
CanvasRenderingContext2D.prototype.fillRect = function(x, y, w, h) {
  if (this.fillStyle === "#cd2b2b" || this.fillStyle === "#008b58") window.rects.push({x, y, w, h});
  return fillRect.call(this, x, y, w, h);
};
const lineTo = CanvasRenderingContext2D.prototype.lineTo;
CanvasRenderingContext2D.prototype.lineTo = function(x, y) {
  if (this.fillStyle === "#8c32b4") window.lines.push({x, y});
  return lineTo.call(this, x, y);
};
</script>`
	const check = `<script>
window.addEventListener("load", () => {
  const ok = window.marks.some(mark => mark.font.includes("ChartDivergence") &&
    window.rects.some(rect => Math.abs(mark.x - (rect.x + Math.floor(rect.w / 2))) < 0.1 &&
      Math.abs(mark.y - (rect.y - 17)) < 0.1 &&
      window.lines.some(line => Math.abs(line.x - mark.x) < 0.1 && Math.abs(line.y - (rect.y + 1)) < 0.1)));
  const root = document.querySelector(".chanlun-chart"), canvas = root.querySelector("canvas");
  const data = JSON.parse(root.querySelector('[data-role="chart-data"]').textContent);
  const segmentPanel = window.panels.find(panel => panel.text === "线段");
  const strokePanel = window.panels.find(panel => panel.text === "笔");
  const width = canvas.clientWidth - 10 - window.plotLeft;
  const leftInset = Math.min(24, width / 4), rightInset = Math.min(8, width / 4);
  const segmentsShown = segmentPanel && strokePanel && segmentPanel.y < strokePanel.y &&
    data.segmentStrengths.length === data.segments.length &&
    data.segmentStrengths.every(segment => {
      const x = Math.round(window.plotLeft + leftInset + segment.End.Index * (width - leftInset - rightInset) / (data.candles.length - 1));
      return window.rects.some(rect => x === rect.x + Math.floor(rect.w / 2) &&
        rect.y > segmentPanel.y - canvas.clientHeight * 0.1 && rect.y + rect.h < strokePanel.y);
    });
  document.body.dataset.markerTest = ok && segmentsShown ? "ok" :
    JSON.stringify({marks: window.marks, rects: window.rects, panels: window.panels, lines: window.lines});
});
</script>`
	html := `<!doctype html><html><head><meta charset="utf-8">` + setup + `</head><body>` + output.String() + check + `</body></html>`
	dir := t.TempDir()
	path := filepath.Join(dir, "marker.html")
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
	if !bytes.Contains(dom, []byte(`data-marker-test="ok"`)) {
		start := bytes.Index(dom, []byte("data-marker-test="))
		if start >= 0 {
			end := bytes.IndexByte(dom[start:], '>')
			if end > 0 {
				t.Fatalf("Chinese divergence label or arrow missing: %s", dom[start:start+end])
			}
		}
		t.Fatal("Chinese divergence label or arrow test did not complete")
	}
}

func TestRenderHTMLHoverCacheHiDPI(t *testing.T) {
	browser := os.Getenv("CHAN_CHROMIUM")
	if browser == "" {
		t.Skip("set CHAN_CHROMIUM to run the browser interaction test")
	}
	var output bytes.Buffer
	if err := RenderHTML(&output, htmlTestCandles(), "测试"); err != nil {
		t.Fatal(err)
	}
	const setup = `<script>
window.requestAnimationFrame = callback => { callback(performance.now()); return 0; };
window.textDraws = 0;
const drawText = CanvasRenderingContext2D.prototype.fillText;
CanvasRenderingContext2D.prototype.fillText = function(...args) {
  window.textDraws++;
  return drawText.apply(this, args);
};
</script>`
	const check = `<script>
window.addEventListener("load", () => {
  try {
    const check = (ok, message) => { if (!ok) throw new Error(message); };
    check(window.devicePixelRatio === 1.25, "unexpected device pixel ratio");
    const root = document.querySelector(".chanlun-chart");
    const el = role => root.querySelector('[data-role="' + role + '"]');
    const canvas = el("chart"), ctx = canvas.getContext("2d");
    const before = ctx.getImageData(0, 0, canvas.width, canvas.height).data;
    const rect = canvas.getBoundingClientRect();
    window.textDraws = 0;
    canvas.dispatchEvent(new PointerEvent("pointermove", {
      clientX: rect.left + canvas.clientWidth / 2, clientY: rect.top + canvas.clientHeight / 2
    }));
    check(!el("tooltip").hidden && window.textDraws === 0, "hover redrew the static scene");
    canvas.dispatchEvent(new PointerEvent("pointerleave"));
    const restored = ctx.getImageData(0, 0, canvas.width, canvas.height).data;
    const mismatch = before.findIndex((value, i) => value !== restored[i]);
    check(el("tooltip").hidden && window.textDraws === 0 && mismatch < 0,
      "hover did not restore the scene exactly: mismatch=" + mismatch + " text=" + window.textDraws +
      " before=" + before[mismatch] + " after=" + restored[mismatch]);
    canvas.setPointerCapture = () => {};
    for (const [kind, fraction] of [["pointerdown", 0.3], ["pointermove", 0.7], ["pointercancel", 0.7]]) {
      canvas.dispatchEvent(new PointerEvent(kind, {pointerId: 7, button: 0,
        clientX: rect.left + canvas.clientWidth * fraction, clientY: rect.top + canvas.clientHeight / 2}));
    }
    const afterCancel = ctx.getImageData(0, 0, canvas.width, canvas.height).data;
    check(window.textDraws === 0 && before.every((value, i) => value === afterCancel[i]),
      "cancelled drag did not preserve the cached scene");
    root.style.setProperty("--chart-bg", "#f0e0d0");
    canvas.dispatchEvent(new PointerEvent("pointermove", {
      clientX: rect.left + canvas.clientWidth / 2, clientY: rect.top + canvas.clientHeight / 2
    }));
    let bg = ctx.getImageData(0, 0, 1, 1).data;
    check(window.textDraws > 0 && bg[0] === 240 && bg[1] === 224 && bg[2] === 208,
      "host palette change did not invalidate the scene");
    root.style.removeProperty("--chart-bg");
    window.textDraws = 0;
    el("theme").click();
    bg = ctx.getImageData(0, 0, 1, 1).data;
    check(window.textDraws > 0 && bg[0] === 23 && bg[1] === 30 && bg[2] === 40,
      "theme change did not invalidate the scene");
    window.textDraws = 0;
    el("zoom-in").click();
    check(window.textDraws > 0, "zoom did not invalidate the scene");
    document.body.dataset.cacheTest = "ok";
  } catch (error) {
    document.body.dataset.cacheTest = "error:" + error.message;
  }
});
</script>`
	html := `<!doctype html><html><head><meta charset="utf-8">` + setup + `</head><body>` + output.String() + check + `</body></html>`
	dir := t.TempDir()
	path := filepath.Join(dir, "cache.html")
	if err := os.WriteFile(path, []byte(html), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, browser, "--headless", "--disable-gpu", "--disable-dev-shm-usage",
		"--force-device-scale-factor=1.25", "--user-data-dir="+filepath.Join(dir, "profile"),
		"--virtual-time-budget=5000", "--dump-dom", "file://"+path)
	result, err := cmd.Output()
	if err != nil {
		t.Fatalf("browser failed: %v", err)
	}
	if !bytes.Contains(result, []byte(`data-cache-test="ok"`)) {
		start := bytes.Index(result, []byte("data-cache-test="))
		if start >= 0 {
			end := bytes.IndexByte(result[start:], '>')
			if end > 0 {
				t.Fatalf("browser cache test failed: %s", result[start:start+end])
			}
		}
		t.Fatal("browser cache test did not complete")
	}
}

func TestRenderHTMLInteraction(t *testing.T) {
	browser := os.Getenv("CHAN_CHROMIUM")
	if browser == "" {
		t.Skip("set CHAN_CHROMIUM to run the browser interaction test")
	}
	candles := make([]Candle, 100)
	for i := range candles {
		price := float64(i)
		candles[i] = Candle{
			Date: time.Date(2024, 1, 1+i, 0, 0, 0, 0, time.UTC),
			Open: price + 30, High: price + 100, Low: price, Close: price + 70,
		}
	}
	var output bytes.Buffer
	if err := RenderHTML(&output, candles, "测试标题"); err != nil {
		t.Fatal(err)
	}
	strokeCandles := htmlTestCandles()
	strokeResult, err := Analyze(strokeCandles)
	if err != nil || len(strokeResult.Strokes) == 0 {
		t.Fatalf("stroke fixture has no strokes: %v", err)
	}
	var strokeOutput bytes.Buffer
	if err := RenderHTML(&strokeOutput, strokeCandles, "笔"); err != nil {
		t.Fatal(err)
	}
	page := NewHTMLPage()
	for _, title := range []string{"页面图表一", "页面图表二"} {
		if err := page.AddChart(candles, title); err != nil {
			t.Fatal(err)
		}
	}
	var pageOutput bytes.Buffer
	if err := page.RenderHTML(&pageOutput); err != nil {
		t.Fatal(err)
	}
	undated := make([]Candle, 40)
	for i := range undated {
		undated[i] = Candle{Open: 10, High: 11, Low: 9, Close: 10}
	}
	mixed := append([]Candle(nil), candles[:40]...)
	mixed[20].Date = time.Time{}
	var weekdays []Candle
	for day := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC); len(weekdays) < 65; day = day.AddDate(0, 0, 1) {
		if day.Weekday() != time.Saturday && day.Weekday() != time.Sunday {
			weekdays = append(weekdays, Candle{Date: day, Open: 10, High: 11, Low: 9, Close: 10})
		}
	}
	var history []Candle
	for day := time.Date(2020, 2, 29, 0, 0, 0, 0, time.UTC); !day.After(time.Date(2024, 2, 29, 0, 0, 0, 0, time.UTC)); day = day.AddDate(0, 0, 1) {
		history = append(history, Candle{Date: day, Open: 10, High: 11, Low: 9, Close: 10})
	}
	undatedLong := make([]Candle, 400)
	for i := range undatedLong {
		undatedLong[i] = Candle{Open: 10, High: 11, Low: 9, Close: 10}
	}
	var longWeekdays []Candle
	for day := time.Date(2023, 1, 2, 0, 0, 0, 0, time.UTC); len(longWeekdays) < 398; day = day.AddDate(0, 0, 1) {
		if day.Weekday() != time.Saturday && day.Weekday() != time.Sunday {
			longWeekdays = append(longWeekdays, Candle{Date: day, Open: 10, High: 11, Low: 9, Close: 10})
		}
	}
	var multiYearWeekdays []Candle
	for day := time.Date(2020, 3, 2, 0, 0, 0, 0, time.UTC); !day.After(time.Date(2024, 2, 29, 0, 0, 0, 0, time.UTC)); day = day.AddDate(0, 0, 1) {
		if day.Weekday() != time.Saturday && day.Weekday() != time.Sunday {
			multiYearWeekdays = append(multiYearWeekdays, Candle{Date: day, Open: 10, High: 11, Low: 9, Close: 10})
		}
	}
	unordered := append([]Candle(nil), history...)
	unordered[1].Date = unordered[0].Date.AddDate(0, 0, -1)
	var extraOutput bytes.Buffer
	for _, fixture := range [][]Candle{undated, mixed, weekdays, candles[:5], history, undatedLong, longWeekdays, multiYearWeekdays, unordered} {
		if err := RenderHTML(&extraOutput, fixture, ""); err != nil {
			t.Fatal(err)
		}
	}
	const setup = `<script>
window.requestAnimationFrame = function(callback) { callback(performance.now()); return 0; };
window.axisTicks = [];
window.axisColor = "";
window.plotLeft = new WeakMap();
window.dateTicks = new WeakMap();
window.strokeStyles = new WeakMap();
window.candleBodies = new WeakMap();
const originalTransform = CanvasRenderingContext2D.prototype.setTransform;
CanvasRenderingContext2D.prototype.setTransform = function(...args) {
  window.axisTicks = [];
  window.dateTicks.set(this.canvas, []);
  window.strokeStyles.set(this.canvas, new Map());
  if (this.canvas.matches('[data-role="chart"]')) window.candleBodies.set(this.canvas, []);
  return originalTransform.apply(this, args);
};
const originalFillRect = CanvasRenderingContext2D.prototype.fillRect;
CanvasRenderingContext2D.prototype.fillRect = function(x, y, width, height, ...args) {
  const bars = window.candleBodies.get(this.canvas);
  if (bars && (this.fillStyle === "#cd2b2b" || this.fillStyle === "rgb(205, 43, 43)")) {
    bars.push({x, y, width, height});
  }
  return originalFillRect.call(this, x, y, width, height, ...args);
};
const originalStroke = CanvasRenderingContext2D.prototype.stroke;
CanvasRenderingContext2D.prototype.stroke = function(...args) {
  const styles = window.strokeStyles.get(this.canvas);
  styles.set(this.strokeStyle, (styles.get(this.strokeStyle) || 0) + 1);
  return originalStroke.apply(this, args);
};
const originalText = CanvasRenderingContext2D.prototype.fillText;
CanvasRenderingContext2D.prototype.fillText = function(text, x, y, ...args) {
  if (this.textAlign === "right" && this.textBaseline === "middle") {
    window.axisTicks.push(Number(text));
    window.axisColor = this.fillStyle;
    window.plotLeft.set(this.canvas, x + 6);
  }
  if (this.textAlign === "left" && this.textBaseline === "top") window.dateTicks.get(this.canvas).push(text);
  return originalText.call(this, text, x, y, ...args);
};
</script>`
	const check = `<script>
window.addEventListener("load", () => {
  try {
    const check = (condition, message) => { if (!condition) throw new Error(message); };
    const roots = document.querySelectorAll(".chanlun-chart");
    check(roots.length === 14, "expected fourteen charts");
    check(roots[0].querySelector('[data-role="title"]').textContent === "测试标题", "title missing");
    check(getComputedStyle(roots[0].querySelector(".panel")).borderTopWidth === "0px" &&
      getComputedStyle(roots[0]).backgroundColor === "rgba(0, 0, 0, 0)", "chart has an outer frame");
    const element = role => roots[0].querySelector('[data-role="' + role + '"]');
    const other = role => roots[1].querySelector('[data-role="' + role + '"]');
    const range = (root = roots[0]) => {
      const dates = window.dateTicks.get(root.querySelector('[data-role="chart"]'));
      check(dates && dates.length, "date axis missing");
      const index = date => (Date.parse(date + "T00:00:00Z") - Date.UTC(2024, 0, 1)) / 86400000 + 1;
      return index(dates[0]) + "–" + index(dates[dates.length - 1]) + " / 100";
    };
    check(getComputedStyle(document.getElementById("outside")).cursor === "default", "host button style changed");
    check(getComputedStyle(document.body).backgroundColor === "rgb(1, 2, 3)", "host body style changed");
    check(range(roots[1]).includes("1–100 / 100"), "second chart did not render");
    const pageRoot = roots[12].closest(".chanlun-page");
    check(pageRoot === roots[13].closest(".chanlun-page") &&
      pageRoot.querySelectorAll("style").length === 1 &&
      pageRoot.querySelectorAll('script:not([type="application/json"])').length === 1 &&
      range(roots[12]).includes("1–100 / 100") && range(roots[13]).includes("1–100 / 100"),
      "HTMLPage did not initialize both charts with shared assets");
    roots[12].querySelector('[data-role="zoom-in"]').click();
    check(range(roots[12]).includes("16–85 / 100") && range(roots[13]).includes("1–100 / 100"),
      "HTMLPage chart instances are not independent");
    roots[12].querySelector('[data-role="reset"]').click();
    other("zoom-in").click();
    check(range(roots[1]).includes("16–85 / 100") &&
      range().includes("1–100 / 100"), "chart instances are not independent");
    other("reset").click();
    const strokeRoot = roots[2];
    const strokeElement = role => strokeRoot.querySelector('[data-role="' + role + '"]');
    const strokeSwitch = strokeElement("strokes"), strokeCanvas = strokeElement("chart");
    const strokeData = JSON.parse(strokeRoot.querySelector('[data-role="chart-data"]').textContent);
    const countStrokeColor = color => window.strokeStyles.get(strokeCanvas).get(color) || 0;
    check(strokeData.strokes.length > 0 && strokeSwitch.checked && !strokeElement("stroke-legend").hidden &&
      countStrokeColor("#617d93") === strokeData.strokes.length, "strokes should be shown initially");
    strokeSwitch.closest("label").click();
    check(!strokeSwitch.checked && strokeElement("stroke-legend").hidden &&
      countStrokeColor("#617d93") === 0 && element("strokes").checked && other("strokes").checked,
      "stroke hiding or isolation failed");
    strokeSwitch.closest("label").click();
    check(strokeSwitch.checked && !strokeElement("stroke-legend").hidden &&
      getComputedStyle(strokeElement("stroke-legend")).display !== "none" &&
      countStrokeColor("#617d93") === strokeData.strokes.length, "stroke rendering failed");
    strokeElement("zoom-in").click();
    check(countStrokeColor("#617d93") > 0, "strokes missing after zoom");
    strokeElement("theme").click();
    check(countStrokeColor("#b6c7d6") > 0, "strokes missing in dark mode");
    strokeSwitch.closest("label").click();
    check(!strokeSwitch.checked && strokeElement("stroke-legend").hidden &&
      countStrokeColor("#b6c7d6") === 0, "strokes remain visible after toggle");
    other("reset").click();
    const canvas = element("chart"), rect = () => canvas.getBoundingClientRect();
    const height = canvas.clientHeight;
    const strengthHeight = Math.min(Math.max(56, Math.min(140, Math.round(height * 0.16))), Math.max(28, height - 120));
    const left = 64, right = canvas.clientWidth - 10, top = 16, bottom = height - 38 - strengthHeight;
    const leftInset = Math.min(24, (right - left) / 4), rightInset = Math.min(8, (right - left) / 4);
    const x = t => left + leftInset + t * (right - left - leftInset - rightInset), y = t => top + t * (bottom - top);
    const pointer = (kind, px, py, shiftKey = false) => {
      const event = new PointerEvent(kind, {pointerId: 1, button: 0, clientX: rect().left + px,
        clientY: rect().top + py, shiftKey, bubbles: true});
      canvas.dispatchEvent(event);
      return event;
    };
    const horizontalWheel = (deltaX, options = {}) => {
      const event = new WheelEvent("wheel", {clientX: rect().left + x(0.5), clientY: rect().top + y(0.5),
        deltaX, cancelable: true, ...options});
      canvas.dispatchEvent(event);
      check(event.defaultPrevented, "horizontal wheel did not prevent page scrolling");
    };
    const verticalWheel = (deltaY, options = {}) => {
      const event = new WheelEvent("wheel", {clientX: rect().left + x(0.5), clientY: rect().top + y(0.5),
        deltaY, cancelable: true, ...options});
      canvas.dispatchEvent(event);
      check(event.defaultPrevented, "vertical wheel did not prevent page scrolling");
    };
    const visibleCount = () => {
      const match = range().match(/(\d+)–(\d+) \/ 100/);
      check(match, "unexpected range: " + range());
      return Number(match[2]) - Number(match[1]) + 1;
    };
    const checkEdgeMargins = (leftEdge, rightEdge) => {
      const count = visibleCount();
      const bars = window.candleBodies.get(canvas);
      check(bars && bars.length >= count, "candle bodies were not captured");
      const first = bars[0], last = bars[count - 1];
      const left = window.plotLeft.get(canvas), right = canvas.clientWidth - 10;
      if (leftEdge) check(first.x >= left + 18, "leftmost candle has no left margin: " + first.x);
      else check(Math.abs(first.x + first.width / 2 - left) <= 1, "unexpected left margin: " + first.x);
      if (rightEdge) check(last.x + last.width <= right - 2, "rightmost candle has no right margin: " + (last.x + last.width));
      else check(Math.abs(last.x + last.width / 2 - right) <= 1, "unexpected right margin: " + (last.x + last.width));
    };
    const axes = (high, low) => check(window.axisTicks.length === 5 &&
      Math.abs(window.axisTicks[0] - high) < 0.0001 && Math.abs(window.axisTicks[4] - low) < 0.0001,
      "unexpected price axis: " + window.axisTicks.join(","));
    const autoAxes = () => {
      const match = range().match(/(\d+)–(\d+) \/ 100/);
      check(match, "unexpected range: " + range());
      axes(100 + Number(match[2]) - 1, Number(match[1]) - 1);
    };
    canvas.setPointerCapture = () => {};
    checkEdgeMargins(true, true);
    element("zoom-in").click();
    checkEdgeMargins(false, false);
    horizontalWheel(10000);
    check(range().includes("31–100 / 100"), "could not pan to the right boundary: " + range());
    checkEdgeMargins(false, true);
    pointer("pointermove", right - 1, y(0.5));
    check(element("tooltip").textContent.includes("2024-04-09"), "right margin hover missed last candle");
    horizontalWheel(-10000);
    check(range().includes("1–70 / 100"), "could not pan to the left boundary: " + range());
    checkEdgeMargins(true, false);
    pointer("pointermove", left + 1, y(0.5));
    check(element("tooltip").textContent.includes("2024-01-01") &&
      element("tooltip").textContent.includes("涨跌 --"), "left margin hover missed first candle or its unavailable change");
    horizontalWheel(100);
    check(!range().startsWith("1–") && !range().includes("–100 /"), "did not pan away from left boundary: " + range());
    checkEdgeMargins(false, false);
    horizontalWheel(10000);
    pointer("pointerdown", x(0.5), y(0.5));
    pointer("pointermove", x(0.6), y(0.5));
    check(!range().includes("–100 /"), "drag did not leave right boundary: " + range());
    checkEdgeMargins(false, false);
    pointer("pointermove", x(0.5), y(0.5));
    check(range().includes("31–100 / 100"), "drag did not return to right boundary: " + range());
    checkEdgeMargins(false, true);
    pointer("pointerup", x(0.6), y(0.5));
    element("reset").click();
    check(range().includes("1–100 / 100"), "initial range");
    axes(199, 0);
    check(element("date-start").value === "2024-01-01" && element("date-end").value === "2024-04-09",
      "date range initial values incorrect");
    const toolbar = roots[0].querySelector(".toolbar");
    const heading = roots[0].querySelector(".heading");
    const titleBounds = element("title").getBoundingClientRect();
    const dateBounds = element("date-toggle").getBoundingClientRect();
    const presetButton = (root, value) => root.querySelector('[data-preset="' + value + '"]');
    check(heading.contains(element("date-start")) &&
      heading.contains(element("date-end")) &&
      heading.contains(presetButton(roots[0], "1")) &&
      toolbar.firstElementChild === element("zoom-in") &&
      element("date-start").getAttribute("aria-label") === "开始日期" &&
      element("date-end").getAttribute("aria-label") === "结束日期" &&
      Math.abs(dateBounds.top - titleBounds.top) < 1 &&
      Math.abs(dateBounds.bottom - titleBounds.bottom) < 1 &&
      element("date-summary").textContent === "2024-01-01 – 2024-04-09" &&
      element("date-panel").hidden && element("date-toggle").getAttribute("aria-expanded") === "false",
      "date range control is not aligned or initialized");
    element("date-toggle").click();
    check(!element("date-panel").hidden && element("date-toggle").getAttribute("aria-expanded") === "true" &&
      element("date-panel").contains(presetButton(roots[0], "1")) && element("date-panel").contains(element("date-start")) &&
      element("date-panel").contains(element("date-end")), "date range panel did not open");
    check(Array.from(element("date-panel").querySelectorAll("[data-preset]"), button => button.textContent).join("|") ===
      "最近1个月|最近2个月|最近3个月|最近6个月|最近200天|最近1年|最近2年|最近3年|最近5年|最近10年|全部",
      "date preset labels are inconsistent");
    element("date-start").focus();
    document.dispatchEvent(new KeyboardEvent("keydown", {key: "Escape", bubbles: true}));
    check(element("date-panel").hidden && document.activeElement === element("date-toggle") &&
      element("date-toggle").getAttribute("aria-expanded") === "false", "Escape did not close the panel");
    element("date-toggle").click();
    document.getElementById("outside").dispatchEvent(new PointerEvent("pointerdown", {bubbles: true}));
    check(element("date-panel").hidden, "outside click did not close the panel");
    element("date-toggle").click();
    const applyDates = (start, end) => {
      element("date-start").value = start;
      element("date-end").value = end;
      element("date-start").dispatchEvent(new Event("change", {bubbles: true}));
    };
    element("date-start").value = "2024-01-11";
    element("date-start").dispatchEvent(new Event("change", {bubbles: true}));
    check(range().includes("11–100 / 100"), "changing start date did not refresh: " + range());
    element("date-end").value = "2024-03-10";
    element("date-end").dispatchEvent(new Event("change", {bubbles: true}));
    check(range().includes("11–70 / 100") && range(roots[1]).includes("1–100 / 100"),
      "date selection or chart isolation failed: " + range());
    check(element("date-summary").textContent === "2024-01-11 – 2024-03-10",
      "date range summary did not update");
    axes(169, 10);
    applyDates("2024-03-10", "2024-01-11");
    check(element("date-error").textContent && range().includes("11–70 / 100"), "reversed dates accepted");
    applyDates("", "2024-03-10");
    check(element("date-error").textContent && range().includes("11–70 / 100"), "empty dates accepted");
    applyDates("2025-01-01", "2025-02-01");
    check(element("date-error").textContent && range().includes("11–70 / 100"), "empty data range accepted");
    applyDates("2024-02-20", "2024-02-25");
    check(!element("date-error").textContent && visibleCount() >= 30 &&
      element("date-start").value <= "2024-02-20" && element("date-end").value >= "2024-02-25",
      "short date range did not expand: " + range());
    element("reset").click();
    check(element("date-start").value === "2024-01-01" && element("date-end").value === "2024-04-09",
      "reset did not update date inputs");
    check(element("tooltip").hidden && other("tooltip").hidden &&
      element("detail").textContent.includes("将鼠标移到图表上"), "initial hover state");
    const ctx = canvas.getContext("2d");
    applyDates("2024-01-26", "2024-03-15");
    check(range().includes("26–75 / 100"), "date range: " + range());
    axes(174, 25);
    pointer("pointermove", x(0.5), y(0.5));
    const themeSwitch = element("theme");
    const themeLabel = themeSwitch.closest("label");
    const track = themeLabel.querySelector(".track");
    const headingRight = root => root.querySelector(".heading").getBoundingClientRect().right;
    for (const [role, label] of [["zoom-in", "放大"], ["zoom-out", "缩小"], ["reset", "重置"]]) {
      const button = element(role);
      check(button.getAttribute("aria-label") === label && button.title === label &&
        button.textContent.trim() === "" && button.querySelector("svg"), role + " icon or label missing");
    }
    check(Math.abs(element("date-toggle").getBoundingClientRect().right - headingRight(roots[0])) < 1,
      "date range is not right-aligned");
    const background = () => Array.from(ctx.getImageData(0, 0, 1, 1).data).join(",");
    check(themeSwitch.getAttribute("role") === "switch" && !themeSwitch.checked &&
      themeSwitch.getAttribute("aria-label") === "黑夜模式" && themeLabel.title === "黑夜模式" &&
      themeLabel.textContent.trim() === "" && themeLabel.querySelector("svg") &&
      getComputedStyle(track, "::after").left === "3px" && background() === "255,255,255,255",
      "initial theme is not light");
    themeSwitch.focus();
    check(document.activeElement === themeSwitch, "theme switch is not keyboard focusable");
    themeLabel.click();
    check(themeSwitch.checked && roots[0].classList.contains("is-dark") &&
      !roots[1].classList.contains("is-dark") &&
      getComputedStyle(track, "::after").left === "19px", "dark theme toggle or isolation failed");
    check(background() === "23,30,40,255" && window.axisColor === "#e6edf3" &&
      getComputedStyle(roots[0].querySelector(".panel")).backgroundColor === "rgb(23, 30, 40)" &&
      getComputedStyle(themeLabel).color === "rgb(176, 190, 205)" &&
      getComputedStyle(element("tooltip")).backgroundColor === "rgba(39, 49, 62, 0.98)" &&
      getComputedStyle(roots[0].querySelector(".legend span"), "::before").backgroundColor === "rgb(255, 113, 113)",
      "dark theme colors not applied");
    check(!element("tooltip").hidden && range().includes("26–75 / 100"), "theme toggle changed chart state");
    axes(174, 25);
    element("zoom-out").click();
    check(range().includes("16–85 / 100"), "zoom out range: " + range());
    autoAxes();
    themeLabel.click();
    check(!themeSwitch.checked && background() === "255,255,255,255" &&
      window.axisColor === "#2d323a" && range().includes("16–85 / 100"), "light theme restore failed");
    horizontalWheel(20);
    check(range().includes("18–87 / 100"), "horizontal wheel did not pan forward: " + range());
    horizontalWheel(-20);
    check(range().includes("16–85 / 100"), "reverse horizontal wheel did not restore range: " + range());
    for (let i = 0; i < 10; i++) horizontalWheel(1);
    check(range().includes("17–86 / 100"), "small horizontal deltas did not accumulate: " + range());
    horizontalWheel(-10);
    check(range().includes("16–85 / 100"), "horizontal wheel did not pan back: " + range());
    horizontalWheel(200, {deltaY: 100});
    check(visibleCount() === 70 && !range().includes("16–85 / 100"),
      "horizontal-dominant wheel did not pan: " + range());
    element("reset").click();
    element("zoom-in").click();
    horizontalWheel(0, {deltaY: 100, shiftKey: true});
    horizontalWheel(100, {deltaY: 200, shiftKey: true});
    check(range().includes("16–85 / 100"), "Shift wheel changed range: " + range());
    autoAxes();
    element("reset").click();
    verticalWheel(-100, {deltaX: 20});
    check(visibleCount() === 95, "vertical-dominant wheel zoom should show 95 candles: " + range());
    autoAxes();
    verticalWheel(100);
    check(visibleCount() === 100, "reverse wheel zoom did not restore full range: " + range());
    autoAxes();
    element("reset").click();
    for (let i = 0; i < 100; i++) verticalWheel(-1);
    check(visibleCount() === 95, "small wheel deltas did not accumulate smoothly: " + range());
    element("reset").click();
    verticalWheel(-6.25, {deltaMode: WheelEvent.DOM_DELTA_LINE});
    check(visibleCount() === 95, "line wheel zoom units ignored: " + range());
    element("reset").click();
    roots[0].style.width = "350px";
    window.dispatchEvent(new Event("resize"));
    check(getComputedStyle(canvas).touchAction === "none", "touch gestures are not captured");
    const touchX = fraction => {
      const plotLeft = window.plotLeft.get(canvas);
      const width = canvas.clientWidth - 10 - plotLeft;
      const match = range().match(/(\d+)–(\d+) \/ 100/);
      const leftInset = Number(match[1]) === 1 ? Math.min(24, width / 4) : 0;
      const rightInset = Number(match[2]) === 100 ? Math.min(8, width / 4) : 0;
      return plotLeft + leftInset + fraction * (width - leftInset - rightInset);
    };
    const touch = (kind, id, px, py) => {
      canvas.dispatchEvent(new PointerEvent(kind, {pointerId: id, pointerType: "touch", button: 0,
        clientX: rect().left + px, clientY: rect().top + py, bubbles: true}));
    };
    touch("pointerdown", 11, touchX(0.5), y(0.5));
    touch("pointermove", 11, touchX(0.5) + 1, y(0.5) + 1);
    check(range().includes("1–100 / 100"), "small touch movement panned the chart");
    touch("pointerup", 11, touchX(0.5), y(0.5));
    touch("pointerleave", 11, touchX(0.5), y(0.5));
    check(!element("tooltip").hidden && element("tooltip").textContent.includes("2024-02-20") &&
      element("detail").textContent === "2024-02-20 开 80 高 150 低 50 收 120 涨跌 +0.84%" &&
      other("tooltip").hidden, "tap did not show candle details or affected another chart");
    touch("pointerdown", 11, touchX(0.25), y(0.5));
    touch("pointerup", 11, touchX(0.25), y(0.5));
    check(element("tooltip").textContent.includes("2024-01-26") &&
      element("detail").textContent.includes("开 55"), "second tap did not update candle details");
    touch("pointerdown", 11, touchX(0.25), y(0.5));
    touch("pointermove", 11, touchX(0.4), y(0.5));
    touch("pointerup", 11, touchX(0.4), y(0.5));
    check(element("tooltip").hidden, "drag incorrectly displayed candle details");
    touch("pointerdown", 11, touchX(0.5), y(0.5));
    touch("pointercancel", 11, touchX(0.5), y(0.5));
    check(element("tooltip").hidden, "cancelled tap displayed candle details");
    applyDates("2024-01-26", "2024-03-15");
    touch("pointerdown", 11, touchX(0), y(0.5));
    touch("pointermove", 11, touchX(0) + 2, y(0.5));
    touch("pointerup", 11, touchX(0), y(0.5));
    check(range().includes("26–75 / 100") && element("tooltip").textContent.includes("2024-01-26"),
      "tap on zoomed chart selected the wrong candle or moved the chart");
    touch("pointerdown", 11, touchX(0.3), y(0.5));
    touch("pointerdown", 12, touchX(0.5), y(0.5));
    touch("pointerup", 11, touchX(0.3), y(0.5));
    touch("pointerup", 12, touchX(0.5), y(0.5));
    check(element("tooltip").hidden, "two-finger gesture incorrectly displayed candle details");
    element("reset").click();
    const pinchStartX = [touchX(0.2), touchX(0.4)];
    const pinchMoveX = [touchX(0.1), touchX(0.5)];
    touch("pointerdown", 11, pinchStartX[0], y(0.5));
    touch("pointerdown", 12, pinchStartX[1], y(0.5));
    touch("pointermove", 11, pinchMoveX[0], y(0.5));
    touch("pointermove", 12, pinchMoveX[1], y(0.5));
    check(range().includes("16–65 / 100") && range(roots[1]).includes("1–100 / 100"),
      "pinch out did not zoom around the midpoint or changed another chart: " + range());
    autoAxes();
    touch("pointermove", 11, pinchStartX[0], y(0.5));
    touch("pointermove", 12, pinchStartX[1], y(0.5));
    check(range().includes("1–100 / 100"), "pinch in did not zoom out: " + range());
    touch("pointermove", 11, pinchMoveX[0], y(0.5));
    touch("pointermove", 12, pinchMoveX[1], y(0.5));
    touch("pointerup", 11, pinchMoveX[0], y(0.5));
    touch("lostpointercapture", 11, pinchMoveX[0], y(0.5));
    check(range().includes("16–65 / 100"), "lifting a finger changed zoom");
    const remainingX = pinchMoveX[1] - (canvas.clientWidth - 10 - window.plotLeft.get(canvas)) * 0.1;
    touch("pointermove", 12, remainingX, y(0.5));
    check(range().includes("21–70 / 100"), "remaining finger did not pan smoothly: " + range());
    touch("pointerup", 12, remainingX, y(0.5));
    touch("pointermove", 12, touchX(0.2), y(0.5));
    check(range().includes("21–70 / 100"), "touch continued after release");
    touch("pointerdown", 11, touchX(0.3), y(0.5));
    touch("pointerdown", 12, touchX(0.5), y(0.5));
    touch("pointerup", 12, touchX(0.5), y(0.5));
    touch("lostpointercapture", 12, touchX(0.5), y(0.5));
    touch("pointermove", 11, touchX(0.4), y(0.5));
    check(range().includes("16–65 / 100"), "first finger did not resume panning: " + range());
    touch("pointerup", 11, touchX(0.4), y(0.5));
    check(element("tooltip").hidden, "pinch incorrectly displayed candle details");
    element("reset").click();
    touch("pointerdown", 11, touchX(0.5), y(0.3));
    touch("pointerdown", 12, touchX(0.5), y(0.7));
    touch("pointermove", 11, touchX(0.5), y(0.1));
    touch("pointermove", 12, touchX(0.5), y(0.9));
    check(visibleCount() === 50, "vertical pinch did not zoom in: " + range());
    touch("pointermove", 11, touchX(0.5), y(-1));
    check(visibleCount() >= 30 && visibleCount() <= 32, "pinch passed calendar minimum: " + range());
    touch("pointercancel", 12, touchX(0.5), y(0.9));
    const cancelledRange = range();
    touch("pointermove", 11, touchX(0.1), y(0.5));
    check(range() === cancelledRange, "cancelled pinch continued moving the chart");
    touch("pointerdown", 11, touchX(0.2), y(0.5));
    touch("pointerdown", 12, touchX(0.4), y(0.5));
    document.dispatchEvent(new KeyboardEvent("keydown", {key: "Escape", bubbles: true, cancelable: true}));
    touch("pointermove", 12, touchX(0.8), y(0.5));
    check(range() === cancelledRange, "Escape did not stop the pinch");
    roots[0].style.width = "";
    window.dispatchEvent(new Event("resize"));
    element("reset").click();
    element("zoom-in").click();
    autoAxes();
    applyDates("2024-01-26", "2024-03-15");
    pointer("pointerdown", x(0.5), y(0.5));
    pointer("pointermove", x(0.6), y(0.6));
    check(range().includes("21–70 / 100"), "drag did not pan live: " + range());
    pointer("pointerup", x(0.6), y(0.6));
    check(range().includes("21–70 / 100") && range(roots[1]).includes("1–100 / 100"),
      "pan range or chart isolation: " + range());
    autoAxes();
    const wheel = new WheelEvent("wheel", {clientX: rect().left + x(0.5), clientY: rect().top + y(0.25),
      deltaY: 100, cancelable: true});
    canvas.dispatchEvent(wheel);
    autoAxes();
    pointer("pointerdown", x(0.2), y(0.2));
    pointer("pointermove", x(0.8), y(0.8));
    pointer("pointerup", x(0.8), y(0.8));
    autoAxes();
    for (let i = 0; i < 10; i++) element("zoom-out").click();
    check(range().includes("1–100 / 100"), "repeated zoom out range");
    axes(199, 0);
    element("reset").click();
    check(range().includes("1–100 / 100"), "reset range");
    axes(199, 0);
    applyDates("2024-01-26", "2024-03-15");
    pointer("pointerdown", x(0.5), y(0.5));
    pointer("pointermove", x(0.4), y(0.7));
    pointer("pointerup", x(0.4), y(0.7));
    check(range().includes("31–80 / 100"), "left drag did not pan forward: " + range());
    autoAxes();
    pointer("pointerdown", x(0.5), y(0.5), true);
    pointer("pointermove", x(0.6), y(0.5), true);
    pointer("pointerup", x(0.6), y(0.5), true);
    check(range().includes("26–75 / 100"), "Shift drag did not pan: " + range());
    for (let i = 0; i < 10; i++) element("zoom-in").click();
    const minCount = visibleCount();
    for (let i = 0; i < 100; i++) verticalWheel(-100);
    check(visibleCount() === minCount, "wheel zoom passed calendar minimum: " + range());
    verticalWheel(100);
    check(visibleCount() > minCount, "wheel zoom stuck at minimum: " + range());
    element("zoom-out").click();
    check(visibleCount() > minCount, "zoom out from minimum failed");
    autoAxes();
    applyDates("2024-01-26", "2024-03-15");
    pointer("pointerdown", x(0.5), y(0.5));
    pointer("pointermove", right + 1000, bottom + 100);
    check(range().includes("1–50 / 100"), "right drag did not clamp at start: " + range());
    pointer("pointermove", left - 1000, y(0.5));
    check(range().includes("51–100 / 100"), "left drag did not clamp at end: " + range());
    pointer("pointercancel", left - 1000, y(0.5));
    pointer("pointermove", x(0.5), y(0.5));
    check(range().includes("51–100 / 100"), "cancel did not stop dragging");
    autoAxes();
    applyDates("2024-01-26", "2024-03-15");
    pointer("pointerdown", x(0.5), y(0.5));
    canvas.dispatchEvent(new PointerEvent("pointermove", {pointerId: 2, clientX: rect().left + x(0.1),
      clientY: rect().top + y(0.5), bubbles: true}));
    check(range().includes("26–75 / 100"), "another pointer moved the chart");
    document.dispatchEvent(new KeyboardEvent("keydown", {key: "Escape", bubbles: true, cancelable: true}));
    pointer("pointermove", x(0.1), y(0.5));
    check(range().includes("26–75 / 100"), "Escape did not stop dragging");
    applyDates("2024-02-01", "2024-03-01");
    check(range().includes("32–61 / 100"), "February minimum range: " + range());
    pointer("pointerdown", left + 0.9 * (right - left), y(0.5));
    pointer("pointermove", left - 0.1 * (right - left), y(0.5));
    pointer("pointerup", left - 0.1 * (right - left), y(0.5));
    check(range().includes("61–90 / 100"), "drag changed zoom across months: " + range());
    element("reset").click();
    pointer("pointermove", x(0.5), y(0.5));
    const detail = element("tooltip");
    check(!detail.hidden && detail.textContent.includes("2024-02-20") &&
      !detail.textContent.includes("序号") && detail.textContent.includes("开 80") &&
      detail.textContent.includes("高 150") && detail.textContent.includes("低 50") &&
      detail.textContent.includes("收 120"), "hover data incorrect: " + detail.textContent);
    check(element("detail").textContent === "2024-02-20 开 80 高 150 低 50 收 120 涨跌 +0.84%" &&
      other("detail").textContent.includes("将鼠标移到图表上"), "bottom detail incorrect or shared");
    check(other("tooltip").hidden && getComputedStyle(detail).pointerEvents === "none", "tooltip isolation failed");
    pointer("pointermove", x(1), y(1));
    const chartBounds = canvas.parentElement.getBoundingClientRect(), tipBounds = detail.getBoundingClientRect();
    check(!detail.hidden && tipBounds.right <= chartBounds.right && tipBounds.bottom <= chartBounds.bottom &&
      tipBounds.left >= chartBounds.left && tipBounds.top >= chartBounds.top, "tooltip clipped at chart edge");
    pointer("pointerleave", x(1), y(1));
    check(detail.hidden && element("detail").textContent.includes("将鼠标移到图表上"),
      "hover state remains after leaving");
    pointer("pointermove", x(0.5), y(0.5));
    pointer("pointerdown", x(0.25), y(0.5));
    check(detail.hidden && element("detail").textContent.includes("将鼠标移到图表上"),
      "hover state remains while dragging");
    pointer("pointerup", x(0.75), y(0.5));
    check(range().includes("1–100 / 100"), "drag unexpectedly zoomed full range: " + range());
    axes(199, 0);
    element("reset").click();
    pointer("pointerdown", x(0.5), y(0.5), true);
    pointer("pointermove", x(0.5), y(0.6), true);
    pointer("pointerup", x(0.5), y(0.6), true);
    for (let i = 0; i < 55; i++) element("zoom-in").click();
    check(new Set(window.axisTicks).size === 5, "narrow price labels lost precision: " + window.axisTicks);
    pointer("pointermove", x(0.5), y(0.5));
    check(!detail.hidden, "tooltip missing after zoom");
    element("reset").click();
    check(detail.hidden && element("detail").textContent.includes("将鼠标移到图表上"),
      "hover state remains after reset");
    const otherCanvas = other("chart"), otherChart = otherCanvas.parentElement;
    roots[1].style.width = "220px";
    window.dispatchEvent(new Event("resize"));
    check(Math.abs(other("date-toggle").getBoundingClientRect().right - headingRight(roots[1])) < 1,
      "date range is not right-aligned in a narrow chart");
    const narrowToolbar = roots[1].querySelector(".heading").getBoundingClientRect();
    const narrowToggle = other("date-toggle").getBoundingClientRect();
    check(narrowToggle.left >= narrowToolbar.left && narrowToggle.right <= narrowToolbar.right,
      "date range control overflows the narrow toolbar");
    other("date-toggle").click();
    const narrowPanel = other("date-panel").getBoundingClientRect();
    check(narrowPanel.left >= narrowToolbar.left && narrowPanel.right <= narrowToolbar.right,
      "date range panel overflows the narrow chart");
    for (const input of [presetButton(roots[1], "1"), other("date-start"), other("date-end")]) {
      const bounds = input.getBoundingClientRect();
      check(bounds.left >= narrowPanel.left && bounds.right <= narrowPanel.right,
        "date control overflows the narrow panel");
    }
    other("date-toggle").click();
    otherChart.scrollLeft = 100;
    const otherRect = otherCanvas.getBoundingClientRect(), otherBounds = otherChart.getBoundingClientRect();
    otherCanvas.dispatchEvent(new PointerEvent("pointermove", {pointerId: 1, clientX: otherBounds.right - 20,
      clientY: otherRect.top + 100, bubbles: true}));
    const otherDetail = other("tooltip"), otherTip = otherDetail.getBoundingClientRect();
    check(!otherDetail.hidden && otherTip.left >= otherBounds.left && otherTip.right <= otherBounds.right,
      "tooltip clipped in horizontally scrolled chart");
    const labels = root => window.dateTicks.get(root.querySelector('[data-role="chart"]'));
    for (const root of [roots[3], roots[4]]) {
      check(root.querySelector('[data-role="date-start"]').disabled &&
        root.querySelector('[data-role="date-end"]').disabled &&
        Array.from(root.querySelectorAll("[data-preset]")).every(button => button.disabled) &&
        root.querySelector('[data-role="date-toggle"]').disabled &&
        root.querySelector('[data-role="date-unavailable"]').textContent, "missing dates not reported");
      for (let i = 0; i < 20; i++) root.querySelector('[data-role="zoom-in"]').click();
      const ticks = labels(root);
      if (root === roots[3]) {
        check(Number(ticks[ticks.length - 1].slice(1)) - Number(ticks[0].slice(1)) + 1 === 20,
          "undated data did not retain 20 candles: " + ticks);
      } else {
        const index = date => (Date.parse(date + "T00:00:00Z") - Date.UTC(2024, 0, 1)) / 86400000;
        check(index(ticks[ticks.length - 1]) - index(ticks[0]) + 1 === 20,
          "partially dated data did not retain 20 candles: " + ticks);
      }
    }
    const trading = roots[5], tradingCanvas = trading.querySelector('[data-role="chart"]');
    trading.querySelector('[data-role="date-toggle"]').click();
    presetButton(trading, "1").click();
    check(labels(trading)[0] === "2024-02-29" && labels(trading).at(-1) === "2024-03-29",
      "one-month preset did not follow trading dates: " + labels(trading));
    trading.querySelector('[data-role="date-toggle"]').click();
    trading.querySelector('[data-role="date-start"]').value = "2024-02-03";
    trading.querySelector('[data-role="date-end"]').value = "2024-03-10";
    trading.querySelector('[data-role="date-end"]').dispatchEvent(new Event("change", {bubbles: true}));
    check(labels(trading)[0] === "2024-02-05" && labels(trading).at(-1) === "2024-03-08",
      "date range did not skip non-trading days: " + labels(trading));
    trading.querySelector('[data-role="date-start"]').value = "2024-02-03";
    trading.querySelector('[data-role="date-end"]').value = "2024-02-04";
    trading.querySelector('[data-role="date-end"]').dispatchEvent(new Event("change", {bubbles: true}));
    check(trading.querySelector('[data-role="date-error"]').textContent &&
      labels(trading)[0] === "2024-02-05" && labels(trading).at(-1) === "2024-03-08",
      "range containing no trading days changed the chart");
    for (let i = 0; i < 20; i++) trading.querySelector('[data-role="zoom-in"]').click();
    const tradingRect = tradingCanvas.getBoundingClientRect();
    tradingCanvas.setPointerCapture = () => {};
    const tradingDates = JSON.parse(trading.querySelector('[data-role="chart-data"]').textContent).candles.map(c => c.date.slice(0, 10));
    const tradingCount = () => tradingDates.indexOf(labels(trading).at(-1)) - tradingDates.indexOf(labels(trading)[0]) + 1;
    const countBeforeDrag = tradingCount();
    for (const kind of ["pointerdown", "pointermove", "pointerup"]) {
      const px = kind === "pointerdown" ? 300 : 180;
      tradingCanvas.dispatchEvent(new PointerEvent(kind, {pointerId: 2, button: 0,
        clientX: tradingRect.left + px, clientY: tradingRect.top + 100, bubbles: true}));
    }
    check(tradingCount() === countBeforeDrag, "drag changed zoom at the calendar minimum: " + labels(trading));
    const short = roots[6];
    check(short.querySelector('[data-role="title"]').hidden &&
      Math.abs(short.querySelector('[data-role="date-toggle"]').getBoundingClientRect().right - headingRight(short)) < 1,
      "date range should remain right-aligned without a title");
    for (let i = 0; i < 10; i++) short.querySelector('[data-role="zoom-in"]').click();
    check(labels(short)[0] === "2024-01-01" && labels(short).at(-1) === "2024-01-05",
      "short dataset should remain fully visible: " + labels(short));
    const history = roots[7];
    const h = role => history.querySelector('[data-role="' + role + '"]');
    check(h("date-start").value === "2021-02-28" && h("date-end").value === "2024-02-29",
      "initial view should contain the latest three calendar years");
    check(labels(roots[8])[0] === "#0" && labels(roots[8]).at(-1) === "#399",
      "undated initial view should contain all candles: " + labels(roots[8]));
    check(roots[9].querySelector('[data-role="date-start"]').value === "2023-01-02" &&
      roots[9].querySelector('[data-role="date-end"]').value === "2024-07-10",
      "initial view should contain all data shorter than three years");
    check(roots[10].querySelector('[data-role="date-start"]').value === "2021-03-01" &&
      roots[10].querySelector('[data-role="date-end"]').value === "2024-02-29",
      "initial three-year range did not skip non-trading days");
    check(roots[11].querySelector('[data-role="date-toggle"]').disabled &&
      labels(roots[11])[0] === "2020-02-29" && labels(roots[11]).at(-1) === "2024-02-29",
      "unordered dates should show all candles");
    const longTrading = roots[9];
    longTrading.querySelector('[data-role="date-toggle"]').click();
    presetButton(longTrading, "3").click();
    longTrading.querySelector('[data-role="date-toggle"]').click();
    presetButton(longTrading, "200d").click();
    check(longTrading.querySelector('[data-role="date-start"]').value === "2023-12-25" &&
      longTrading.querySelector('[data-role="date-end"]').value === "2024-07-10",
      "200-day preset did not skip non-trading days");
    short.querySelector('[data-role="date-toggle"]').click();
    presetButton(short, "200d").click();
    check(labels(short)[0] === "2024-01-01" && labels(short).at(-1) === "2024-01-05",
      "200-day preset should show all of a short dataset");
    const preset = (value, start) => {
      h("date-toggle").click();
      presetButton(history, value).click();
      check(h("date-start").value === start && h("date-end").value === "2024-02-29" &&
        presetButton(history, value).getAttribute("aria-pressed") === "true" && h("date-panel").hidden &&
        h("date-summary").textContent === start + " – 2024-02-29",
        "wrong preset " + value + ": " + h("date-start").value);
    };
    preset("1", "2024-01-29");
    preset("2", "2023-12-29");
    preset("3", "2023-11-29");
    preset("6", "2023-08-29");
    preset("200d", "2023-08-14");
    preset("12", "2023-02-28");
    preset("24", "2022-02-28");
    preset("36", "2021-02-28");
    preset("60", "2020-02-29");
    preset("120", "2020-02-29");
    preset("all", "2020-02-29");
    preset("3", "2023-11-29");
    h("zoom-in").click();
    check(presetButton(history, "3").getAttribute("aria-pressed") === "false", "manual zoom did not clear preset");
    preset("12", "2023-02-28");
    h("date-toggle").click();
    h("date-start").value = "2023-01-01";
    h("date-start").dispatchEvent(new Event("change", {bubbles: true}));
    check(presetButton(history, "12").getAttribute("aria-pressed") === "false", "manual date did not clear preset");
    check(presetButton(roots[1], "12").getAttribute("aria-pressed") === "false", "preset changed another chart");
    document.body.dataset.selectionTest = "ok";
  } catch (error) {
    document.body.dataset.selectionTest = "error:" + error.message;
  }
});
</script>`
	html := `<!doctype html><html><head><meta charset="utf-8"><style>body{background:rgb(1,2,3)} button{cursor:default}</style></head><body>` +
		`<button id="outside">outside</button>` + setup + output.String() + output.String() + strokeOutput.String() + extraOutput.String() +
		pageOutput.String() + check + `</body></html>`
	dir := t.TempDir()
	path := filepath.Join(dir, "chart.html")
	if err := os.WriteFile(path, []byte(html), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, browser, "--headless", "--disable-gpu", "--disable-dev-shm-usage",
		"--user-data-dir="+filepath.Join(dir, "profile"), "--virtual-time-budget=5000", "--dump-dom", "file://"+path)
	result, err := cmd.Output()
	if err != nil {
		t.Fatalf("browser failed: %v", err)
	}
	if !bytes.Contains(result, []byte(`data-selection-test="ok"`)) {
		start := bytes.Index(result, []byte("data-selection-test="))
		if start >= 0 {
			end := bytes.IndexByte(result[start:], '>')
			if end > 0 {
				t.Fatalf("browser interaction failed: %s", result[start:start+end])
			}
		}
		t.Fatal("browser interaction test did not complete")
	}
}

func TestRenderHTMLLayout(t *testing.T) {
	browser := os.Getenv("CHAN_CHROMIUM")
	if browser == "" {
		t.Skip("set CHAN_CHROMIUM to run the browser interaction test")
	}
	candles := make([]Candle, 100)
	for i := range candles {
		price := float64(i)
		candles[i] = Candle{
			Date: time.Date(2024, 1, 1+i, 0, 0, 0, 0, time.UTC),
			Open: price + 30, High: price + 100, Low: price, Close: price + 70,
		}
	}
	page := NewHTMLPage()
	if err := page.AddChart(candles, ""); err != nil {
		t.Fatal(err)
	}
	for i := range candles {
		candles[i].Open += 12345678
		candles[i].High += 12345678
		candles[i].Low += 12345678
		candles[i].Close += 12345678
	}
	if err := page.AddChart(candles, ""); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	if err := page.RenderHTML(&output); err != nil {
		t.Fatal(err)
	}
	const setup = `<script>
window.requestAnimationFrame = callback => { callback(performance.now()); return 0; };
window.labels = new WeakMap();
const transform = CanvasRenderingContext2D.prototype.setTransform;
CanvasRenderingContext2D.prototype.setTransform = function(...args) {
  window.labels.set(this.canvas, []);
  return transform.apply(this, args);
};
const fillText = CanvasRenderingContext2D.prototype.fillText;
CanvasRenderingContext2D.prototype.fillText = function(text, x, y, ...args) {
  if ((this.textAlign === "right" && this.textBaseline === "middle") ||
      (this.textAlign === "left" && this.textBaseline === "top")) {
    window.labels.get(this.canvas).push({text, x, width: this.measureText(text).width, align: this.textAlign});
  }
  return fillText.call(this, text, x, y, ...args);
};
</script>`
	const check = `<script>
window.addEventListener("load", () => {
  try {
    const check = (condition, message) => { if (!condition) throw new Error(message); };
    const roots = document.querySelectorAll(".chanlun-chart");
    for (const width of window.innerWidth <= 600 ? [320, 390] : [800, 1200]) {
      for (const root of roots) {
        root.style.width = width + "px";
        window.dispatchEvent(new Event("resize"));
        const chart = root.querySelector(".chart"), canvas = root.querySelector("canvas");
        const labels = window.labels.get(canvas);
        const prices = labels.filter(label => label.align === "right");
        const dates = labels.filter(label => label.align === "left");
        check(canvas.clientWidth === width - 12 && chart.scrollWidth === chart.clientWidth,
          "chart width or overflow: " + width + ", " + canvas.clientWidth);
        check(prices.length === 5 && dates.length >= 2 &&
          prices.every(label => label.x - label.width >= 0) &&
          dates.every(label => label.x >= 0 && label.x + label.width <= canvas.clientWidth + 0.1),
          "axis labels clipped: " + JSON.stringify(labels));
        if (root === roots[0]) check(prices[0].x + 6 <= 70, "price axis leaves too much blank space");
      }
    }
    document.body.dataset.layout = "ok";
  } catch (error) {
    document.body.dataset.layout = "error:" + error.message;
  }
});
</script>`
	html := `<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">` +
		setup + `</head><body>` + output.String() + check + `</body></html>`
	dir := t.TempDir()
	path := filepath.Join(dir, "mobile.html")
	if err := os.WriteFile(path, []byte(html), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, viewport := range []string{"500,900", "1000,900"} {
		cmd := exec.CommandContext(ctx, browser, "--headless", "--disable-gpu", "--disable-dev-shm-usage",
			"--window-size="+viewport, "--user-data-dir="+filepath.Join(dir, "profile-"+viewport),
			"--virtual-time-budget=5000", "--dump-dom", "file://"+path)
		result, err := cmd.Output()
		if err != nil {
			t.Fatalf("browser failed for %s: %v", viewport, err)
		}
		if !bytes.Contains(result, []byte(`data-layout="ok"`)) {
			start := bytes.Index(result, []byte("data-layout="))
			if start >= 0 {
				end := bytes.IndexByte(result[start:], '>')
				if end > 0 {
					t.Fatalf("layout failed for %s: %s", viewport, result[start:start+end])
				}
			}
			t.Fatalf("layout test did not complete for %s", viewport)
		}
	}
}

func TestChineseFontCoversHTML(t *testing.T) {
	parsed, err := opentype.Parse(chineseFont)
	if err != nil {
		t.Fatal(err)
	}
	markerFont, err := opentype.Parse(divergenceFont)
	if err != nil {
		t.Fatal(err)
	}
	var buffer sfnt.Buffer
	for _, r := range chartHTML + "上证指数深证成指" {
		if !unicode.Is(unicode.Han, r) && !(r >= 0x3000 && r <= 0x303f) && !(r >= 0xff00 && r <= 0xffef) {
			continue
		}
		glyph, err := parsed.GlyphIndex(&buffer, r)
		if err == nil && glyph == 0 {
			glyph, err = markerFont.GlyphIndex(&buffer, r)
		}
		if err != nil || glyph == 0 {
			t.Errorf("missing glyph %q: %v", r, err)
		}
	}
}
