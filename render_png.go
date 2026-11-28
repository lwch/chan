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
)

//go:embed fonts/NotoSansSC-subset.ttf
var chineseFont []byte

const (
	chartWidth  = 1600
	chartHeight = 900
	plotLeft    = 90
	plotRight   = chartWidth - 30
	plotTop     = 45
	plotBottom  = chartHeight - 55
)

var (
	chartWhite        = color.RGBA{255, 255, 255, 255}
	chartGrid         = color.RGBA{233, 237, 243, 255}
	chartText         = color.RGBA{45, 50, 58, 255}
	chartMuted        = color.RGBA{101, 112, 124, 255}
	chartUp           = color.RGBA{205, 43, 43, 255}
	chartDown         = color.RGBA{0, 139, 88, 255}
	chartFlat         = color.RGBA{100, 105, 110, 255}
	chartLine         = color.RGBA{35, 91, 210, 255}
	chartStroke       = color.RGBA{97, 125, 147, 255}
	chartPending      = color.RGBA{140, 50, 180, 255}
	chartCenter       = color.NRGBA{255, 189, 30, 38}
	chartBorder       = color.RGBA{202, 139, 0, 255}
	chartStrokeCenter = color.NRGBA{55, 170, 205, 36}
	chartStrokeBorder = color.RGBA{0, 135, 165, 255}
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
// only. An unfinished segment is shown as a provisional dashed line and is
// not included in Result.Segments. The chart shows strokes and all input candles.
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
	face, err := chartFont()
	if err != nil {
		return fmt.Errorf("render PNG: Chinese font: %w", err)
	}
	defer face.Close()
	legend := legendRows(face, int(math.Round(float64(width)/scale)))
	plotLeft := scaled(plotLeft)
	plotTop := scaled(45 + legend[len(legend)-1].row*24)
	plotRight, plotBottom := width-scaled(30), height-scaled(55)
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
		drawCenter(plot, centerRect(c.Start, c.End, c.Low, c.High), chartCenter, chartBorder, scaled(1))
	}
	for _, c := range result.StrokeCenters {
		drawCenter(plot, centerRect(c.Start, c.End, c.Low, c.High), chartStrokeCenter, chartStrokeBorder, scaled(1))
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
	for _, s := range result.Segments {
		x0, y0, x1, y1 := x(s.Start.Index), y(s.Start.Price), x(s.End.Index), y(s.End.Price)
		clippedThickLine(plot, x0, y0, x1, y1, chartLine, false, scaled(1))
		clippedThickLine(plot, x0, y0+scaled(1), x1, y1+scaled(1), chartLine, false, scaled(1))
	}
	if start, end, ok := pendingSegment(result.Strokes, result.Segments); ok {
		x0, y0, x1, y1 := x(start.Index), y(start.Price), x(end.Index), y(end.Price)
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
		{offset: 0, label: "上涨", color: chartUp, kind: "box"},
		{offset: 70, label: "下跌", color: chartDown, kind: "box"},
		{offset: 140, label: "笔", color: chartStroke, kind: "line"},
		{offset: 205, label: "线段", color: chartLine, kind: "line"},
		{offset: 280, label: "线段中枢", color: chartBorder, kind: "box"},
		{offset: 395, label: "笔中枢", color: chartStrokeBorder, kind: "box"},
		{offset: 500, label: "未确认线段", color: chartPending, kind: "dashed"},
	}
	row, rowOffset := 0, 0
	for i := range items {
		item := &items[i]
		if plotLeft+item.offset-rowOffset+20+font.MeasureString(face, item.label).Ceil() > width-10 {
			row++
			rowOffset = item.offset
		}
		item.offset -= rowOffset
		item.row = row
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
	parsed, err := opentype.Parse(chineseFont)
	if err != nil {
		return nil, err
	}
	return opentype.NewFace(parsed, &opentype.FaceOptions{Size: 16, DPI: 72, Hinting: font.HintingFull})
}

func chineseText(img *image.RGBA, face font.Face, x, y int, s string, col color.Color) {
	d := font.Drawer{Dst: img, Src: image.NewUniform(col), Face: face, Dot: fixed.P(x, y)}
	d.DrawString(s)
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
