package chanlun

import (
	_ "embed"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"math"
	"strconv"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
)

//go:embed fonts/NotoSansSC-subset.ttf
var chineseFont []byte

//go:embed fonts/NotoSansSC-divergence.ttf
var divergenceFont []byte

const (
	chartWidth  = 1600
	chartHeight = 900
	plotLeft    = 90
	plotRight   = chartWidth - 30
	plotTop     = 45
	plotBottom  = chartHeight - 55
)

var (
	chartWhite         = color.RGBA{255, 255, 255, 255}
	chartGrid          = color.RGBA{233, 237, 243, 255}
	chartText          = color.RGBA{45, 50, 58, 255}
	chartMuted         = color.RGBA{101, 112, 124, 255}
	chartUp            = color.RGBA{205, 43, 43, 255}
	chartDown          = color.RGBA{0, 139, 88, 255}
	chartFlat          = color.RGBA{100, 105, 110, 255}
	chartLine          = color.RGBA{35, 91, 210, 255}
	chartStroke        = color.RGBA{97, 125, 147, 255}
	chartPending       = color.RGBA{140, 50, 180, 255}
	chartPendingStroke = color.RGBA{214, 95, 0, 255}
	chartCenter        = color.NRGBA{255, 189, 30, 38}
	chartBorder        = color.RGBA{202, 139, 0, 255}
	chartStrokeCenter  = color.NRGBA{55, 170, 205, 36}
	chartStrokeBorder  = color.RGBA{0, 135, 165, 255}
)

// RenderPNG calculates the structures and writes a PNG candlestick chart to w.
// With no dimensions, the image is sized for approximately 200 candles in a
// 1600-pixel view, between 1600×900 and 9600×5400. At the maximum size,
// large datasets may still appear pixelated when zoomed. Optional dimensions
// specify width and height in pixels; when only width is given, height is 900.
// Width must be at least 320 pixels, and height must leave at least 40 pixels
// for the plot after its margins.
// The horizontal axis shows candle dates when available, otherwise zero-based
// indexes. Consecutive candles sharing a pixel column are combined for display
// only. Unfinished stroke extensions and segments are shown as provisional
// dashed lines and are not included in the analysis result.
func RenderPNG(w io.Writer, candles []Candle, dimensions ...int) error {
	if w == nil {
		return fmt.Errorf("render PNG: nil writer")
	}
	if len(candles) == 0 {
		return fmt.Errorf("render PNG: no candles")
	}
	if len(dimensions) > 2 {
		return fmt.Errorf("render PNG: expected at most width and height")
	}
	width, height := chartWidth, chartHeight
	if len(dimensions) == 0 {
		width, height = automaticPNGSize(len(candles))
	} else {
		width = dimensions[0]
	}
	if len(dimensions) > 1 {
		height = dimensions[1]
	}
	scale := 1.0
	if len(dimensions) == 0 {
		scale = float64(width) / chartWidth
	}
	scaled := func(value int) int {
		return int(math.Round(float64(value) * scale))
	}
	if width < 320 || height < 1 || width > math.MaxInt32 || height > math.MaxInt32 ||
		width > int(^uint(0)>>1)/4/height {
		return fmt.Errorf("render PNG: invalid dimensions %dx%d", width, height)
	}
	result, err := Analyze(candles)
	if err != nil {
		return fmt.Errorf("render PNG: %w", err)
	}
	strengths := strokeStrengths(result.Strokes)
	segmentMoves := segmentStrengths(result.Segments)
	face, err := chartFont()
	if err != nil {
		return fmt.Errorf("render PNG: Chinese font: %w", err)
	}
	defer face.Close()
	markerFace, err := fontFace(divergenceFont)
	if err != nil {
		return fmt.Errorf("render PNG: divergence font: %w", err)
	}
	defer markerFace.Close()
	legend := legendRows(face, int(math.Round(float64(width)/scale)))
	plotLeft := scaled(plotLeft)
	plotTop := scaled(45 + legend[len(legend)-1].row*24)
	plotRight, plotBottom := width-scaled(30), height-scaled(55)
	segmentHeight := 0
	if len(strengths) > 0 {
		available := maxInt(0, plotBottom-plotTop-scaled(40))
		if len(segmentMoves) > 0 && available < scaled(200) {
			return fmt.Errorf("render PNG: height %d is too small for the strength panels", height)
		}
		strokeHeight := minInt(scaled(110), available)
		if len(segmentMoves) > 0 {
			segmentHeight = minInt(scaled(90), available-strokeHeight)
		}
		plotBottom -= strokeHeight + segmentHeight
	}
	if plotBottom-plotTop < 40 {
		return fmt.Errorf("render PNG: height %d is too small for width %d", height, width)
	}
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(img, img.Bounds(), image.NewUniform(chartWhite), image.Point{}, draw.Src)
	low, high := candles[0].Low, candles[0].High
	for _, c := range candles[1:] {
		low, high = math.Min(low, c.Low), math.Max(high, c.High)
	}
	x := func(index int) int {
		if len(candles) == 1 {
			return (plotLeft+plotRight)/2 + index*(plotRight-plotLeft)
		}
		return plotLeft + int(math.Round(float64(index)*float64(plotRight-plotLeft)/float64(len(candles)-1)))
	}
	y := func(price float64) int {
		if high == low {
			if price > high {
				return plotTop - 1000000
			}
			if price < low {
				return plotBottom + 1000000
			}
			return (plotTop + plotBottom) / 2
		}
		span, offset := high-low, high-price
		if math.IsInf(span, 0) || math.IsInf(offset, 0) {
			span, offset = high/2-low/2, high/2-price/2
		}
		ratio := math.Max(-1000000, math.Min(1000000, offset/span))
		return plotTop + int(math.Round(ratio*float64(plotBottom-plotTop)))
	}

	for i := 0; i <= 4; i++ {
		t := float64(i) / 4
		py := plotTop + (plotBottom-plotTop)*i/4
		clippedThickLine(img, plotLeft, py, plotRight, py, chartGrid, false, scaled(1))
		label := strconv.FormatFloat(high*(1-t)+low*t, 'g', 12, 64)
		scaledText(img, plotLeft-scaled(8+len(label)*7), py+scaled(4), label, chartText, scale)
	}
	dateLayout, axisTitle, hasDates := dateAxis(candles)
	lastIndex := -1
	for i := 0; i <= 4; i++ {
		index := int(math.Round(float64(len(candles)-1) * float64(i) / 4))
		if index == lastIndex {
			continue
		}
		lastIndex = index
		px := x(index)
		clippedThickLine(img, px, plotTop, px, plotBottom, chartGrid, false, scaled(1))
		label := strconv.Itoa(index)
		if !candles[index].Date.IsZero() {
			label = candles[index].Date.Format(dateLayout)
		} else if hasDates {
			label = "#" + label
		}
		labelWidth := scaled(len(label) * 7)
		labelX := maxInt(0, minInt(px-labelWidth/2, width-labelWidth))
		scaledText(img, labelX, plotBottom+scaled(20), label, chartText, scale)
	}
	if scale == 1 {
		drawLegend(img, face, legend)
		chineseText(img, face, plotRight-font.MeasureString(face, axisTitle).Ceil(), plotBottom+42, axisTitle, chartText)
	} else {
		legendImage := image.NewRGBA(image.Rect(0, 0, 700, 45+legend[len(legend)-1].row*24))
		drawLegend(legendImage, face, legend)
		xdraw.NearestNeighbor.Scale(img, image.Rect(0, 0, scaled(700), scaled(legendImage.Bounds().Dy())),
			legendImage, legendImage.Bounds(), draw.Over, nil)
		titleWidth := font.MeasureString(face, axisTitle).Ceil()
		titleImage := image.NewRGBA(image.Rect(0, 0, titleWidth, 24))
		chineseText(titleImage, face, 0, 18, axisTitle, chartText)
		xdraw.NearestNeighbor.Scale(img,
			image.Rect(plotRight-scaled(titleWidth), plotBottom+scaled(24), plotRight, plotBottom+scaled(48)),
			titleImage, titleImage.Bounds(), draw.Over, nil)
	}

	plot := img.SubImage(image.Rect(plotLeft, plotTop, plotRight+1, plotBottom+1)).(*image.RGBA)
	centerRect := func(start, end Point, low, high float64) image.Rectangle {
		return image.Rect(x(start.Index), y(high), x(end.Index)+1, y(low)+1)
	}
	for _, c := range result.Centers {
		end, low, high := centerDisplayBounds(result.Segments[c.StartSegment:c.EndSegment+1], c.Low, c.High,
			func(s Segment) (Point, Point) { return s.Start, s.End })
		drawCenter(plot, centerRect(c.Start, end, low, high), chartCenter, chartBorder, scaled(1))
	}
	for _, c := range result.StrokeCenters {
		end, low, high := centerDisplayBounds(result.Strokes[c.StartStroke:c.EndStroke+1], c.Low, c.High,
			func(s Stroke) (Point, Point) { return s.Start, s.End })
		drawCenter(plot, centerRect(c.Start, end, low, high), chartStrokeCenter, chartStrokeBorder, scaled(1))
	}

	bodyWidth := 7
	if len(candles) > 1 {
		bodyWidth = int(float64(plotRight-plotLeft) / float64(len(candles)-1) * 2 / 3)
		bodyWidth = maxInt(1, minInt(bodyWidth, 7))
	}
	for i := 0; i < len(candles); {
		px, c := x(i), candles[i]
		j := i + 1
		for j < len(candles) && x(j) == px {
			c.High = math.Max(c.High, candles[j].High)
			c.Low = math.Min(c.Low, candles[j].Low)
			c.Close = candles[j].Close
			j++
		}
		col := chartFlat
		if c.Close > c.Open {
			col = chartUp
		} else if c.Close < c.Open {
			col = chartDown
		}
		line(plot, px, y(c.High), px, y(c.Low), col)
		top, bottom := y(math.Max(c.Open, c.Close)), y(math.Min(c.Open, c.Close))
		rect := image.Rect(px-bodyWidth/2, top, px-bodyWidth/2+bodyWidth, bottom+1)
		draw.Draw(plot, rect, image.NewUniform(col), image.Point{}, draw.Src)
		i = j
	}
	for _, s := range result.Strokes {
		clippedThickLine(plot, x(s.Start.Index), y(s.Start.Price), x(s.End.Index), y(s.End.Price), chartStroke, false, scaled(1))
	}
	if start, end, ok := pendingStroke(candles, result.Strokes); ok {
		clippedThickLine(plot, x(start.Index), y(start.Price), x(end.Index), y(end.Price), chartPendingStroke, true, scaled(1))
	}
	strengthTop := plotBottom + scaled(50)
	if segmentHeight > scaled(8) {
		scaledChineseText(img, face, plotLeft-scaled(8), strengthTop+segmentHeight/2, "线段", chartMuted, scale)
		drawStrokeStrengthBars(img, markerFace, segmentMoves, divergenceEndIndices(segmentMoves), x, scale, width, plotLeft, plotRight,
			strengthTop, strengthTop+segmentHeight-scaled(8))
	}
	if len(strengths) > 0 && strengthTop+segmentHeight < height-scaled(4) {
		scaledChineseText(img, face, plotLeft-scaled(8), (strengthTop+segmentHeight+height-scaled(4))/2, "笔", chartMuted, scale)
		drawStrokeStrengthBars(img, markerFace, strengths, divergenceEndIndices(strengths), x, scale, width, plotLeft, plotRight,
			strengthTop+segmentHeight, height-scaled(4))
	}
	for _, s := range result.Segments {
		x0, y0, x1, y1 := x(s.Start.Index), y(s.Start.Price), x(s.End.Index), y(s.End.Price)
		clippedThickLine(plot, x0, y0, x1, y1, chartLine, false, scaled(1))
		clippedThickLine(plot, x0, y0+scaled(1), x1, y1+scaled(1), chartLine, false, scaled(1))
	}
	for _, pending := range pendingSegments(result.Strokes, result.Segments) {
		x0, y0, x1, y1 := x(pending.Start.Index), y(pending.Start.Price), x(pending.End.Index), y(pending.End.Price)
		clippedThickLine(plot, x0, y0, x1, y1, chartPending, true, scaled(1))
		clippedThickLine(plot, x0, y0+scaled(1), x1, y1+scaled(1), chartPending, true, scaled(1))
	}
	if err := png.Encode(w, img); err != nil {
		return fmt.Errorf("render PNG: encode PNG: %w", err)
	}
	return nil
}

func automaticPNGSize(count int) (width, height int) {
	const maxWidth = 9600
	if count <= 200 {
		return chartWidth, chartHeight
	}
	required := math.Ceil(float64(chartWidth)*float64(count-1)/199) + 2
	width = maxInt(chartWidth, int(math.Min(maxWidth, required)))
	height = (width*chartHeight + chartWidth - 1) / chartWidth
	return width, height
}

type legendItem struct {
	offset int
	label  string
	color  color.Color
	kind   string
	row    int
}

func legendRows(face font.Face, width int) []legendItem {
	items := []legendItem{
		{label: "上涨", color: chartUp, kind: "box"},
		{label: "下跌", color: chartDown, kind: "box"},
		{label: "笔", color: chartStroke, kind: "line"},
		{label: "线段", color: chartLine, kind: "line"},
		{label: "线段中枢", color: chartBorder, kind: "box"},
		{label: "笔中枢", color: chartStrokeBorder, kind: "box"},
		{label: "未确认笔", color: chartPendingStroke, kind: "dashed"},
		{label: "未确认线段", color: chartPending, kind: "dashed"},
	}
	row, offset := 0, 0
	available := width - plotLeft - 10
	for i := range items {
		item := &items[i]
		itemWidth := 20 + font.MeasureString(face, item.label).Ceil()
		if offset > 0 && offset+itemWidth > available {
			row++
			offset = 0
		}
		item.offset = offset
		item.row = row
		offset += itemWidth + 8
	}
	return items
}

func drawLegend(img *image.RGBA, face font.Face, items []legendItem) {
	for _, item := range items {
		x, y := plotLeft+item.offset, item.row*24
		switch item.kind {
		case "box":
			draw.Draw(img, image.Rect(x, y+14, x+9, y+23), image.NewUniform(item.color), image.Point{}, draw.Src)
		case "line":
			line(img, x, y+19, x+14, y+19, item.color)
		case "dashed":
			dashedLine(img, x, y+19, x+14, y+19, item.color)
		}
		chineseText(img, face, x+20, y+25, item.label, chartMuted)
	}
}

func centerDisplayEnd(start, end Point, low, high float64) Point {
	if end.Price < low || end.Price > high {
		return start
	}
	return end
}

func centerDisplayBounds[T any](items []T, low, high float64, points func(T) (Point, Point)) (Point, float64, float64) {
	lastStart, lastEnd := points(items[len(items)-1])
	end := centerDisplayEnd(lastStart, lastEnd, low, high)
	displayHigh := math.Inf(-1)
	for _, item := range items[:3] {
		_, point := points(item)
		if point.Index > end.Index {
			break
		}
		displayHigh = math.Max(displayHigh, point.Price)
	}
	return end, low, displayHigh
}

func drawCenter(img *image.RGBA, rect image.Rectangle, fill, border color.Color, thickness int) {
	draw.Draw(img, rect, image.NewUniform(fill), image.Point{}, draw.Over)
	left, right, top, bottom := rect.Min.X, rect.Max.X-1, rect.Min.Y, rect.Max.Y-1
	clippedThickLine(img, left, top, right, top, border, false, thickness)
	clippedThickLine(img, left, bottom, right, bottom, border, false, thickness)
	clippedThickLine(img, left, top, left, bottom, border, false, thickness)
	clippedThickLine(img, right, top, right, bottom, border, false, thickness)
}

func clippedLine(img *image.RGBA, x0, y0, x1, y1 int, col color.Color, dashed bool) {
	clippedLineScaled(img, x0, y0, x1, y1, col, dashed, 1)
}

func clippedThickLine(img *image.RGBA, x0, y0, x1, y1 int, col color.Color, dashed bool, thickness int) {
	horizontal := math.Abs(float64(x1)-float64(x0)) >= math.Abs(float64(y1)-float64(y0))
	for offset := 0; offset < thickness; offset++ {
		if horizontal {
			clippedLineScaled(img, x0, y0+offset, x1, y1+offset, col, dashed, thickness)
		} else {
			clippedLineScaled(img, x0+offset, y0, x1+offset, y1, col, dashed, thickness)
		}
	}
}

func clippedLineScaled(img *image.RGBA, x0, y0, x1, y1 int, col color.Color, dashed bool, dashScale int) {
	bounds := img.Bounds()
	dx, dy := float64(x1)-float64(x0), float64(y1)-float64(y0)
	start, end := 0.0, 1.0
	for _, edge := range [][2]float64{
		{-dx, float64(x0 - bounds.Min.X)}, {dx, float64(bounds.Max.X - 1 - x0)},
		{-dy, float64(y0 - bounds.Min.Y)}, {dy, float64(bounds.Max.Y - 1 - y0)},
	} {
		if edge[0] == 0 {
			if edge[1] < 0 {
				return
			}
			continue
		}
		t := edge[1] / edge[0]
		if edge[0] < 0 {
			start = math.Max(start, t)
		} else {
			end = math.Min(end, t)
		}
		if start > end {
			return
		}
	}
	paintLineScaled(img,
		int(math.Round(float64(x0)+start*dx)), int(math.Round(float64(y0)+start*dy)),
		int(math.Round(float64(x0)+end*dx)), int(math.Round(float64(y0)+end*dy)), col, dashed, dashScale)
}

func dateAxis(candles []Candle) (layout, title string, hasDates bool) {
	var hasMissing, hasTime, hasSeconds, hasNanos bool
	for _, c := range candles {
		if c.Date.IsZero() {
			hasMissing = true
			continue
		}
		hasDates = true
		hour, minute, second := c.Date.Clock()
		if hour != 0 || minute != 0 || second != 0 || c.Date.Nanosecond() != 0 {
			hasTime = true
		}
		if second != 0 || c.Date.Nanosecond() != 0 {
			hasSeconds = true
		}
		if c.Date.Nanosecond() != 0 {
			hasNanos = true
		}
	}
	if !hasDates {
		return "", "序号", false
	}
	layout, title = "2006-01-02", "日期"
	if hasTime {
		layout += " 15:04"
	}
	if hasSeconds {
		layout += ":05"
	}
	if hasNanos {
		layout += ".999999999"
	}
	if hasMissing {
		title = "日期/序号"
	}
	return layout, title, true
}

func pendingSegments(strokes []Stroke, segments []Segment) []Segment {
	_, splits := segmentState(strokes)
	tail := segments
	if len(splits) > 0 {
		tail = splits
	}
	if start, end, ok := pendingSegment(strokes, tail); ok {
		splits = append(splits, Segment{Start: start, End: end})
	}
	return splits
}

func pendingStroke(candles []Candle, strokes []Stroke) (Point, Point, bool) {
	if len(strokes) == 0 {
		return Point{}, Point{}, false
	}
	last := strokes[len(strokes)-1]
	pivot := last.End
	if pivot.Index < 0 || pivot.Index >= len(candles)-1 {
		return Point{}, Point{}, false
	}
	low := Point{Index: pivot.Index, Price: pivot.Price}
	high := low
	for i := pivot.Index + 1; i < len(candles); i++ {
		if candles[i].Low < low.Price {
			low = Point{Index: i, Price: candles[i].Low}
		}
		if candles[i].High > high.Price {
			high = Point{Index: i, Price: candles[i].High}
		}
	}
	if last.Direction == Down {
		if low.Price < pivot.Price {
			return pivot, low, true
		}
		if high.Price > pivot.Price {
			return pivot, high, true
		}
	} else {
		if high.Price > pivot.Price {
			return pivot, high, true
		}
		if low.Price < pivot.Price {
			return pivot, low, true
		}
	}
	return Point{}, Point{}, false
}

// pendingSegment gives the current directional extreme of the unconfirmed tail.
func pendingSegment(strokes []Stroke, segments []Segment) (Point, Point, bool) {
	start := 0
	if len(segments) > 0 {
		start = segments[len(segments)-1].EndStroke + 1
	} else {
		for start+2 < len(strokes) && !overlapsFirstThree(strokes, start) {
			start++
		}
	}
	if !overlapsFirstThree(strokes, start) {
		return Point{}, Point{}, false
	}
	direction := strokes[start].Direction
	end := start
	for i := start + 2; i < len(strokes); i += 2 {
		if (direction == Up && strokes[i].End.Price > strokes[end].End.Price) ||
			(direction == Down && strokes[i].End.Price < strokes[end].End.Price) {
			end = i
		}
	}
	if end < start+2 {
		return Point{}, Point{}, false
	}
	for i := start; i < len(strokes); i++ {
		low, high := bounds(strokes[i])
		if (direction == Up && low < strokes[start].Start.Price) ||
			(direction == Down && high > strokes[start].Start.Price) {
			return Point{}, Point{}, false
		}
	}
	return strokes[start].Start, strokes[end].End, true
}

func text(img *image.RGBA, x, y int, s string, col color.Color) {
	d := font.Drawer{Dst: img, Src: image.NewUniform(col), Face: basicfont.Face7x13, Dot: fixed.P(x, y)}
	d.DrawString(s)
}

func scaledText(img *image.RGBA, x, y int, s string, col color.Color, scale float64) {
	if scale == 1 {
		text(img, x, y, s, col)
		return
	}
	src := image.NewRGBA(image.Rect(0, 0, len(s)*7, 13))
	text(src, 0, 11, s, col)
	width := int(math.Round(float64(src.Bounds().Dx()) * scale))
	ascent := int(math.Round(11 * scale))
	height := int(math.Round(13 * scale))
	xdraw.NearestNeighbor.Scale(img, image.Rect(x, y-ascent, x+width, y-ascent+height), src, src.Bounds(), draw.Over, nil)
}

func chartFont() (font.Face, error) {
	return fontFace(chineseFont)
}

func fontFace(data []byte) (font.Face, error) {
	parsed, err := opentype.Parse(data)
	if err != nil {
		return nil, err
	}
	return opentype.NewFace(parsed, &opentype.FaceOptions{Size: 16, DPI: 72, Hinting: font.HintingFull})
}

func chineseText(img *image.RGBA, face font.Face, x, y int, s string, col color.Color) {
	d := font.Drawer{Dst: img, Src: image.NewUniform(col), Face: face, Dot: fixed.P(x, y)}
	d.DrawString(s)
}

func scaledChineseText(img *image.RGBA, face font.Face, right, centerY int, s string, col color.Color, scale float64) {
	width := font.MeasureString(face, s).Ceil()
	src := image.NewRGBA(image.Rect(0, 0, width, 24))
	chineseText(src, face, 0, 18, s, col)
	scaledWidth := int(math.Round(float64(width) * scale))
	scaledHeight := int(math.Round(24 * scale))
	xdraw.NearestNeighbor.Scale(img,
		image.Rect(right-scaledWidth, centerY-scaledHeight/2, right, centerY-scaledHeight/2+scaledHeight),
		src, src.Bounds(), draw.Over, nil)
}

func line(img *image.RGBA, x0, y0, x1, y1 int, col color.Color) {
	paintLine(img, x0, y0, x1, y1, col, false)
}

func dashedLine(img *image.RGBA, x0, y0, x1, y1 int, col color.Color) {
	paintLine(img, x0, y0, x1, y1, col, true)
}

func paintLine(img *image.RGBA, x0, y0, x1, y1 int, col color.Color, dashed bool) {
	paintLineScaled(img, x0, y0, x1, y1, col, dashed, 1)
}

func paintLineScaled(img *image.RGBA, x0, y0, x1, y1 int, col color.Color, dashed bool, dashScale int) {
	dx, dy := absInt(x1-x0), -absInt(y1-y0)
	sx, sy := -1, -1
	if x0 < x1 {
		sx = 1
	}
	if y0 < y1 {
		sy = 1
	}
	err := dx + dy
	step := 0
	for {
		if !dashed || step%(12*dashScale) < 7*dashScale {
			img.Set(x0, y0, col)
		}
		if x0 == x1 && y0 == y1 {
			break
		}
		step++
		e := 2 * err
		if e >= dy {
			err += dy
			x0 += sx
		}
		if e <= dx {
			err += dx
			y0 += sy
		}
	}
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func drawStrokeStrengthBars(img *image.RGBA, face font.Face, strengths []StrokeStrength, divergedByEndIndex map[int]bool, x func(index int) int, scale float64, width, plotLeft, plotRight, barTop, barBottom int) {
	if len(strengths) == 0 {
		return
	}
	if barTop >= barBottom {
		return
	}
	type bucket struct {
		magnitude float64
		direction Direction
		label     string
		diverged  bool
	}
	bars := map[int]bucket{}
	maxMagnitude := 0.0
	for _, strength := range strengths {
		xPos := minInt(plotRight, maxInt(plotLeft, x(strength.End.Index)))
		label := strconv.FormatFloat(strength.Magnitude, 'g', 4, 64)
		diverged := divergedByEndIndex[strength.End.Index]
		existing, ok := bars[xPos]
		if !ok || strength.Magnitude > existing.magnitude {
			bars[xPos] = bucket{magnitude: strength.Magnitude, direction: strength.Direction, label: label, diverged: diverged}
		}
		maxMagnitude = math.Max(maxMagnitude, strength.Magnitude)
	}
	if maxMagnitude == 0 || len(bars) == 0 {
		return
	}
	clippedThickLine(img, plotLeft, barBottom, plotRight, barBottom, chartGrid, false, maxInt(1, int(math.Round(scale))))
	barWidth := maxInt(2, minInt(12, int(math.Round(float64(plotRight-plotLeft)/float64(maxInt(1, len(bars)*3))))))
	for xPos, bar := range bars {
		left := maxInt(0, xPos-barWidth/2)
		right := minInt(width, left+barWidth)
		if right <= left {
			continue
		}
		ratio := 0.0
		if maxMagnitude > 0 {
			ratio = bar.magnitude / maxMagnitude
		}
		availableHeight := maxInt(1, barBottom-barTop-int(math.Round(46*scale)))
		barHeight := int(math.Round((0.3 + 0.7*math.Sqrt(ratio)) * float64(availableHeight)))
		barHeight = maxInt(1, barHeight)
		top := barBottom - barHeight
		col := chartFlat
		if bar.direction == Up {
			col = chartUp
		} else if bar.direction == Down {
			col = chartDown
		}
		draw.Draw(img, image.Rect(left, top, right, barBottom), image.NewUniform(col), image.Point{}, draw.Src)
		clippedThickLine(img, left, top, right-1, top, chartWhite, false, maxInt(1, int(math.Round(scale))))
		labelWidth := int(math.Round(float64(len(bar.label)*7) * scale))
		labelX := minInt(width-labelWidth, maxInt(0, xPos-labelWidth/2))
		if bar.diverged {
			markerWidth := font.MeasureString(face, "背驰").Ceil() + 12
			labelX = minInt(width-labelWidth, xPos+int(math.Round((float64(markerWidth)/2+5)*scale)))
		}
		labelY := maxInt(barTop+int(math.Round(10*scale)), top-int(math.Round(2*scale)))
		scaledText(img, labelX, labelY, bar.label, chartText, scale)
		if bar.diverged {
			markerWidth := font.MeasureString(face, "背驰").Ceil() + 12
			const markerHeight, radius = 24, 6
			marker := image.NewRGBA(image.Rect(0, 0, markerWidth, markerHeight))
			shape := vector.NewRasterizer(markerWidth, markerHeight)
			w, h := float32(markerWidth), float32(markerHeight)
			shape.MoveTo(radius, 0)
			shape.LineTo(w-radius, 0)
			shape.QuadTo(w, 0, w, radius)
			shape.LineTo(w, h-radius)
			shape.QuadTo(w, h, w-radius, h)
			shape.LineTo(radius, h)
			shape.QuadTo(0, h, 0, h-radius)
			shape.LineTo(0, radius)
			shape.QuadTo(0, 0, radius, 0)
			shape.ClosePath()
			shape.Draw(marker, marker.Bounds(), image.NewUniform(chartPending), image.Point{})
			chineseText(marker, face, 6, 18, "背驰", chartWhite)
			scaledMarkerWidth := int(math.Round(float64(markerWidth) * scale))
			markerX := minInt(width-scaledMarkerWidth, maxInt(0, xPos-scaledMarkerWidth/2))
			markerBottom := top - int(math.Round(7*scale))
			xdraw.NearestNeighbor.Scale(img,
				image.Rect(markerX, markerBottom-int(math.Round(markerHeight*scale)), markerX+scaledMarkerWidth, markerBottom),
				marker, marker.Bounds(), draw.Over, nil)
			arrowTip := top + int(math.Round(scale))
			arrowBase := markerBottom - 1
			for y := arrowBase; y <= arrowTip; y++ {
				halfWidth := int(math.Round(4 * scale * float64(arrowTip-y) / float64(arrowTip-arrowBase)))
				clippedLine(img, xPos-halfWidth, y, xPos+halfWidth, y, chartPending, false)
			}
		}
	}
}
