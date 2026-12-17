package server

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"net/http"

	"golang.org/x/image/draw"
	"golang.org/x/image/webp"
)

// Avatars: at most avatarMaxBytes as uploaded, decoded with the standard
// decoders (PNG, JPEG, WebP only, chosen by content sniffing), cropped to a
// square and stored again as PNG of at most avatarSize pixels. Nothing of
// the uploaded file is kept, so metadata (EXIF, comments) is dropped.
const (
	avatarMaxBytes  = 256 << 10
	avatarSize      = 256
	avatarMaxPixels = 4096 * 4096 // refuse decompression bombs before decoding
)

var errAvatarInvalid = errors.New("invalid avatar")

const avatarInvalidMsg = "Das Profilbild muss ein PNG-, JPEG- oder WebP-Bild bis 256 KB sein"

// normalizeAvatar decodes data and returns a square PNG of at most
// avatarSize × avatarSize pixels.
func normalizeAvatar(data []byte) ([]byte, error) {
	if len(data) == 0 || len(data) > avatarMaxBytes {
		return nil, errAvatarInvalid
	}
	var (
		cfg    image.Config
		decode func([]byte) (image.Image, error)
		err    error
	)
	switch http.DetectContentType(data) {
	case "image/png":
		cfg, err = png.DecodeConfig(bytes.NewReader(data))
		decode = func(b []byte) (image.Image, error) { return png.Decode(bytes.NewReader(b)) }
	case "image/jpeg":
		cfg, err = jpeg.DecodeConfig(bytes.NewReader(data))
		decode = func(b []byte) (image.Image, error) { return jpeg.Decode(bytes.NewReader(b)) }
	case "image/webp":
		cfg, err = webp.DecodeConfig(bytes.NewReader(data))
		decode = func(b []byte) (image.Image, error) { return webp.Decode(bytes.NewReader(b)) }
	default:
		return nil, errAvatarInvalid
	}
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width*cfg.Height > avatarMaxPixels {
		return nil, errAvatarInvalid
	}
	src, err := decode(data)
	if err != nil {
		return nil, errAvatarInvalid
	}
	b := src.Bounds()
	side := min(b.Dx(), b.Dy())
	crop := image.Rect(0, 0, side, side).Add(image.Pt(b.Min.X+(b.Dx()-side)/2, b.Min.Y+(b.Dy()-side)/2))
	out := min(side, avatarSize)
	dst := image.NewNRGBA(image.Rect(0, 0, out, out))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, crop, draw.Src, nil)
	var buf bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&buf, dst); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
