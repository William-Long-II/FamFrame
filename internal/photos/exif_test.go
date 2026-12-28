package photos

import (
	"image"
	"image/color"
	"testing"
)

func TestRotate90CW(t *testing.T) {
	// 3x2 image with red pixel at top-left (0,0)
	src := image.NewRGBA(image.Rect(0, 0, 3, 2))
	red := color.RGBA{255, 0, 0, 255}
	src.SetRGBA(0, 0, red)

	rot := rotate90CW(src)
	if rot.Bounds().Dx() != 2 || rot.Bounds().Dy() != 3 {
		t.Fatalf("expected 2x3 after 90° CW rotation, got %dx%d", rot.Bounds().Dx(), rot.Bounds().Dy())
	}
	if got := rot.RGBAAt(1, 0); got != red {
		t.Fatalf("expected red pixel at (1,0), got %+v", got)
	}
}
