package thumbs

import (
	"encoding/binary"
	"io"
)

// jpegOrientation le a etiqueta EXIF Orientation (0x0112) dun JPEG: 1–8, ou
// 1 se non a ten. A biblioteca estándar non a aplica, e sen ela as fotos dos
// móbiles sairían xiradas.
func jpegOrientation(r io.Reader) int {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:2]); err != nil || hdr[0] != 0xff || hdr[1] != 0xd8 {
		return 1
	}
	for {
		if _, err := io.ReadFull(r, hdr[:]); err != nil || hdr[0] != 0xff {
			return 1
		}
		marker, size := hdr[1], int(binary.BigEndian.Uint16(hdr[2:]))-2
		if size < 0 {
			return 1
		}
		// SOS ou fin: xa non hai metadatos.
		if marker == 0xda || marker == 0xd9 {
			return 1
		}
		if marker != 0xe1 {
			if _, err := io.CopyN(io.Discard, r, int64(size)); err != nil {
				return 1
			}
			continue
		}
		seg := make([]byte, size)
		if _, err := io.ReadFull(r, seg); err != nil {
			return 1
		}
		if o := exifOrientation(seg); o != 0 {
			return o
		}
	}
}

// exifOrientation le a orientación dun segmento APP1 ("Exif\0\0" + TIFF), ou
// 0 se non é EXIF ou non a ten.
func exifOrientation(seg []byte) int {
	if len(seg) < 14 || string(seg[:6]) != "Exif\x00\x00" {
		return 0
	}
	t := seg[6:]
	var bo binary.ByteOrder
	switch string(t[:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return 0
	}
	if bo.Uint16(t[2:]) != 42 {
		return 0
	}
	ifd := int(bo.Uint32(t[4:]))
	if ifd < 8 || ifd+2 > len(t) {
		return 0
	}
	n := int(bo.Uint16(t[ifd:]))
	for i := range n {
		e := ifd + 2 + 12*i
		if e+12 > len(t) {
			return 0
		}
		if bo.Uint16(t[e:]) == 0x0112 && bo.Uint16(t[e+2:]) == 3 { // SHORT
			if o := int(bo.Uint16(t[e+8:])); o >= 1 && o <= 8 {
				return o
			}
			return 0
		}
	}
	return 0
}
