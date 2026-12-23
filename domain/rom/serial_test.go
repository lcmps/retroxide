package rom

import (
	"strings"
	"testing"
)

func TestSerialKey(t *testing.T) {
	for serial, want := range map[string]string{
		"SLUS-20312": "SLUS20312", "SLUS_203.12": "SLUS20312", "slpm-65002-0": "SLPM65002", "SLES---54150": "SLES54150",
		"SLES---53885/ANZ": "SLES53885", "ULUS10351": "ULUS10351", "T-6804G": "T6804G", "MK-81071-50": "8107150", "81071-50": "8107150",
		"MKT-1": "MKT1", "": "", "---": "", strings.Repeat("9", 40): strings.Repeat("9", 32),
	} {
		if got := SerialKey(serial); got != want {
			t.Errorf("SerialKey(%q) = %q, want %q", serial, got, want)
		}
	}
}

func TestSerialFromSystemCNF(t *testing.T) {
	for _, test := range []struct{ content, platform, serial string }{
		{"BOOT2 = cdrom0:\\SLUS_203.12;1\r\nVER = 1.00\r\nVMODE = NTSC\r\n", "ps2", "SLUS-20312"},
		{"BOOT = cdrom:\\SLUS_005.94;1\r\nTCB = 4\r\n", "psx", "SLUS-00594"},
		{"BOOT=cdrom:SCES_012.37\n", "psx", "SCES-01237"},
		{"boot = cdrom:\\EXE\\slps_011.69;1", "psx", "SLPS-01169"},
		{"TCB = 4\nBOOT = cdrom:\\SLUS_000.01;1\nBOOT2 = cdrom0:\\SLES_500.02;1", "ps2", "SLES-50002"},
		{"BOOT = cdrom:\\MAIN.EXE;1", "", ""},
		{"REBOOT = cdrom:\\SLUS_005.94;1", "", ""},
		{"", "", ""},
	} {
		got, ok := SerialFromSystemCNF([]byte(test.content))
		if got != (DiscSerial{Platform: test.platform, Serial: test.serial}) || ok != (test.serial != "") {
			t.Errorf("%q = %+v, %t", test.content, got, ok)
		}
	}
}

func TestSerialFromOtherDiscs(t *testing.T) {
	if got, ok := SerialFromUMDData([]byte("ULUS-10351|0123456789ABCDEF|0001|G")); !ok || got != (DiscSerial{Platform: "psp", Serial: "ULUS-10351"}) {
		t.Errorf("UMD = %+v, %t", got, ok)
	}
	if _, ok := SerialFromUMDData([]byte("garbage")); ok {
		t.Error("read a serial from garbage")
	}
	sector := func(start, field string, at int) []byte {
		content := []byte(strings.Repeat(" ", 2048))
		copy(content, start)
		copy(content[at:], field)
		return content
	}
	for _, test := range []struct {
		sector           []byte
		platform, serial string
	}{
		{sector("SEGA SEGASATURN SEGA TP T-68    ", "T-6804G   V1.000", 0x20), "saturn", "T-6804G"},
		{sector("SEGADISCSYSTEM  ", "GM T-86015 -00", 0x180), "segacd", "T-86015"},
		{sector("SEGADISCSYSTEM  ", "GM MK-4407 -00", 0x180), "segacd", "MK-4407"},
		{sector("SEGADISCSYSTEM  ", "GM G-6031  -00", 0x180), "segacd", "G-6031"},
		{sector("SEGA SEGASATURN ", "", 0x20), "", ""},
		{sector("SEGA SEGAKATANA ", "T-20116M  V1.000", 0x40), "", ""},
		{nil, "", ""},
	} {
		got, ok := SerialFromSegaHeader(test.sector)
		if ok != (test.serial != "") || ok && got != (DiscSerial{Platform: test.platform, Serial: test.serial}) {
			t.Errorf("%q = %+v, %t", test.serial, got, ok)
		}
	}
}
