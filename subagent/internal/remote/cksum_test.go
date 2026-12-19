package remote

import "testing"

func TestPosixCksum(t *testing.T) {
	cases := []struct {
		input   string
		wantCRC uint32
		wantLen int
	}{
		{input: "", wantCRC: 4294967295, wantLen: 0},
		{input: "hello world\n", wantCRC: 3733384285, wantLen: 12},
	}
	for _, tc := range cases {
		crc, n := posixCksum([]byte(tc.input))
		if crc != tc.wantCRC || n != tc.wantLen {
			t.Errorf("posixCksum(%q) = (%d, %d), want (%d, %d)", tc.input, crc, n, tc.wantCRC, tc.wantLen)
		}
	}
}
