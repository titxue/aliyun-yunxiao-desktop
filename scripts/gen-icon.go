//go:build ignore

package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
)

type pt struct{ x, y float64 }

func pointInPoly(x, y float64, poly []pt) bool {
	inside := false
	j := len(poly) - 1
	for i := 0; i < len(poly); i++ {
		xi, yi := poly[i].x, poly[i].y
		xj, yj := poly[j].x, poly[j].y
		if ((yi > y) != (yj > y)) && (x < (xj-xi)*(y-yi)/(yj-yi+1e-12)+xi) {
			inside = !inside
		}
		j = i
	}
	return inside
}

func inRoundedRect(x, y, size, r float64) bool {
	if x < 0 || y < 0 || x > size || y > size {
		return false
	}
	cx := math.Max(r, math.Min(x, size-r))
	cy := math.Max(r, math.Min(y, size-r))
	dx, dy := x-cx, y-cy
	return dx*dx+dy*dy <= r*r
}

func lerp(a, b, t float64) float64 {
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	return a + (b-a)*t
}

func blend(dst, src color.NRGBA) color.NRGBA {
	sa := float64(src.A) / 255.0
	da := float64(dst.A) / 255.0
	outA := sa + da*(1-sa)
	if outA <= 1e-6 {
		return color.NRGBA{}
	}
	r := (float64(src.R)*sa + float64(dst.R)*da*(1-sa)) / outA
	g := (float64(src.G)*sa + float64(dst.G)*da*(1-sa)) / outA
	b := (float64(src.B)*sa + float64(dst.B)*da*(1-sa)) / outA
	return color.NRGBA{
		R: uint8(math.Round(r)),
		G: uint8(math.Round(g)),
		B: uint8(math.Round(b)),
		A: uint8(math.Round(outA * 255)),
	}
}

func renderIcon(size int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))

	// Exact official Yunxiao logo.svg coordinates (viewBox 0..240, translated by +24,+24)
	backRibbon := []pt{
		{192, 191.774}, {124.379, 101.873}, {173.376, 34.786},
		{139.455, 8.584}, {70.06, 102.324}, {130.808, 182.964},
		{135.5, 188.2}, {141.5, 191.2}, {148.545, 191.774},
	}
	frontRibbon := []pt{
		{124.379, 101.873}, {61.413, 18.296}, {56.8, 12.9},
		{50.5, 9.9}, {43.677, 9.487}, {0, 9.487},
		{69.838, 102.325}, {3.77, 192}, {46.782, 192},
		{54.0, 191.4}, {60.3, 188.4}, {64.518, 182.965},
	}

	const ss = 4 // 4x4 supersampling for crisp anti-aliased edges
	pad := float64(size) * 0.04
	innerSize := float64(size) - 2*pad
	radius := innerSize * 0.23

	for py := 0; py < size; py++ {
		for px := 0; px < size; px++ {
			var rSum, gSum, bSum, aSum float64
			for sy := 0; sy < ss; sy++ {
				for sx := 0; sx < ss; sx++ {
					fx := float64(px) + (float64(sx)+0.5)/float64(ss)
					fy := float64(py) + (float64(sy)+0.5)/float64(ss)

					bx := fx - pad
					by := fy - pad
					if !inRoundedRect(bx, by, innerSize, radius) {
						continue
					}

					// Sleek dark squircle background with subtle top-left blue sheen (Powertools + Yunxiao)
					ty := by / innerSize
					tx := bx / innerSize
					bgR := lerp(26, 15, ty)
					bgG := lerp(36, 18, ty)
					bgB := lerp(58, 28, ty)
					// Subtle top-right glow
					distGlow := math.Hypot(tx-0.78, ty-0.22)
					glow := math.Max(0, 1-distGlow*1.6) * 0.22
					bg := color.NRGBA{
						R: uint8(math.Min(255, bgR+glow*22)),
						G: uint8(math.Min(255, bgG+glow*119)),
						B: uint8(math.Min(255, bgB+glow*255)),
						A: 255,
					}

					// Subtle 1px inner border
					if !inRoundedRect(bx-innerSize*0.025, by-innerSize*0.025, innerSize*0.95, radius*0.94) {
						bg = blend(bg, color.NRGBA{R: 120, G: 175, B: 255, A: 58})
					}

					// Map into Yunxiao SVG space (240x240, with inner group offset 24,24 -> 0..192)
					svgX := (bx/innerSize)*240.0 - 24.0
					svgY := (by/innerSize)*240.0 - 24.0

					col := bg
					// 1. Back ribbon
					if pointInPoly(svgX, svgY, backRibbon) {
						t := (svgY - 8.5) / (192.0 - 8.5)
						c := color.NRGBA{
							R: uint8(lerp(105, 59, t)),
							G: uint8(lerp(184, 155, t)),
							B: 255,
							A: uint8(lerp(130, 210, t)),
						}
						col = blend(col, c)
					}
					// 2. Signature top-right dot
					dx := (svgX - 156.527) / 21.284
					dy := (svgY - 21.685) / 21.685
					if dx*dx+dy*dy <= 1.0 {
						col = blend(col, color.NRGBA{R: 22, G: 119, B: 255, A: 255})
					}
					// 3. Primary front ribbon
					if pointInPoly(svgX, svgY, frontRibbon) {
						t := (svgY - 9.5) / (192.0 - 9.5)
						c := color.NRGBA{
							R: uint8(lerp(22, 64, t)),
							G: uint8(lerp(119, 165, t)),
							B: 255,
							A: uint8(lerp(255, 225, t)),
						}
						col = blend(col, c)
					}

					a := float64(col.A) / 255.0
					rSum += float64(col.R) * a
					gSum += float64(col.G) * a
					bSum += float64(col.B) * a
					aSum += a
				}
			}
			samples := float64(ss * ss)
			avgA := aSum / samples
			if avgA > 1e-6 {
				img.SetNRGBA(px, py, color.NRGBA{
					R: uint8(math.Round(rSum / aSum)),
					G: uint8(math.Round(gSum / aSum)),
					B: uint8(math.Round(bSum / aSum)),
					A: uint8(math.Round(avgA * 255)),
				})
			}
		}
	}
	return img
}

func encodePNG(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func buildICO(sizes []int, pngFrames [][]byte) []byte {
	var buf bytes.Buffer
	// ICONDIR header (6 bytes)
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0))                // reserved
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))                // type = ICO
	_ = binary.Write(&buf, binary.LittleEndian, uint16(len(pngFrames)))   // count

	offset := uint32(6 + 16*len(pngFrames))
	for i, data := range pngFrames {
		sz := sizes[i]
		w := uint8(sz)
		h := uint8(sz)
		if sz >= 256 {
			w, h = 0, 0
		}
		buf.WriteByte(w)
		buf.WriteByte(h)
		buf.WriteByte(0) // color palette
		buf.WriteByte(0) // reserved
		_ = binary.Write(&buf, binary.LittleEndian, uint16(1))          // planes
		_ = binary.Write(&buf, binary.LittleEndian, uint16(32))         // bpp
		_ = binary.Write(&buf, binary.LittleEndian, uint32(len(data)))  // bytes in res
		_ = binary.Write(&buf, binary.LittleEndian, offset)             // image offset
		offset += uint32(len(data))
	}
	for _, data := range pngFrames {
		buf.Write(data)
	}
	return buf.Bytes()
}

func main() {
	outDir := filepath.Join("assets")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		panic(err)
	}
	sizes := []int{16, 32, 48, 64, 128, 256}
	var frames [][]byte
	for _, sz := range sizes {
		img := renderIcon(sz)
		b, err := encodePNG(img)
		if err != nil {
			panic(err)
		}
		frames = append(frames, b)
		if sz == 256 {
			if err := os.WriteFile(filepath.Join(outDir, "icon.png"), b, 0o644); err != nil {
				panic(err)
			}
		}
	}
	ico := buildICO(sizes, frames)
	if err := os.WriteFile(filepath.Join(outDir, "icon.ico"), ico, 0o644); err != nil {
		panic(err)
	}
	fmt.Printf("Generated assets/icon.png (256x256) and assets/icon.ico (%d bytes, %d sizes)\n", len(ico), len(sizes))
}
