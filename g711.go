package voc

var (
	alawTable = g711Table(alawTo16)
	ulawTable = g711Table(ulawTo16)
)

func g711Table(decode func(byte) int16) *[256]int16 {
	var table [256]int16
	for i := range table {
		table[i] = decode(byte(i))
	}
	return &table
}

// alawTo16 expands a G.711 A-law sample.
func alawTo16(b byte) int16 {
	b ^= 0x55
	exponent := b >> 4 & 7
	v := int16(b&0x0f)<<4 + 8
	if exponent > 0 {
		v = (v + 0x100) << (exponent - 1)
	}
	if b&0x80 == 0 {
		return -v
	}
	return v
}

// ulawTo16 expands a G.711 μ-law sample.
func ulawTo16(b byte) int16 {
	const bias = 0x84
	b = ^b
	v := (int16(b&0x0f)<<3+bias)<<(b>>4&7) - bias
	if b&0x80 != 0 {
		return -v
	}
	return v
}
