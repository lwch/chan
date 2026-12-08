package chanlun

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"testing"
	"time"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
)

func TestDrawDateAxis(t *testing.T) {
	location := time.FixedZone("CST", 8*60*60)
	date := func(day, hour, minute, second, nanosecond int) time.Time {
		return time.Date(2024, time.January, day, hour, minute, second, nanosecond, location)
	}
	tests := []struct {
		name   string
		dates  []time.Time
		labels []string
		title  string
	}{
		{"daily", []time.Time{date(1, 0, 0, 0, 0), date(2, 0, 0, 0, 0), date(3, 0, 0, 0, 0), date(4, 0, 0, 0, 0), date(5, 0, 0, 0, 0)},
			[]string{"2024-01-01", "2024-01-02", "2024-01-03", "2024-01-04", "2024-01-05"}, "日期"},
		{"mixed intraday", []time.Time{date(1, 9, 30, 0, 0), date(1, 9, 31, 0, 0), {}, date(1, 9, 33, 12, 0), date(1, 9, 34, 0, 0)},
			[]string{"2024-01-01 09:30:00", "2024-01-01 09:31:00", "#2", "2024-01-01 09:33:12", "2024-01-01 09:34:00"}, "日期/序号"},
		{"nanoseconds", []time.Time{date(1, 0, 0, 0, 100)}, []string{"2024-01-01 00:00:00.0000001"}, "日期"},
		{"no dates", make([]time.Time, 5), []string{"0", "1", "2", "3", "4"}, "序号"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			candles := make([]Candle, len(tt.dates))
			for i, date := range tt.dates {
				candles[i] = Candle{Date: date, Open: 1, High: 2, Low: 0, Close: 1}
			}
			var buf bytes.Buffer
			if err := RenderPNG(&buf, candles); err != nil {
				t.Fatal(err)
			}
			img, err := png.Decode(&buf)
			if err != nil {
				t.Fatal(err)
			}
			expected := image.NewRGBA(img.Bounds())
			draw.Draw(expected, expected.Bounds(), image.NewUniform(chartWhite), image.Point{}, draw.Src)
			for i, label := range tt.labels {
				px := (plotLeft + plotRight) / 2
				if len(tt.labels) > 1 {
					px = plotLeft + int(math.Round(float64(plotRight-plotLeft)*float64(i)/float64(len(tt.labels)-1)))
				}
				left := px - len(label)*7/2
				if left < 0 {
					left = 0
				}
				if left+len(label)*7 > chartWidth {
					left = chartWidth - len(label)*7
				}
				text(expected, left, plotBottom+20, label, chartText)
			}
			face, err := chartFont()
			if err != nil {
				t.Fatal(err)
			}
			defer face.Close()
			chineseText(expected, face, plotRight-font.MeasureString(face, tt.title).Ceil(), plotBottom+42, tt.title, chartText)
			for y := plotBottom + 8; y < chartHeight; y++ {
				for x := 0; x < chartWidth; x++ {
					got := color.RGBAModel.Convert(img.At(x, y)).(color.RGBA)
					want := color.RGBAModel.Convert(expected.At(x, y)).(color.RGBA)
					if got != want {
						t.Fatalf("unexpected axis text pixel at (%d,%d)", x, y)
					}
				}
			}
		})
	}
}

func TestChineseFontCoversChartLabels(t *testing.T) {
	parsed, err := opentype.Parse(chineseFont)
	if err != nil {
		t.Fatal(err)
	}
	var buffer sfnt.Buffer
	for _, r := range "上涨下跌线段中枢笔未确认日期序号/" {
		glyph, err := parsed.GlyphIndex(&buffer, r)
		if err != nil || glyph == 0 {
			t.Errorf("missing glyph %q: %v", r, err)
		}
	}
}

func TestDrawChineseLegend(t *testing.T) {
	var buf bytes.Buffer
	if err := RenderPNG(&buf, []Candle{{Open: 1, High: 2, Low: 0, Close: 1}}); err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(&buf)
	if err != nil {
		t.Fatal(err)
	}
	assertPNGLegend(t, img, chartWidth, 1)
}

func assertPNGLegend(t *testing.T, img image.Image, width int, scale float64) {
	t.Helper()
	face, err := chartFont()
	if err != nil {
		t.Fatal(err)
	}
	defer face.Close()
	expected := []struct {
		label string
		color color.Color
		kind  string
	}{
		{"上涨", chartUp, "box"},
		{"下跌", chartDown, "box"},
		{"笔", chartStroke, "line"},
		{"线段", chartLine, "line"},
		{"线段中枢", chartBorder, "box"},
		{"笔中枢", chartStrokeBorder, "box"},
		{"未确认笔", chartPendingStroke, "dashed"},
		{"未确认线段", chartPending, "dashed"},
	}
	items := legendRows(face, width)
	for _, want := range expected {
		var found *legendItem
		for i := range items {
			if items[i].label == want.label {
				found = &items[i]
				break
			}
		}
		if found == nil {
			t.Errorf("missing legend item %q", want.label)
			continue
		}
		if found.kind != want.kind || color.RGBAModel.Convert(found.color) != color.RGBAModel.Convert(want.color) {
			t.Errorf("legend item %q has kind %q and color %v", want.label, found.kind, found.color)
		}
		x := int(math.Round(float64(plotLeft+found.offset+1) * scale))
		y := int(math.Round(float64(found.row*24+19) * scale))
		if got := color.RGBAModel.Convert(img.At(x, y)); got != color.RGBAModel.Convert(want.color) {
			t.Errorf("legend item %q has rendered color %v", want.label, got)
		}
	}
}

func TestDrawPNGWithSegmentsAndCenter(t *testing.T) {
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
		open, close := p-0.05, p+0.05
		if i%2 == 0 {
			open, close = close, open
		}
		candles[i] = Candle{Open: open, High: p + 0.1, Low: p - 0.1, Close: close}
	}
	result, err := Analyze(candles)
	if err != nil || len(result.Segments) != 3 || len(result.Centers) != 1 || len(result.StrokeCenters) == 0 {
		t.Fatalf("invalid chart fixture: %+v, %v", result, err)
	}
	var tooSmall bytes.Buffer
	if err := RenderPNG(&tooSmall, candles, 320, 188); err == nil || tooSmall.Len() != 0 {
		t.Fatal("expected an error without output when strength panels do not fit")
	}
	for _, size := range [][2]int{{1600, 900}, {1200, 600}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			var buf bytes.Buffer
			if err := RenderPNG(&buf, candles, size[0], size[1]); err != nil {
				t.Fatal(err)
			}
			img, err := png.Decode(&buf)
			if err != nil {
				t.Fatal(err)
			}
			right, bottom := size[0]-30, size[1]-55-110-90
			counts := map[color.RGBA]int{chartUp: 0, chartDown: 0, chartLine: 0, chartStroke: 0, chartStrokeBorder: 0, chartPending: 0}
			for y := plotTop; y <= bottom; y++ {
				for x := plotLeft; x <= right; x++ {
					c := color.RGBAModel.Convert(img.At(x, y)).(color.RGBA)
					if _, ok := counts[c]; ok {
						counts[c]++
					}
				}
			}
			for c, count := range counts {
				if count == 0 {
					t.Errorf("missing chart element with color %v", c)
				}
			}
			x := func(index int) int {
				return plotLeft + int(math.Round(float64(index)*float64(right-plotLeft)/float64(len(candles)-1)))
			}
			strengthTop := bottom + 50
			for _, panel := range []struct {
				name      string
				index, y  int
				direction Direction
			}{
				{"segment", result.Segments[0].End.Index, strengthTop + 90 - 8 - 1, result.Segments[0].Direction},
				{"stroke", result.Strokes[0].End.Index, size[1] - 4 - 1, result.Strokes[0].Direction},
			} {
				want := chartUp
				if panel.direction == Down {
					want = chartDown
				}
				if got := color.RGBAModel.Convert(img.At(x(panel.index), panel.y)); got != want {
					t.Errorf("%s strength bar missing at endpoint: %v", panel.name, got)
				}
			}
			strokeCenter := result.StrokeCenters[0]
			left := plotLeft + int(float64(strokeCenter.Start.Index)*float64(right-plotLeft)/float64(len(candles)-1))
			_, _, high := centerDisplayBounds(result.Strokes[strokeCenter.StartStroke:strokeCenter.EndStroke+1],
				strokeCenter.Low, strokeCenter.High, func(s Stroke) (Point, Point) { return s.Start, s.End })
			top := plotTop + int(math.Round((12.1-high)/(12.1-(-0.1))*float64(bottom-plotTop)))
			if got := color.RGBAModel.Convert(img.At(left+4, top)).(color.RGBA); got != chartStrokeBorder {
				t.Errorf("stroke center border missing at its expected bounds: %v", got)
			}
		})
	}
}

func TestDrawStrokeStrengthDivergence(t *testing.T) {
	face, err := fontFace(divergenceFont)
	if err != nil {
		t.Fatal(err)
	}
	defer face.Close()
	img := image.NewRGBA(image.Rect(0, 0, 400, 250))
	draw.Draw(img, img.Bounds(), image.NewUniform(chartWhite), image.Point{}, draw.Src)
	strengths := []StrokeStrength{{Direction: Up, End: Point{Index: 1}, Magnitude: 10}}
	drawStrokeStrengthBars(img, face, strengths, map[int]bool{1: true},
		func(int) int { return 200 }, 1, 400, 90, 370, 150, 246)
	if img.RGBAAt(200, 245) != chartUp {
		t.Fatal("strength bar missing at stroke endpoint")
	}
	if img.RGBAAt(200, 197) != chartPending {
		t.Fatal("divergence arrow does not point to the bar")
	}
	foundMarker := false
	for y := 150; y < 246; y++ {
		for x := 190; x < 245; x++ {
			if img.RGBAAt(x, y) == chartPending {
				foundMarker = true
			}
		}
	}
	if !foundMarker {
		t.Fatal("divergence label or arrow missing")
	}
}

func TestDrawStrokeStrengthBarsWithoutValues(t *testing.T) {
	face, err := fontFace(divergenceFont)
	if err != nil {
		t.Fatal(err)
	}
	defer face.Close()
	for _, scale := range []float64{1, 2} {
		t.Run(fmt.Sprint(scale), func(t *testing.T) {
			img := image.NewRGBA(image.Rect(0, 0, 800, 500))
			draw.Draw(img, img.Bounds(), image.NewUniform(chartWhite), image.Point{}, draw.Src)
			strengths := []StrokeStrength{
				{Direction: Up, End: Point{Index: 1}, Magnitude: 12.34},
				{Direction: Down, End: Point{Index: 2}, Magnitude: 56.78},
			}
			drawStrokeStrengthBars(img, face, strengths, map[int]bool{2: true},
				func(index int) int { return index * 200 }, scale, 800, 90, 770, 150, 400)
			if img.RGBAAt(200, 399) != chartUp || img.RGBAAt(400, 399) != chartDown {
				t.Fatal("strength bars missing")
			}
			for y := 0; y < img.Bounds().Dy(); y++ {
				for x := 0; x < img.Bounds().Dx(); x++ {
					if img.RGBAAt(x, y) == chartText {
						t.Fatalf("unexpected strength value at (%d, %d)", x, y)
					}
				}
			}
		})
	}
}

func TestDrawShowsAllInputData(t *testing.T) {
	for _, dated := range []bool{false, true} {
		candles := make([]Candle, 400)
		for i := range candles {
			candles[i] = Candle{Open: 5, High: 10, Low: 0, Close: 5}
			if dated {
				candles[i].Date = time.Date(2023, 1, 1+i, 0, 0, 0, 0, time.UTC)
			}
		}
		candles[0].High = 1000
		var output bytes.Buffer
		if err := RenderPNG(&output, candles); err != nil {
			t.Fatal(err)
		}
		img, err := png.Decode(&output)
		if err != nil {
			t.Fatal(err)
		}
		scale := float64(img.Bounds().Dx()) / chartWidth
		left, top := int(math.Round(plotLeft*scale)), int(math.Round(plotTop*scale))
		if got := color.RGBAModel.Convert(img.At(left, top)); got != chartFlat {
			t.Errorf("dated %v: first candle's high is missing from the plot: %v", dated, got)
		}
	}
}

func TestRenderPNGDimensions(t *testing.T) {
	candles := []Candle{
		{Open: 5, High: 100, Low: 0, Close: 5},
		{Open: 5, High: 20, Low: -10, Close: 5},
	}
	for _, tt := range []struct {
		name       string
		dimensions []int
		width      int
		height     int
		top        int
	}{
		{"default", nil, 1600, 900, 45},
		{"width only", []int{800}, 800, 900, 45},
		{"custom", []int{1200, 600}, 1200, 600, 45},
		{"wrapped legend", []int{400, 300}, 400, 300, 93},
		{"minimum size", []int{320, 188}, 320, 188, 93},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := RenderPNG(&buf, candles, tt.dimensions...); err != nil {
				t.Fatal(err)
			}
			img, err := png.Decode(&buf)
			if err != nil {
				t.Fatal(err)
			}
			if img.Bounds().Dx() != tt.width || img.Bounds().Dy() != tt.height {
				t.Fatalf("unexpected dimensions: %v", img.Bounds())
			}
			for _, p := range []image.Point{{X: plotLeft, Y: tt.top}, {X: tt.width - 30, Y: tt.height - 55}} {
				if got := color.RGBAModel.Convert(img.At(p.X, p.Y)); got != chartFlat {
					t.Errorf("candle missing at %v: %v", p, got)
				}
			}
			assertPNGLegend(t, img, tt.width, 1)
		})
	}
}

func TestRenderPNGAutomaticSize(t *testing.T) {
	for _, count := range []int{200, 201, 400, 1000, 1000000} {
		width, height := automaticPNGSize(count)
		if width < 1600 || width > 9600 || height < 900 || height > 5400 {
			t.Errorf("%d candles: invalid size %dx%d", count, width, height)
		}
		if count == 200 && (width != 1600 || height != 900) {
			t.Errorf("200 candles: got %dx%d, want 1600x900", width, height)
		}
		if count == 1000000 && (width != 9600 || height != 5400) {
			t.Errorf("capped size: got %dx%d, want 9600x5400", width, height)
		}
		scale := float64(width) / chartWidth
		plotWidth := width - int(math.Round(90*scale)) - int(math.Round(30*scale))
		if count > 200 && width < 9600 &&
			float64(plotWidth)*199/float64(count-1) < 1480 {
			t.Errorf("%d candles: 200-candle span is too narrow in %dpx image", count, width)
		}
	}
	candles := make([]Candle, 400)
	for i := range candles {
		candles[i] = Candle{Open: 1, High: 2, Low: 0, Close: 1}
	}
	var buf bytes.Buffer
	if err := RenderPNG(&buf, candles); err != nil {
		t.Fatal(err)
	}
	config, err := png.DecodeConfig(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	width, height := automaticPNGSize(len(candles))
	if config.Width != width || config.Height != height || width <= 1600 || height <= 900 {
		t.Fatalf("automatic output dimensions: %dx%d, expected %dx%d", config.Width, config.Height, width, height)
	}
	scale := float64(config.Width) / chartWidth
	left := int(math.Round(90 * scale))
	right := config.Width - int(math.Round(30*scale))
	x := func(index int) int {
		return left + int(math.Round(float64(index)*float64(right-left)/float64(len(candles)-1)))
	}
	for first := 0; first+199 < len(candles); first++ {
		if span := x(first+199) - x(first); span < 1480 {
			t.Fatalf("200 candles at index %d span only %d pixels", first, span)
		}
	}
	img, err := png.Decode(&buf)
	if err != nil {
		t.Fatal(err)
	}
	assertPNGLegend(t, img, int(math.Round(float64(config.Width)/scale)), scale)
	scaled := func(value int) int { return int(math.Round(float64(value) * scale)) }
	legendText := image.Rect(scaled(110), scaled(10), scaled(142), scaled(27))
	axisText := image.Rect(scaled(75), scaled(35), scaled(90), scaled(50))
	for _, area := range []image.Rectangle{legendText, axisText} {
		found := false
		for y := area.Min.Y; y < area.Max.Y && !found; y++ {
			for x := area.Min.X; x < area.Max.X; x++ {
				if color.RGBAModel.Convert(img.At(x, y)) != chartWhite {
					found = true
					break
				}
			}
		}
		if !found {
			t.Errorf("scaled text missing in %v", area)
		}
	}
	top := scaled(plotTop)
	bottom := config.Height - scaled(55)
	gridY := top + (bottom-top)/4
	for y := gridY; y < gridY+scaled(1); y++ {
		if got := color.RGBAModel.Convert(img.At(left+3, y)); got != chartGrid {
			t.Errorf("scaled grid missing at (%d,%d): %v", left+3, y, got)
		}
	}
	buf.Reset()
	if err := RenderPNG(&buf, candles, 800); err != nil {
		t.Fatal(err)
	}
	config, err = png.DecodeConfig(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if config.Width != 800 || config.Height != 900 {
		t.Fatalf("explicit width: got %dx%d, want 800x900", config.Width, config.Height)
	}
}

func TestRenderPNGInvalidDimensions(t *testing.T) {
	candles := []Candle{{Open: 1, High: 2, Low: 0, Close: 1}}
	for _, dimensions := range [][]int{
		{0}, {-1}, {319, 900}, {400, 0}, {400, -1}, {400, 150}, {320, 187},
		{1600, 900, 1}, {math.MaxInt, math.MaxInt},
	} {
		var buf bytes.Buffer
		if err := RenderPNG(&buf, candles, dimensions...); err == nil {
			t.Errorf("expected error for dimensions %v", dimensions)
		}
		if buf.Len() != 0 {
			t.Errorf("wrote output for invalid dimensions %v", dimensions)
		}
	}
}

func TestDrawClipsLinesAtPlotBounds(t *testing.T) {
	img := image.NewRGBA(image.Rect(10, 10, 101, 101))
	clippedLine(img, -1000, -1000, 110, 110, chartStroke, false)
	if got := img.RGBAAt(10, 10); got != chartStroke {
		t.Fatalf("crossing line missing at plot boundary: %v", got)
	}
	if got := img.RGBAAt(50, 50); got != chartStroke {
		t.Fatalf("crossing line missing inside plot: %v", got)
	}
	clippedLine(img, -1000, 5, 2000, 5, chartLine, false)
	if got := img.RGBAAt(50, 10); got == chartLine {
		t.Fatalf("offscreen line was drawn on the plot boundary: %v", got)
	}
}

func TestPendingSegmentShanghaiTail(t *testing.T) {
	strokes := strokesFromPrices(
		3674.40, 3350, 3500, 3040.69, 3313.51, 3277.55, 3417.31, 3332.49,
		3888.60, 3732.84, 4025.70, 3922.58, 4034.08, 3816.58, 3936.31,
		3815.84, 4190.87, 4002.78, 4197.23, 3794.68, 4258.86, 3927.85,
		4175.35, 3741.11, 3995.18, 3455.04,
	)
	confirmed := []Segment{{StartStroke: 0, EndStroke: 2}}
	start, end, ok := pendingSegment(strokes, confirmed)
	if !ok || start != (Point{3, 3040.69}) || end != (Point{20, 4258.86}) {
		t.Fatalf("unexpected provisional segment: %v -> %v, ok=%v", start, end, ok)
	}
}

func pendingSplitPrices() []float64 {
	return []float64{
		2216.96, 1593, 1835.90, 1700, 2077, 1858.01, 1939.50, 1811.01, 1902.18, 1333,
		1935, 1760, 1887, 1723.97, 1848, 1684.01, 1782.77, 1618, 1800, 1686.48, 1935,
		1616.25, 1850, 1635, 1749.58, 1555.55, 1749.10, 1680.58, 1739.44, 1634.03,
		1777.80, 1414.01, 1513.01, 1410.10, 1529.98, 1361.30, 1469, 1245.83, 1910,
		1478.96, 1667.11, 1488.88, 1579.73, 1400.01, 1657.99, 1462, 1645, 1401.18,
		1499, 1414, 1538.02, 1322.01, 1568, 1383.20, 1498.07, 1151.01, 1363.35,
		1270.33, 1338.86, 1228.10, 1489.09,
	}
}

func TestPendingSegmentsAfterUnconfirmedSplit(t *testing.T) {
	prices := pendingSplitPrices()
	for _, sign := range []float64{1, -1} {
		values := make([]float64, len(prices))
		for i, price := range prices {
			values[i] = sign * price
		}
		strokes := strokesFromPrices(values...)
		segments := makeSegments(strokes)
		if len(segments) == 0 || segments[len(segments)-1].End.Price != sign*1245.83 {
			t.Fatalf("sign %v: unexpected confirmed segments: %+v", sign, segments)
		}
		pending := pendingSegments(strokes, segments)
		if len(pending) != 2 || pending[0].Start.Price != sign*1245.83 ||
			pending[0].End.Price != sign*1910 || pending[1].Start != pending[0].End ||
			pending[1].End.Price != sign*1151.01 {
			t.Fatalf("sign %v: missing provisional split and lower extreme: %+v", sign, pending)
		}
		confirmed := makeSegments(strokesFromPrices(append(values, sign*1400, sign*1450, sign*1350)...))
		if len(confirmed) < len(segments)+2 ||
			confirmed[len(segments)].End.Price != sign*1910 ||
			confirmed[len(segments)+1].End.Price != sign*1151.01 {
			t.Fatalf("sign %v: split not confirmed after reverse fractal: %+v", sign, confirmed)
		}
	}
}

func TestRenderPendingSplit(t *testing.T) {
	turns := pendingSplitPrices()
	prices := []float64{turns[0] - 1, turns[0]}
	for i := 1; i < len(turns); i++ {
		for step := 1; step <= 4; step++ {
			prices = append(prices, turns[i-1]+(turns[i]-turns[i-1])*float64(step)/4)
		}
	}
	prices = append(prices, turns[len(turns)-1]-1)
	candles := make([]Candle, len(prices))
	low, high := math.Inf(1), math.Inf(-1)
	for i, price := range prices {
		candles[i] = Candle{Open: price, Close: price, Low: price - 0.1, High: price + 0.1}
		low, high = math.Min(low, candles[i].Low), math.Max(high, candles[i].High)
	}
	var html bytes.Buffer
	if err := RenderHTML(&html, candles, ""); err != nil {
		t.Fatal(err)
	}
	data := parseHTMLChartData(t, html.String(), 0)
	if len(data.Pending) != 2 || data.Pending[0].Start.Price != 1245.83-0.1 ||
		data.Pending[0].End.Price != 1910+0.1 || data.Pending[1].Start != data.Pending[0].End ||
		data.Pending[1].End.Price != 1151.01-0.1 {
		t.Fatalf("incorrect HTML pending segments: %+v", data.Pending)
	}
	var output bytes.Buffer
	if err := RenderPNG(&output, candles, 1600, 900); err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(&output)
	if err != nil {
		t.Fatal(err)
	}
	pending := data.Pending[1]
	x := func(p Point) float64 { return 90 + float64(p.Index)*1480/float64(len(candles)-1) }
	y := func(p Point) float64 { return 45 + (high-p.Price)*600/(high-low) }
	matches := 0
	for i := 10; i <= 90; i++ {
		fraction := float64(i) / 100
		px := int(math.Round(x(pending.Start)*(1-fraction) + x(pending.End)*fraction))
		py := int(math.Round(y(pending.Start)*(1-fraction) + y(pending.End)*fraction))
		for dy := -2; dy <= 2; dy++ {
			for dx := -2; dx <= 2; dx++ {
				if color.RGBAModel.Convert(img.At(px+dx, py+dy)) == chartPending {
					matches++
				}
			}
		}
	}
	if matches < 10 {
		t.Fatalf("missing PNG provisional line: %d matching pixels", matches)
	}
}

func TestAnalyzeExtendsLastStrokeToNewExtreme(t *testing.T) {
	for _, tt := range []struct {
		name      string
		prices    []float64
		direction Direction
		end       Point
	}{
		{"downstroke new low", []float64{5, 4, 3, 4, 5, 6, 7, 6, 5, 4, 3, 4, 2}, Down, Point{12, 2}},
		{"upstroke new high", []float64{5, 6, 7, 6, 5, 4, 3, 4, 5, 6, 7, 6, 8}, Up, Point{12, 9}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			candles := make([]Candle, len(tt.prices))
			for i, price := range tt.prices {
				candles[i] = Candle{
					Date: time.Date(2026, 11, 15+i, 0, 0, 0, 0, time.UTC),
					Open: price, High: price + 1, Low: price, Close: price,
				}
			}
			result, err := Analyze(candles)
			if err != nil {
				t.Fatal(err)
			}
			last := result.Strokes[len(result.Strokes)-1]
			if last.Direction != tt.direction || last.End != tt.end {
				t.Fatalf("last stroke = %+v, want direction %v end %+v", last, tt.direction, tt.end)
			}
			if _, _, ok := pendingStroke(candles, result.Strokes); ok {
				t.Fatal("current directional extreme remained provisional")
			}
			var html bytes.Buffer
			if err := RenderHTML(&html, candles, ""); err != nil {
				t.Fatal(err)
			}
			data := parseHTMLChartData(t, html.String(), 0)
			if data.PendingStroke != nil || data.Strokes[len(data.Strokes)-1].End != tt.end {
				t.Fatalf("HTML result did not confirm the latest extreme: %+v", data)
			}
		})
	}
}

func TestPendingSegmentRequiresValidTail(t *testing.T) {
	tests := []struct {
		name   string
		prices []float64
		want   bool
		end    float64
	}{
		{"too few strokes", []float64{0, 10, 5}, false, 0},
		{"upward extreme", []float64{0, 10, 5, 12, 7, 9}, true, 12},
		{"downward extreme", []float64{0, -10, -5, -12, -7, -9}, true, -12},
		{"first stroke remains extreme", []float64{0, 10, 5, 9}, false, 0},
		{"start broken", []float64{0, 10, -1, 12}, false, 0},
		{"start broken after peak", []float64{0, 10, 5, 12, 7, 9, -1}, false, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, end, ok := pendingSegment(strokesFromPrices(tt.prices...), nil)
			if ok != tt.want || (ok && end.Price != tt.end) {
				t.Fatalf("got end=%v ok=%v", end, ok)
			}
		})
	}
}

func TestDrawAggregatesCandlesForDisplay(t *testing.T) {
	candles := make([]Candle, 2000)
	for i := range candles {
		candles[i] = Candle{Date: time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC), Open: 10, High: 11, Low: 9, Close: 10}
	}
	candles[1000].High = 25
	candles[len(candles)-1].Low = -5
	var buf bytes.Buffer
	if err := RenderPNG(&buf, candles, 1600, 900); err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(&buf)
	if err != nil {
		t.Fatal(err)
	}
	highX := plotLeft + int(math.Round(1000*float64(plotRight-plotLeft)/float64(len(candles)-1)))
	for _, p := range []struct{ x, y int }{{highX, plotTop}, {plotRight, plotBottom}} {
		if got := color.RGBAModel.Convert(img.At(p.x, p.y)).(color.RGBA); got != chartFlat {
			t.Errorf("aggregated wick missing at %v: %v", p, got)
		}
	}
}

type failingWriter struct{ err error }

func (w failingWriter) Write([]byte) (int, error) { return 0, w.err }

func TestDrawErrorsAndFlatPrices(t *testing.T) {
	if err := RenderPNG(nil, []Candle{{}}); err == nil {
		t.Fatal("expected nil writer error")
	}
	if err := RenderPNG(&bytes.Buffer{}, nil); err == nil {
		t.Fatal("expected empty input error")
	}
	if err := RenderPNG(&bytes.Buffer{}, []Candle{{High: 1, Low: 0, Open: math.NaN()}}); err == nil {
		t.Fatal("expected invalid candle error")
	}
	writeErr := errors.New("write failed")
	if err := RenderPNG(failingWriter{writeErr}, []Candle{{Open: 1, High: 1, Low: 1, Close: 1}}); !errors.Is(err, writeErr) {
		t.Fatalf("expected writer error, got %v", err)
	}
	var buf bytes.Buffer
	if err := RenderPNG(&buf, []Candle{{Open: 1, High: 1, Low: 1, Close: 1}}); err != nil {
		t.Fatalf("flat candle: %v", err)
	}
	if _, err := png.Decode(&buf); err != nil {
		t.Fatalf("flat candle PNG: %v", err)
	}
	buf.Reset()
	extreme := []Candle{{Open: 0, High: math.MaxFloat64, Low: -math.MaxFloat64, Close: 0}}
	if err := RenderPNG(&buf, extreme); err != nil {
		t.Fatalf("extreme prices: %v", err)
	}
	if _, err := png.Decode(&buf); err != nil {
		t.Fatalf("extreme prices PNG: %v", err)
	}
}
