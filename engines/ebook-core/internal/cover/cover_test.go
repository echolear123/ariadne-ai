package cover

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
)

func makePNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x % 256), G: uint8(y % 256), B: 128, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png encode: %v", err)
	}
	return buf.Bytes()
}

func TestMediaTypeHelpers(t *testing.T) {
	pngData := makePNG(t, 2, 2)
	if got := DetectMediaType(pngData, ""); got != "image/png" {
		t.Fatalf("DetectMediaType sniffed = %q", got)
	}
	if got := DetectMediaType(pngData, "image/jpeg; charset=binary"); got != "image/jpeg" {
		t.Fatalf("DetectMediaType declared = %q", got)
	}
	cases := map[string]string{
		"image/jpeg": "jpg", "image/png": "png", "image/gif": "gif", "image/webp": "webp", "image/x": "jpg",
	}
	for mt, want := range cases {
		if got := ExtForMediaType(mt); got != want {
			t.Errorf("ExtForMediaType(%q) = %q, want %q", mt, got, want)
		}
	}
}

func TestMakeThumbnail(t *testing.T) {
	large := makePNG(t, 640, 480)
	thumb, err := MakeThumbnail(large, 320)
	if err != nil {
		t.Fatalf("MakeThumbnail error = %v", err)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(thumb))
	if err != nil {
		t.Fatalf("thumb is not valid JPEG: %v", err)
	}
	if cfg.Width != 320 || cfg.Height != 240 {
		t.Fatalf("thumb size = %dx%d, want 320x240", cfg.Width, cfg.Height)
	}
	if _, err := MakeThumbnail([]byte("not an image"), 320); err == nil {
		t.Fatalf("invalid image must return error")
	}
}
