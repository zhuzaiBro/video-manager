package main

import (
	"bytes"
	"testing"
)

func TestMediaBoxes(t *testing.T) {
	valid := []byte("\x00\x00\x00\x08moof\x00\x00\x00\x08mdat")
	for _, prefix := range []string{"", "\x00\x00\x00\x08styp\x00\x00\x00\x08sidx"} {
		got, err := mediaBoxes(append([]byte(prefix), valid...))
		if err != nil || !bytes.Equal(got, valid) {
			t.Fatal("media must be left intact")
		}
	}
	for _, bad := range []string{"", "\x00\x00\x00\x00sidx", "\x00\x00\x01\x08moof", "\x00\x00\x00\x08xxxx"} {
		if _, err := mediaBoxes([]byte(bad)); err == nil {
			t.Fatal("invalid input accepted")
		}
	}
}

func TestOpening(t *testing.T) {
	for _, prefix := range []string{"", "v123_"} {
		source := "#EXTM3U\n#EXT-X-MAP:URI=\"" + prefix + "init.mp4\"\n#EXTINF:6.000000,\n" + prefix + "index0.m4s\n#EXTINF:6.0,\n" + prefix + "index1.m4s\n"
		parts := opening.FindStringSubmatch(source)
		if parts == nil || parts[2] != prefix+"init.mp4" || parts[4] != "6.000000" || parts[5] != prefix+"index0.m4s" {
			t.Fatal("unexpected first segment")
		}
	}
}
