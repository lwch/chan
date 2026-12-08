package chanlun

import (
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"sync"
)

//go:embed templates/chart.html
var chartHTML string

var parsedChartTemplate = sync.OnceValues(func() (*template.Template, error) {
	return template.New("chart").Parse(chartHTML)
})

var chartFontCSS = sync.OnceValue(func() template.CSS {
	return template.CSS(`@font-face{font-family:ChartChinese;src:url(data:font/ttf;base64,` + base64.StdEncoding.EncodeToString(chineseFont) + `) format("truetype");}` +
		`@font-face{font-family:ChartDivergence;src:url(data:font/ttf;base64,` + base64.StdEncoding.EncodeToString(divergenceFont) + `) format("truetype");}`)
})

type htmlCandle struct {
	Date                   string `json:"date"`
	Open, High, Low, Close float64
}

type htmlPendingMovement struct {
	StrokeStrength
	Previous  *StrokeStrength
	Divergent bool
}

type htmlCenter struct {
	Center
	DisplayEnd              int
	DisplayLow, DisplayHigh float64
}

type htmlStrokeCenter struct {
	StrokeCenter
	DisplayEnd              int
	DisplayLow, DisplayHigh float64
}

type htmlChart struct {
	Candles            []htmlCandle          `json:"candles"`
	Strokes            []Stroke              `json:"strokes"`
	StrokeMoves        []StrokeStrength      `json:"strokeStrengths"`
	Divergences        []StrokeDivergence    `json:"strokeDivergences"`
	Segments           []Segment             `json:"segments"`
	SegmentMoves       []StrokeStrength      `json:"segmentStrengths"`
	SegmentDivergences []SegmentDivergence   `json:"segmentDivergences"`
	Centers            []htmlCenter          `json:"centers"`
	StrokeCenters      []htmlStrokeCenter    `json:"strokeCenters"`
	Pending            []htmlPendingMovement `json:"pending"`
	PendingStroke      *htmlPendingMovement  `json:"pendingStroke,omitempty"`
}

type htmlPageChart struct {
	Data  template.JS
	Title string
}

// HTMLPage renders multiple charts with their shared styles, scripts, and fonts included once.
type HTMLPage struct {
	charts []htmlPageChart
}

// NewHTMLPage creates an empty page for one or more interactive charts.
func NewHTMLPage() *HTMLPage {
	return &HTMLPage{}
}

// AddChart analyzes candles and adds their data to the page.
func (p *HTMLPage) AddChart(candles []Candle, title string) error {
	if p == nil {
		return fmt.Errorf("add HTML chart: nil page")
	}
	chart, err := buildHTMLPageChart(candles, title)
	if err != nil {
		return err
	}
	p.charts = append(p.charts, chart)
	return nil
}

// RenderHTML writes an embeddable fragment containing all charts and shared assets once.
func (p *HTMLPage) RenderHTML(w io.Writer) error {
	if p == nil {
		return fmt.Errorf("render HTML page: nil page")
	}
	return renderHTMLCharts(w, p.charts, "render HTML page")
}

func renderHTMLCharts(w io.Writer, charts []htmlPageChart, operation string) error {
	if w == nil {
		return fmt.Errorf("%s: nil writer", operation)
	}
	if len(charts) == 0 {
		return fmt.Errorf("%s: no charts", operation)
	}
	tmpl, err := parsedChartTemplate()
	if err != nil {
		return fmt.Errorf("%s: parse template: %w", operation, err)
	}
	page := struct {
		Charts  []htmlPageChart
		FontCSS template.CSS
	}{
		Charts:  charts,
		FontCSS: chartFontCSS(),
	}
	if err := tmpl.Execute(w, page); err != nil {
		return fmt.Errorf("%s: write: %w", operation, err)
	}
	return nil
}

// RenderHTML writes a self-contained, embeddable interactive chart fragment to w.
// The chart supports zooming, panning, and inspecting candles, strokes, and segments.
// An empty title omits the heading.
func RenderHTML(w io.Writer, candles []Candle, title string) error {
	if w == nil {
		return fmt.Errorf("render HTML: nil writer")
	}
	chart, err := buildHTMLPageChart(candles, title)
	if err != nil {
		return err
	}
	return renderHTMLCharts(w, []htmlPageChart{chart}, "render HTML")
}

func buildHTMLPageChart(candles []Candle, title string) (htmlPageChart, error) {
	if len(candles) == 0 {
		return htmlPageChart{}, fmt.Errorf("render HTML: no candles")
	}
	result, err := Analyze(candles)
	if err != nil {
		return htmlPageChart{}, fmt.Errorf("render HTML: %w", err)
	}
	strengths := strokeStrengths(result.Strokes)
	segmentMoves := segmentStrengths(result.Segments)
	layout, _, _ := dateAxis(candles)
	data := htmlChart{
		Candles:            make([]htmlCandle, len(candles)),
		Strokes:            result.Strokes,
		StrokeMoves:        strengths,
		Divergences:        strokeDivergences(strengths),
		Segments:           result.Segments,
		SegmentMoves:       segmentMoves,
		SegmentDivergences: segmentDivergences(segmentMoves),
	}
	for _, center := range result.Centers {
		end, low, high := centerDisplayBounds(result.Segments[center.StartSegment:center.EndSegment+1], center.Low, center.High,
			func(s Segment) (Point, Point) { return s.Start, s.End })
		data.Centers = append(data.Centers, htmlCenter{center, end.Index, low, high})
	}
	for _, center := range result.StrokeCenters {
		end, low, high := centerDisplayBounds(result.Strokes[center.StartStroke:center.EndStroke+1], center.Low, center.High,
			func(s Stroke) (Point, Point) { return s.Start, s.End })
		data.StrokeCenters = append(data.StrokeCenters, htmlStrokeCenter{center, end.Index, low, high})
	}
	for i, candle := range candles {
		if !candle.Date.IsZero() {
			data.Candles[i].Date = candle.Date.Format(layout)
		}
		data.Candles[i].Open = candle.Open
		data.Candles[i].High = candle.High
		data.Candles[i].Low = candle.Low
		data.Candles[i].Close = candle.Close
	}
	for _, pending := range pendingSegments(result.Strokes, result.Segments) {
		data.Pending = append(data.Pending, pendingHTMLMovement(pending.Start, pending.End, segmentMoves))
	}
	if start, end, ok := pendingStroke(candles, result.Strokes); ok {
		movement := pendingHTMLMovement(start, end, strengths)
		data.PendingStroke = &movement
	}

	encoded, err := json.Marshal(data)
	if err != nil {
		return htmlPageChart{}, fmt.Errorf("render HTML: encode data: %w", err)
	}
	// json.Marshal escapes HTML-sensitive characters before embedding in script.
	return htmlPageChart{Data: template.JS(encoded), Title: title}, nil
}

func pendingHTMLMovement(start, end Point, confirmed []StrokeStrength) htmlPendingMovement {
	var direction Direction
	if end.Price > start.Price {
		direction = Up
	} else if end.Price < start.Price {
		direction = Down
	}
	movement := htmlPendingMovement{StrokeStrength: movementStrength(direction, start, end)}
	for i := len(confirmed) - 1; i >= 0; i-- {
		if direction != 0 && confirmed[i].End.Index <= start.Index && confirmed[i].Direction == direction {
			previous := confirmed[i]
			movement.Previous = &previous
			movement.Divergent = isDivergent(movement.StrokeStrength, previous)
			break
		}
	}
	return movement
}
