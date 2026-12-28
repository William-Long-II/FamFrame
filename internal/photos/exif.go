package photos

import (
	"encoding/binary"
	"image"
	"image/draw"
)

// readJPEGOrientation extracts the EXIF Orientation tag (1..8) from raw JPEG bytes.
// Returns 1 (normal) if the image is not JPEG or has no EXIF orientation tag.
func readJPEGOrientation(data []byte) int {
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return 1
	}
	i := 2
	for i+4 <= len(data) {
		if data[i] != 0xFF {
			break
		}
		marker := data[i+1]
		i += 2
		if marker == 0xDA || marker == 0xD9 { // SOS or EOI
			break
		}
		if marker == 0x01 || (marker >= 0xD0 && marker <= 0xD7) {
			continue
		}
		if i+2 > len(data) {
			break
		}
		segLen := int(binary.BigEndian.Uint16(data[i : i+2]))
		if segLen < 2 || i+segLen > len(data) {
			break
		}
		if marker == 0xE1 && segLen >= 16 { // APP1 EXIF
			seg := data[i+2 : i+segLen]
			if string(seg[:6]) == "Exif\x00\x00" {
				if o := parseTIFFOrientation(seg[6:]); o >= 1 && o <= 8 {
					return o
				}
			}
		}
		i += segLen
	}
	return 1
}

func parseTIFFOrientation(tiff []byte) int {
	if len(tiff) < 8 {
		return 1
	}
	var bo binary.ByteOrder
	switch string(tiff[:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return 1
	}
	if bo.Uint16(tiff[2:4]) != 42 {
		return 1
	}
	ifdOff := int(bo.Uint32(tiff[4:8]))
	if ifdOff < 8 || ifdOff+2 > len(tiff) {
		return 1
	}
	count := int(bo.Uint16(tiff[ifdOff : ifdOff+2]))
	off := ifdOff + 2
	for j := 0; j < count; j++ {
		if off+12 > len(tiff) {
			break
		}
		tag := bo.Uint16(tiff[off : off+2])
		if tag == 0x0112 { // Orientation
			return int(bo.Uint16(tiff[off+8 : off+10]))
		}
		off += 12
	}
	return 1
}

func applyOrientation(src image.Image, orient int) image.Image {
	switch orient {
	case 2:
		return flipHorizontal(src)
	case 3:
		return rotate180(src)
	case 4:
		return flipVertical(src)
	case 5:
		return flipHorizontal(rotate90CW(src))
	case 6:
		return rotate90CW(src)
	case 7:
		return flipHorizontal(rotate270CW(src))
	case 8:
		return rotate270CW(src)
	default:
		return src
	}
}

func toRGBA(src image.Image) *image.RGBA {
	if r, ok := src.(*image.RGBA); ok && r.Bounds().Min == (image.Point{}) {
		return r
	}
	b := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	return dst
}

func rotate90CW(src image.Image) *image.RGBA {
	r := toRGBA(src)
	w, h := r.Bounds().Dx(), r.Bounds().Dy()
	dst := image.NewRGBA(image.Rect(0, 0, h, w))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			dst.SetRGBA(h-1-y, x, r.RGBAAt(x, y))
		}
	}
	return dst
}

func rotate180(src image.Image) *image.RGBA {
	r := toRGBA(src)
	w, h := r.Bounds().Dx(), r.Bounds().Dy()
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			dst.SetRGBA(w-1-x, h-1-y, r.RGBAAt(x, y))
		}
	}
	return dst
}

func rotate270CW(src image.Image) *image.RGBA {
	r := toRGBA(src)
	w, h := r.Bounds().Dx(), r.Bounds().Dy()
	dst := image.NewRGBA(image.Rect(0, 0, h, w))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			dst.SetRGBA(y, w-1-x, r.RGBAAt(x, y))
		}
	}
	return dst
}

func flipHorizontal(src image.Image) *image.RGBA {
	r := toRGBA(src)
	w, h := r.Bounds().Dx(), r.Bounds().Dy()
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			dst.SetRGBA(w-1-x, y, r.RGBAAt(x, y))
		}
	}
	return dst
}

func flipVertical(src image.Image) *image.RGBA {
	r := toRGBA(src)
	w, h := r.Bounds().Dx(), r.Bounds().Dy()
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			dst.SetRGBA(x, h-1-y, r.RGBAAt(x, y))
		}
	}
	return dst
}
