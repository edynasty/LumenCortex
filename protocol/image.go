package protocol

import (
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"strings"
)

// Image is an inline user attachment. Data is standard padded base64, not a data URL.
type Image struct {
	MIMEType string `json:"mimeType"`
	Data     string `json:"data"`
}

const (
	maxImages     = 4
	maxImageBytes = 10 << 20
	maxImageSide  = 16384
)

var strictBase64 = base64.StdEncoding.Strict()

// ValidateImages checks a single message's attachments without materializing the
// decoded files or decompressing pixels. Errors never contain attachment data.
func ValidateImages(images []Image) error {
	if len(images) > maxImages {
		return fmt.Errorf("at most %d images per message", maxImages)
	}
	for i, img := range images {
		if err := img.validate(); err != nil {
			return fmt.Errorf("image %d: %w", i+1, err)
		}
	}
	return nil
}

func (img Image) decodedSize() int {
	size := len(img.Data) / 4 * 3
	if strings.HasSuffix(img.Data, "==") {
		return size - 2
	}
	if strings.HasSuffix(img.Data, "=") {
		return size - 1
	}
	return size
}

func (img Image) validate() error {
	if len(img.Data) == 0 || len(img.Data)%4 != 0 {
		return errors.New("expected non-empty padded base64")
	}
	size := img.decodedSize()
	if size > maxImageBytes {
		return errors.New("decoded image exceeds 10 MiB")
	}
	if _, _, err := img.dimensions(img.Data); err != nil {
		return err
	}
	// Strict checks unused trailing bits. Compare the byte count too: the
	// streaming decoder ignores CR/LF and can accept padding at a read boundary.
	n, err := io.Copy(io.Discard, base64.NewDecoder(strictBase64, strings.NewReader(img.Data)))
	if err != nil || n != int64(size) {
		return errors.New("invalid base64 image data")
	}
	return nil
}

// BudgetDimensions reads only a bounded header prefix on repeated window builds.
// If metadata (notably JPEG APP segments) hides the dimensions, reserve the
// maximum accepted canvas. This is not a substitute for admission validation.
func (img Image) BudgetDimensions() (width, height int) {
	const prefix = 256 << 10
	w, h, err := img.dimensions(img.Data[:min(len(img.Data), prefix)])
	if err != nil {
		return maxImageSide, maxImageSide
	}
	return w, h
}

func (img Image) dimensions(data string) (int, int, error) {
	r := base64.NewDecoder(strictBase64, strings.NewReader(data))
	var cfg image.Config
	var err error
	switch img.MIMEType {
	case "image/png":
		cfg, err = png.DecodeConfig(r)
	case "image/jpeg":
		cfg, err = jpeg.DecodeConfig(r)
	case "image/gif":
		cfg, err = gif.DecodeConfig(r)
	case "image/webp":
		cfg, err = webpConfig(r, img.decodedSize())
	default:
		return 0, 0, errors.New("unsupported image MIME type (expected image/png, image/jpeg, image/gif or image/webp)")
	}
	if err != nil {
		return 0, 0, errors.New("invalid image header or base64, or MIME type mismatch")
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > maxImageSide || cfg.Height > maxImageSide {
		return 0, 0, fmt.Errorf("image dimensions must be between 1 and %d pixels per side", maxImageSide)
	}
	return cfg.Width, cfg.Height, nil
}

// WebP has no standard library DecodeConfig. Read the RIFF envelope and just
// the first frame header (simple files) or canvas (extended/animated files).
func webpConfig(r io.Reader, size int) (image.Config, error) {
	var b [30]byte
	if _, err := io.ReadFull(r, b[:20]); err != nil {
		return image.Config{}, err
	}
	le := binary.LittleEndian
	chunk := le.Uint32(b[16:20])
	if string(b[:4]) != "RIFF" || string(b[8:12]) != "WEBP" ||
		le.Uint32(b[4:8]) != uint32(size-8) || chunk > uint32(size-20) {
		return image.Config{}, errors.New("invalid WebP container")
	}
	if _, err := io.ReadFull(r, b[20:20+min(chunk, 10)]); err != nil {
		return image.Config{}, err
	}
	switch string(b[12:16]) {
	case "VP8 ":
		if chunk >= 10 && b[20]&1 == 0 && string(b[23:26]) == "\x9d\x01\x2a" {
			return image.Config{Width: int(le.Uint16(b[26:28]) & 0x3fff), Height: int(le.Uint16(b[28:30]) & 0x3fff)}, nil
		}
	case "VP8L":
		if chunk >= 5 && b[20] == 0x2f && b[24]&0xe0 == 0 {
			bits := le.Uint32(b[21:25])
			return image.Config{Width: int(bits&0x3fff) + 1, Height: int(bits>>14&0x3fff) + 1}, nil
		}
	case "VP8X":
		if chunk == 10 && size > len(b) && le.Uint32(b[20:24])&^0x3e == 0 {
			return image.Config{Width: int(le.Uint32(b[24:28])&0xffffff) + 1, Height: int(le.Uint32(b[26:30])>>8) + 1}, nil
		}
	}
	return image.Config{}, errors.New("invalid WebP frame header")
}
