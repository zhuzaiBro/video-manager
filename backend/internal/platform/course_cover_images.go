package platform

import (
	"bytes"
	"encoding/binary"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"net/http"
)

var coverMIME = map[string]string{"jpg": "image/jpeg", "png": "image/png", "webp": "image/webp"}

func coverSize(w, h int) bool {
	return w > 0 && h > 0 && w <= 16384 && h <= 16384 && w*h <= 16000000
}

// Never use a multipart filename or supplied MIME as an object name or response type.
func coverType(b []byte, full bool) string {
	if len(b) == 0 || len(b) > coverMax {
		return ""
	}
	mime := http.DetectContentType(b)
	if mime == "image/webp" && validStaticWebP(b) {
		return "webp"
	}
	if mime != "image/jpeg" && mime != "image/png" {
		return ""
	}
	cfg, kind, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil || !coverSize(cfg.Width, cfg.Height) {
		return ""
	}
	if full {
		if _, _, err = image.Decode(bytes.NewReader(b)); err != nil {
			return ""
		}
	}
	if kind == "jpeg" {
		return "jpg"
	}
	if kind == "png" {
		return "png"
	}
	return ""
}

// The standard library has no WebP decoder. Validate the RIFF container and
// static VP8/VP8L frame header, rejecting animated or truncated files.
func validStaticWebP(b []byte) bool {
	if len(b) < 20 || string(b[:4]) != "RIFF" || string(b[8:12]) != "WEBP" ||
		int(binary.LittleEndian.Uint32(b[4:8])) != len(b)-8 {
		return false
	}
	frame := false
	for b = b[12:]; len(b) > 0; {
		if len(b) < 8 {
			return false
		}
		n := int64(binary.LittleEndian.Uint32(b[4:8]))
		end := 8 + n + n%2
		if end > int64(len(b)) {
			return false
		}
		p := b[8 : 8+n]
		switch string(b[:4]) {
		case "VP8X":
			if n != 10 || p[0]&2 != 0 {
				return false
			}
			w := int(binary.LittleEndian.Uint32(p[4:8])&0xffffff) + 1
			h := int(binary.LittleEndian.Uint32(p[6:10])>>8) + 1
			if !coverSize(w, h) {
				return false
			}
		case "VP8 ":
			if frame || n <= 10 || p[0]&1 != 0 || string(p[3:6]) != "\x9d\x01\x2a" {
				return false
			}
			if !coverSize(int(binary.LittleEndian.Uint16(p[6:])&0x3fff), int(binary.LittleEndian.Uint16(p[8:])&0x3fff)) {
				return false
			}
			frame = true
		case "VP8L":
			if frame || n <= 5 || p[0] != 0x2f {
				return false
			}
			bits := binary.LittleEndian.Uint32(p[1:])
			if bits>>29 != 0 || !coverSize(int(bits&0x3fff)+1, int((bits>>14)&0x3fff)+1) {
				return false
			}
			frame = true
		case "ANIM", "ANMF":
			return false
		}
		b = b[end:]
	}
	return frame
}
