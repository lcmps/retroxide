package rom

import "testing"

func TestISOMedia(t *testing.T) {
	cd := int64(CDCapacitySectors * ISOSectorBytes)
	for _, test := range []struct {
		platform string
		size     int64
		udf      bool
		want     DiscMedia
	}{
		{"psx", 650 << 20, false, MediaCD},
		{"psx", cd, false, MediaCD},
		// No PlayStation disc is larger than a CD: an unidentified .iso is labelled psx.
		{"psx", cd + ISOSectorBytes, false, MediaDVD},
		{"ps2", 600 << 20, false, MediaCD},
		{"ps2", cd, false, MediaCD},
		{"ps2", cd + ISOSectorBytes, false, MediaDVD},
		{"ps2", 4 << 30, false, MediaDVD},
		{"PS2", 4 << 30, false, MediaDVD},
		{"psp", 300 << 20, false, MediaDVD},
		{"", 300 << 20, false, MediaCD},
		// A PlayStation 2 DVD smaller than a CD is told by its UDF file system.
		{"ps2", 300 << 20, true, MediaDVD},
		{"psx", 300 << 20, true, MediaDVD},
		{"", 300 << 20, true, MediaDVD},
		{"unknown", 4 << 30, false, MediaDVD},
	} {
		if got := ISOMedia(test.platform, test.size, test.udf); got != test.want {
			t.Errorf("ISOMedia(%q, %d, %v) = %s, want %s", test.platform, test.size, test.udf, got, test.want)
		}
	}
}

func TestISOIdentitiesCoverBothMedia(t *testing.T) {
	hash := ROMHash{SHA1: "0123456789abcdef0123456789abcdef01234567"}
	identities := ISOIdentities(4096, hash)
	if identities[0] != DiscIdentity([]DiscTrack{ISOTrack(4096, hash)}) || identities[1] != DiscIdentity([]DiscTrack{ISOCDTrack(4096, hash)}) || identities[0] == identities[1] {
		t.Errorf("identities = %v", identities)
	}
}

func TestVolumeDescriptorsHaveUDF(t *testing.T) {
	sequence := func(kinds ...string) []byte {
		sectors := make([]byte, (len(kinds)+1)*ISOSectorBytes)
		for index, kind := range kinds {
			copy(sectors[index*ISOSectorBytes+1:], kind)
		}
		return sectors
	}
	for _, test := range []struct {
		name  string
		kinds []string
		want  bool
	}{
		{"ISO 9660 only, as a CD", []string{"CD001", "CD001"}, false},
		{"UDF bridge, as a PlayStation 2 DVD", []string{"CD001", "CD001", "BEA01", "NSR02", "TEA01"}, true},
		{"UDF 2.0", []string{"CD001", "BEA01", "NSR03", "TEA01"}, true},
		{"UDF only", []string{"BEA01", "NSR02", "TEA01"}, true},
		// NSR02 after the sequence ended is file data, not a descriptor.
		{"after the sequence", []string{"CD001", "XXXXX", "NSR02"}, false},
	} {
		if got := VolumeDescriptorsHaveUDF(sequence(test.kinds...)); got != test.want {
			t.Errorf("%s: %v, want %v", test.name, got, test.want)
		}
	}
}
