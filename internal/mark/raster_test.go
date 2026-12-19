package mark

import (
	"bytes"
	"encoding/binary"
	"image/png"
	"testing"
)

func TestICOWrapsOnePNG(t *testing.T) {
	ico := encodeICO(canvas(32, 32, "#ffffff"))
	if len(ico) < 22 {
		t.Fatalf("ICO is %d bytes", len(ico))
	}
	size := binary.LittleEndian.Uint32(ico[14:18])
	offset := binary.LittleEndian.Uint32(ico[18:22])
	if offset != 22 || int(size) != len(ico)-22 {
		t.Errorf("entry size %d at %d, file %d bytes", size, offset, len(ico))
	}
	if planes, bpp := binary.LittleEndian.Uint16(ico[10:12]),
		binary.LittleEndian.Uint16(ico[12:14]); planes != 1 || bpp != 32 {
		t.Errorf("planes %d, bits %d", planes, bpp)
	}
	if _, err := png.Decode(bytes.NewReader(ico[22:])); err != nil {
		t.Errorf("entry: %v", err)
	}
}
