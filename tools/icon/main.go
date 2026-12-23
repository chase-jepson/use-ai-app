// Command icon regenerates build/appicon.png: a dark rounded square with a
// coral usage-gauge arc. Run from the repo root: go run ./tools/icon
package main

import (
	"image/color"
	"log"
	"math"

	"github.com/fogleman/gg"
)

const (
	size   = 1024
	margin = 100 // transparent padding, macOS icon-grid style
)

func main() {
	dc := gg.NewContext(size, size)

	// Rounded-square background.
	bgSize := float64(size - 2*margin)
	dc.DrawRoundedRectangle(margin, margin, bgSize, bgSize, bgSize*0.22)
	grad := gg.NewLinearGradient(margin, margin, margin+bgSize, margin+bgSize)
	grad.AddColorStop(0, color.RGBA{R: 0x23, G: 0x23, B: 0x29, A: 0xff})
	grad.AddColorStop(1, color.RGBA{R: 0x13, G: 0x13, B: 0x18, A: 0xff})
	dc.SetFillStyle(grad)
	dc.Fill()

	center := float64(size) / 2
	radius := bgSize * 0.30
	stroke := bgSize * 0.085

	// Track ring.
	dc.SetLineWidth(stroke)
	dc.SetLineCapRound()
	dc.SetHexColor("#33333b")
	dc.DrawArc(center, center, radius, 0, 2*math.Pi)
	dc.Stroke()

	// Usage arc: ~70% sweep starting at 12 o'clock, in coral.
	start := -math.Pi / 2
	dc.SetHexColor("#d97757")
	dc.DrawArc(center, center, radius, start, start+2*math.Pi*0.70)
	dc.Stroke()

	// Center dot.
	dc.SetHexColor("#e8e6e3")
	dc.DrawCircle(center, center, stroke*0.55)
	dc.Fill()

	if err := dc.SavePNG("build/appicon.png"); err != nil {
		log.Fatal(err)
	}
}
