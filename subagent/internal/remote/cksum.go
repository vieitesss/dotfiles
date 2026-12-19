package remote

var posixCRC32Table [256]uint32

func init() {
	const poly = 0x04c11db7
	for i := 0; i < 256; i++ {
		c := uint32(i) << 24
		for b := 0; b < 8; b++ {
			if c&0x80000000 != 0 {
				c = (c << 1) ^ poly
			} else {
				c <<= 1
			}
		}
		posixCRC32Table[i] = c
	}
}

// posixCksum computes the POSIX cksum CRC-32 value and octet length of data.
func posixCksum(data []byte) (uint32, int) {
	var crc uint32
	for _, b := range data {
		crc = (crc << 8) ^ posixCRC32Table[((crc>>24)^uint32(b))&0xff]
	}
	n := len(data)
	for k := n; k > 0; k >>= 8 {
		crc = (crc << 8) ^ posixCRC32Table[((crc>>24)^uint32(k&0xff))&0xff]
	}
	return ^crc, n
}
