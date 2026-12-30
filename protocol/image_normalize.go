package protocol

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp" // register the pure-Go decoder with image.Decode
)

const (
	imageTargetSide  = 1568
	imageTargetBytes = 500 * 1024
	// The per-side and file limits alone still admit a 2 GiB RGBA64 raster.
	// Bound pixel allocation before calling any decoder, while allowing 8K.
	maxDecodePixels = 32 << 20
)

// NormalizeImages validates and replaces a new message's attachments in place.
// Unlike ValidateImages, this decodes pixels once at intake, not on every send.
func NormalizeImages(images []Image) error {
	if len(images) > MaxImages {
		return fmt.Errorf("at most %d images per message", MaxImages)
	}
	var normalized [MaxImages]Image
	for i, img := range images {
		w, h, err := img.header()
		if err != nil {
			return fmt.Errorf("image %d: %w", i+1, err)
		}
		data, err := strictBase64.DecodeString(img.Data)
		if err != nil || len(data) != img.decodedSize() {
			return fmt.Errorf("image %d: invalid base64 image data", i+1)
		}
		normalized[i], err = img.normalize(data, w, h)
		if err != nil {
			return fmt.Errorf("image %d: %w", i+1, err)
		}
	}
	copy(images, normalized[:])
	return nil
}

// NormalizeImageFile takes the original file bytes, avoiding a base64 round trip.
func NormalizeImageFile(mediaType string, data []byte) (Image, error) {
	w, h, err := ImageDimensions(mediaType, bytes.NewReader(data), len(data))
	if err != nil {
		return Image{}, err
	}
	return (Image{MIMEType: mediaType}).normalize(data, w, h)
}

func scaledDimensions(w, h int) (int, int) {
	long := max(w, h)
	if long <= imageTargetSide {
		return w, h
	}
	// Round to the nearest pixel and keep even a very thin strip non-empty.
	return max(1, (w*imageTargetSide+long/2)/long), max(1, (h*imageTargetSide+long/2)/long)
}

func (img Image) normalize(data []byte, w, h int) (Image, error) {
	if w*h > maxDecodePixels {
		return Image{}, errors.New("image exceeds the pixel decode limit")
	}
	// Decode even the pass-through case: a valid header can hide corrupt
	// pixel data. For animations decode just the first frame, never all frames.
	canvas := image.Rect(0, 0, w, h)
	var offset image.Point
	var r io.Reader
	if img.MIMEType == "image/webp" && string(data[12:16]) == "VP8X" && data[20]&2 != 0 {
		var err error
		r, offset, err = webpAnimationFrame(data, canvas)
		if err != nil {
			return Image{}, err
		}
	} else {
		r = bytes.NewReader(data)
	}
	src, _, err := image.Decode(r)
	if err != nil || src.Bounds().Empty() {
		return Image{}, errors.New("invalid image pixels")
	}
	dw, dh := scaledDimensions(w, h)
	if w == dw && h == dh && len(data) <= imageTargetBytes {
		return img.withData(data), nil
	}

	// Paletted.Opaque checks only indices actually present in the frame.
	// A partial first frame leaves the rest of its logical canvas transparent.
	if bounds := src.Bounds().Add(offset); bounds != canvas {
		frame := image.NewRGBA(canvas)
		draw.Draw(frame, bounds, src, src.Bounds().Min, draw.Src)
		src = frame
	}
	opaque, ok := src.(interface{ Opaque() bool })
	transparent := !ok || !opaque.Opaque()
	if w != dw || h != dh {
		// Interpolate premultiplied colors so invisible RGB cannot bleed into
		// edges. The four-sample bilinear filter needs no source-sized scratch.
		dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
		draw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, canvas, draw.Src, nil)
		src = dst
	}
	var out bytes.Buffer
	if transparent {
		err = png.Encode(&out, src)
		// Lossless re-encoding can expand a well-compressed 16-bit PNG.
		if err == nil && img.MIMEType == "image/png" && w == dw && h == dh && out.Len() >= len(data) {
			return img.withData(data), nil
		}
		img.MIMEType = "image/png"
	} else {
		img.MIMEType = "image/jpeg"
		for _, quality := range [...]int{80, 70, 60, 50} {
			out.Reset()
			err = jpeg.Encode(&out, src, &jpeg.Options{Quality: quality})
			if err != nil || out.Len() <= imageTargetBytes {
				break
			}
		}
	}
	if err != nil || out.Len() > MaxImageBytes {
		return Image{}, errors.New("cannot encode image within 10 MiB")
	}
	img.Data = base64.StdEncoding.EncodeToString(out.Bytes())
	return img, nil
}

var errWebPAnimation = errors.New("invalid WebP animation")

// Split a RIFF chunk without copying its body. Odd-length chunks have one
// padding byte outside the declared payload, including inside an ANMF.
func webpChunk(data []byte) (kind, body, rest []byte, err error) {
	if len(data) < 8 {
		return nil, nil, nil, errWebPAnimation
	}
	end := 8 + uint64(binary.LittleEndian.Uint32(data[4:8]))
	next := end + end%2
	if next > uint64(len(data)) || next != end && data[end] != 0 {
		return nil, nil, nil, errWebPAnimation
	}
	return data[:4], data[8:end], data[next:], nil
}

// webpAnimationFrame receives a validated VP8X canvas. Check the frame
// envelopes, then expose just the first as a still WebP to x/image/webp.
func webpAnimationFrame(data []byte, canvas image.Rectangle) (io.Reader, image.Point, error) {
	var first []byte
	var offset image.Point
	seenAnim := false
	for chunks := data[30:]; len(chunks) != 0; {
		kind, body, rest, err := webpChunk(chunks)
		if err != nil {
			return nil, image.Point{}, err
		}
		chunks = rest
		switch string(kind) {
		case "ANIM":
			if seenAnim || len(body) != 6 {
				return nil, image.Point{}, errWebPAnimation
			}
			seenAnim = true
		case "ANMF":
			if !seenAnim || len(body) < 16 || body[15]&^3 != 0 {
				return nil, image.Point{}, errWebPAnimation
			}
			u24 := func(b []byte) int { return int(binary.LittleEndian.Uint32(b) & 0xffffff) }
			pos := image.Pt(2*u24(body), 2*u24(body[3:]))
			w, h := 1+u24(body[6:]), 1+u24(body[9:])
			if pos.X+w > canvas.Dx() || pos.Y+h > canvas.Dy() || !validWebPFrame(body[16:], w, h) {
				return nil, image.Point{}, errWebPAnimation
			}
			if first == nil {
				first, offset = body, pos
			}
		case "VP8X", "ALPH", "VP8 ", "VP8L":
			return nil, image.Point{}, errWebPAnimation
		}
	}
	if first == nil {
		return nil, image.Point{}, errWebPAnimation
	}
	// Replace the animation canvas and flags with this frame's dimensions
	// and optional ALPH flag. Leave the original attachment untouched.
	header := [30]byte(data[:30])
	pixels := first[16:]
	binary.LittleEndian.PutUint32(header[4:8], uint32(len(header)-8+len(pixels)))
	header[20] = 0
	if string(pixels[:4]) == "ALPH" {
		header[20] = 0x10
	}
	copy(header[24:], first[6:12])
	return io.MultiReader(bytes.NewReader(header[:]), bytes.NewReader(pixels)), offset, nil
}

// Check the compressed dimensions before decoding even the alpha plane. A
// small animation canvas must not conceal a much larger VP8 or VP8L raster.
func validWebPFrame(chunks []byte, w, h int) bool {
	alpha, found := false, false
	for len(chunks) != 0 {
		kind, body, rest, err := webpChunk(chunks)
		if err != nil {
			return false
		}
		switch string(kind) {
		case "ALPH":
			if alpha || found || len(body) < 2 || body[0]&0xe2 != 0 {
				return false
			}
			if body[0]&1 == 0 && len(body)-1 != w*h { // uncompressed alpha plane
				return false
			}
			alpha = true
		case "VP8 ", "VP8L":
			if found || alpha && string(kind) == "VP8L" {
				return false
			}
			cfg, err := webpFrameConfig(string(kind), body)
			if err != nil || cfg.Width != w || cfg.Height != h {
				return false
			}
			found = true
		default:
			if !found { // Only trailing unknown chunks are allowed in a frame.
				return false
			}
		}
		chunks = rest
	}
	return found
}

// Keep the caller's original base64 string for unchanged inline attachments.
func (img Image) withData(data []byte) Image {
	if img.Data == "" {
		img.Data = base64.StdEncoding.EncodeToString(data)
	}
	return img
}
