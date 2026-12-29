// Package cover 提供封面类型识别与缩略图生成（纯 Go，无 IO）。
package cover

import (
	"bytes"
	"fmt"
	"image"
	"image/jpeg"
	"math"
	"net/http"
	"strings"

	// 注册解码器
	_ "image/gif"
	_ "image/png"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	ThumbMaxSide = 320
	thumbQuality = 85
)

// DetectMediaType 优先使用声明的 image/* 类型，否则按内容嗅探。
func DetectMediaType(data []byte, declared string) string {
	mt := strings.ToLower(strings.TrimSpace(declared))
	if i := strings.Index(mt, ";"); i >= 0 {
		mt = strings.TrimSpace(mt[:i])
	}
	if strings.HasPrefix(mt, "image/") {
		return mt
	}
	if len(data) > 0 {
		return strings.ToLower(strings.TrimSpace(http.DetectContentType(data)))
	}
	return "application/octet-stream"
}

// ExtForMediaType 返回封面文件扩展名（不含点）。
func ExtForMediaType(mediaType string) string {
	switch strings.ToLower(strings.TrimSpace(mediaType)) {
	case "image/jpeg", "image/jpg":
		return "jpg"
	case "image/png":
		return "png"
	case "image/gif":
		return "gif"
	case "image/webp":
		return "webp"
	default:
		return "jpg"
	}
}

// MakeThumbnail 生成最长边不超过 maxSide 的 JPEG 缩略图。
func MakeThumbnail(data []byte, maxSide int) ([]byte, error) {
	if maxSide <= 0 {
		maxSide = ThumbMaxSide
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("decode cover image: %w", err)
	}
	bounds := img.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("invalid cover image bounds")
	}
	scale := float64(maxSide) / float64(max(w, h))
	nw, nh := w, h
	if scale < 1 {
		nw = int(math.Round(float64(w) * scale))
		nh = int(math.Round(float64(h) * scale))
	}
	if nw < 1 {
		nw = 1
	}
	if nh < 1 {
		nh = 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
	if nw == w && nh == h {
		draw.Draw(dst, dst.Bounds(), img, bounds.Min, draw.Src)
	} else {
		draw.CatmullRom.Scale(dst, dst.Bounds(), img, bounds, draw.Src, nil)
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: thumbQuality}); err != nil {
		return nil, fmt.Errorf("encode thumbnail: %w", err)
	}
	return buf.Bytes(), nil
}
