package capture

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
)

// referenceAHash 保留优化前的通用实现，用于验证 RGBA 快路径逐位一致。
func referenceAHash(img image.Image) uint64 {
	const n = 16
	b := img.Bounds()
	gray := make([]int, n*n)
	for ty := 0; ty < n; ty++ {
		for tx := 0; tx < n; tx++ {
			x0 := b.Min.X + b.Dx()*tx/n
			x1 := b.Min.X + b.Dx()*(tx+1)/n
			y0 := b.Min.Y + b.Dy()*ty/n
			y1 := b.Min.Y + b.Dy()*(ty+1)/n
			if x1 <= x0 {
				x1 = x0 + 1
			}
			if y1 <= y0 {
				y1 = y0 + 1
			}
			sum, count := 0, 0
			for y := y0; y < y1; y++ {
				for x := x0; x < x1; x++ {
					r, g, bl, _ := img.At(x, y).RGBA()
					sum += int((299*int(r>>8) + 587*int(g>>8) + 114*int(bl>>8)) / 1000)
					count++
				}
			}
			if count > 0 {
				gray[ty*n+tx] = sum / count
			}
		}
	}
	total := 0
	for _, v := range gray {
		total += v
	}
	mean := total / len(gray)
	var sig uint64
	for i, v := range gray {
		if v >= mean {
			sig |= 1 << uint(i)
		}
	}
	return sig
}

func fillTestPixels(img image.Image) {
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			img.(interface {
				Set(int, int, color.Color)
			}).Set(x, y, color.NRGBA{
				R: uint8(x*17 + y*13), G: uint8(x*7 + y*29), B: uint8(x*31 + y*3), A: uint8(90 + (x+y)%166),
			})
		}
	}
}

func TestAHashMatchesReference(t *testing.T) {
	base := image.NewRGBA(image.Rect(0, 0, 101, 67))
	fillTestPixels(base)
	rgba := base.SubImage(image.Rect(7, 5, 94, 62)).(*image.RGBA)
	nrgba := image.NewNRGBA(image.Rect(3, 4, 90, 61))
	fillTestPixels(nrgba)
	gray := image.NewGray(image.Rect(0, 0, 37, 23))
	fillTestPixels(gray)
	for name, img := range map[string]image.Image{"rgba-subimage": rgba, "nrgba": nrgba, "gray": gray} {
		t.Run(name, func(t *testing.T) {
			if got, want := AHash(img), referenceAHash(img); got != want {
				t.Fatalf("哈希快路径与通用实现不一致: got=%064b want=%064b", got, want)
			}
		})
	}
}

func TestSignatureDecodesPNGWithoutStringCopy(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 64, 48))
	fillTestPixels(img)
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	decoded, err := png.Decode(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	got, err := Signature(buf.Bytes())
	if err != nil {
		t.Fatalf("Signature: %v", err)
	}
	if want := referenceAHash(decoded); got != want {
		t.Fatalf("PNG 签名不一致: got=%064b want=%064b", got, want)
	}
}

func BenchmarkAHashRGBA(b *testing.B) {
	img := image.NewRGBA(image.Rect(0, 0, 1920, 1080))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = uint8(i), uint8(i>>3), uint8(i>>7), 255
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = AHash(img)
	}
}
