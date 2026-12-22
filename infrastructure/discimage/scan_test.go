package discimage

import (
	"bytes"
	"context"
	"crypto/rand"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	chdman "github.com/lcmps/chdman-go"

	romdomain "github.com/lcmps/retroxide/domain/rom"
	romhash "github.com/lcmps/retroxide/infrastructure/hash"
)

// scanCases are CHDs of every kind, each also damaged in the ways a stored file can be.
func scanCases(t *testing.T) map[string][]byte {
	t.Helper()
	cases := map[string][]byte{"not a chd": []byte("a cartridge, not a disc")}
	names, err := filepath.Glob(filepath.Join(fixtures, "chd", "*.chd"))
	if err != nil || len(names) == 0 {
		t.Fatalf("fixtures = %v, %v", names, err)
	}
	directory := t.TempDir()
	iso := filepath.Join(directory, "disc.iso")
	image := make([]byte, 600*romdomain.ISOSectorBytes)
	_, _ = rand.Read(image[:len(image)/2])
	if err := os.WriteFile(iso, image, 0o600); err != nil {
		t.Fatal(err)
	}
	dvd := filepath.Join(directory, "dvd.chd")
	if _, err := chdman.CreateDVD(context.Background(), iso, dvd, chdman.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	for _, name := range append(names, dvd) {
		content, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		base := filepath.Base(name)
		cases[base] = content
		for offset, kind := range map[int]string{64: "wrong content hash", 84: "wrong overall hash", 15: "older version"} {
			changed := bytes.Clone(content)
			changed[offset] ^= 0x7f
			cases[base+" "+kind] = changed
		}
		damaged := bytes.Clone(content)
		damaged[len(damaged)*2/3] ^= 0xff
		cases[base+" damaged"] = damaged
		cases[base+" cut short"] = content[:len(content)/2]
	}
	return cases
}

func TestScanTellsWhatTheSeparateReadsDo(t *testing.T) {
	ctx := context.Background()
	images := NewImages(romhash.New())
	for name, content := range scanCases(t) {
		t.Run(name, func(t *testing.T) {
			source, size := bytes.NewReader(content), int64(len(content))
			check, checkErr := images.Check(ctx, source, size)
			tracks, cd, inspectErr := images.Inspect(ctx, source, size, "disc")
			var format romdomain.FileFormat
			if cd && inspectErr == nil {
				format = romdomain.FormatCHD
			} else {
				track, dvd, dvdErr := images.InspectDVD(ctx, source, size)
				tracks = nil
				if dvd && dvdErr == nil {
					format, tracks = romdomain.FormatDVD, []romdomain.DiscTrack{track}
				}
				if dvdErr != nil {
					inspectErr = dvdErr
				}
			}
			scan, err := images.Scan(ctx, source, size, "disc")
			if err != nil || checkErr != nil {
				t.Fatalf("scan error %v, check error %v", err, checkErr)
			}
			if scan.Check != check || scan.Format != format || !reflect.DeepEqual(scan.Tracks, tracks) {
				t.Fatalf("scan = %s %s %d tracks; separately %s %s %d tracks", scan.Check, scan.Format, len(scan.Tracks), check, format, len(tracks))
			}
			if (scan.ReadErr != nil) != (inspectErr != nil) && format == "" && cd {
				t.Fatalf("read error %v, separately %v", scan.ReadErr, inspectErr)
			}
		})
	}
}
