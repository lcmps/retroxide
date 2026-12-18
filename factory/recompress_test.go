package factory

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	chdman "github.com/lcmps/chdman-go"

	"github.com/lcmps/retroxide/application/discs"
	romdomain "github.com/lcmps/retroxide/domain/rom"
	"github.com/lcmps/retroxide/infrastructure/chd"
	"github.com/lcmps/retroxide/infrastructure/discimage"
	"github.com/lcmps/retroxide/infrastructure/persistence"
	"github.com/lcmps/retroxide/infrastructure/storage"
)

// bigISO is a disc image that LZMA compresses better than deflate does.
func bigISO() []byte {
	image := gameISO("SYSTEM.CNF", racerCNF, "")
	for number := range 2000 {
		sector := make([]byte, romdomain.ISOSectorBytes)
		for index := range sector {
			sector[index] = byte((number*index + index*index/7) >> 3)
		}
		image = append(image, sector...)
	}
	return image
}

// weakCHD makes a CHD of image with codecs, as a DVD, or as a CD when cue is set.
func weakCHD(t *testing.T, image []byte, cue string, codecs ...string) []byte {
	t.Helper()
	ctx, directory := context.Background(), t.TempDir()
	source, output := filepath.Join(directory, "disc.bin"), filepath.Join(directory, "disc.chd")
	if err := os.WriteFile(source, image, 0o600); err != nil {
		t.Fatal(err)
	}
	var err error
	if cue == "" {
		_, err = chdman.CreateDVD(ctx, source, output, chdman.CreateOptions{Codecs: codecs})
	} else {
		sheet := filepath.Join(directory, "disc.cue")
		if err := os.WriteFile(sheet, []byte(cue), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err = chdman.CreateCD(ctx, sheet, output, chdman.CreateOptions{Codecs: codecs})
	}
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	return content
}

// indexCHD stores and indexes a CHD, and returns it as recorded.
func indexCHD(t *testing.T, service *discs.Service, repositories *persistence.Repositories, files *storage.Filesystem, content []byte) romdomain.ROMFile {
	t.Helper()
	file := storeFile(t, repositories, files, content)
	if err := service.Index(context.Background(), file, "disc"); err != nil {
		t.Fatal(err)
	}
	return findFile(t, repositories, file.ID)
}

func findFile(t *testing.T, repositories *persistence.Repositories, id string) romdomain.ROMFile {
	t.Helper()
	file, err := repositories.FindROMFileByID(context.Background(), id)
	if err != nil || file == nil {
		t.Fatalf("file %s = %+v, %v", id, file, err)
	}
	return *file
}

func storedCHD(t *testing.T, files *storage.Filesystem, file romdomain.ROMFile) (*chd.Reader, []byte) {
	t.Helper()
	content, err := files.Read(context.Background(), file.StoragePath)
	if err != nil {
		t.Fatal(err)
	}
	reader, err := chd.Open(bytes.NewReader(content), int64(len(content)))
	if err != nil {
		t.Fatal(err)
	}
	return reader, content
}

func TestRecompress(t *testing.T) {
	ctx := context.Background()
	for _, test := range []struct {
		name, strong string
		chd          []byte
		format       romdomain.FileFormat
	}{
		{"dvd with zstd", "lzma", weakCHD(t, bigISO(), "", "zstd"), romdomain.FormatDVD},
		{"cd with deflate", "cdlz", weakCHD(t, rawTrack(bigISO()), rawSheet, "cdzl"), romdomain.FormatCHD},
		{"uncompressed cd", "cdlz", weakCHD(t, rawTrack(bigISO()), rawSheet, "none"), romdomain.FormatCHD},
	} {
		t.Run(test.name, func(t *testing.T) {
			service, repositories, files := compressionFixture(t, discimage.NewCompressor())
			before := indexCHD(t, service, repositories, files, test.chd)
			oldReader, _ := storedCHD(t, files, before)
			if before.Format != test.format || service.CanCompressFile(ctx, before) || !service.CanRecompressFile(ctx, before) {
				t.Fatalf("%s: offered compression %t, recompression %t", before.Format, service.CanCompressFile(ctx, before), service.CanRecompressFile(ctx, before))
			}
			if err := service.RequestCompression(ctx, before); err != nil {
				t.Fatal(err)
			}
			if done, err := service.CompressPending(ctx); done != 1 || err != nil {
				t.Fatalf("compressed %d, %v", done, err)
			}
			after := findFile(t, repositories, before.ID)
			if after.Size >= before.Size || after.Format != before.Format || *after.DiscIdentity != *before.DiscIdentity || after.CompressRequested || after.CompressFailedReason != nil {
				t.Fatalf("before %+v\nafter %+v", before, after)
			}
			newReader, _ := storedCHD(t, files, after)
			if !slices.Contains(newReader.Info().Codecs, test.strong) || newReader.Info().LogicalBytes != oldReader.Info().LogicalBytes {
				t.Fatalf("new CHD = %+v", newReader.Info())
			}
			if service.CanRecompressFile(ctx, after) {
				t.Error("a recompressed CHD is offered again")
			}
		})
	}
}

func TestRecompressKeepsWhatItCannotImprove(t *testing.T) {
	ctx := context.Background()
	// Random data does not compress: whatever the codec, the CHD stays about the same size.
	noise := make([]byte, 60*romdomain.ISOSectorBytes)
	state := uint32(1)
	for index := range noise {
		state = state*1664525 + 1013904223
		noise[index] = byte(state >> 24)
	}
	for name, test := range map[string]struct {
		chd    []byte
		reason string
	}{
		"not smaller": {weakCHD(t, noise, "", "zlib", "flac", "huff"), "does not make it smaller"},
		"damaged":     {damageHash(weakCHD(t, bigISO(), "", "zstd")), "does not match its own hash"},
	} {
		t.Run(name, func(t *testing.T) {
			service, repositories, files := compressionFixture(t, discimage.NewCompressor())
			before := indexCHD(t, service, repositories, files, test.chd)
			if err := service.RequestCompression(ctx, before); err != nil {
				t.Fatal(err)
			}
			if done, err := service.CompressPending(ctx); done != 0 || err != nil {
				t.Fatalf("compressed %d, %v", done, err)
			}
			after := findFile(t, repositories, before.ID)
			if after.StoragePath != before.StoragePath || after.CompressRequested || after.CompressFailedReason == nil || !strings.Contains(*after.CompressFailedReason, test.reason) {
				t.Fatalf("after = %+v, reason %v", after, after.CompressFailedReason)
			}
			if _, content := storedCHD(t, files, after); !bytes.Equal(content, test.chd) {
				t.Error("the stored CHD changed")
			}
		})
	}
}

// damageHash changes the raw SHA-1 stored in a version 5 CHD's header.
func damageHash(content []byte) []byte {
	const rawSHA1 = 64
	content[rawSHA1] ^= 0xff
	return content
}

func TestRecompressIsNotOffered(t *testing.T) {
	ctx := context.Background()
	fixture := func(name string) []byte {
		content, err := os.ReadFile(filepath.Join(chdFixtures, "chd", name))
		if err != nil {
			t.Fatal(err)
		}
		return content
	}
	for name, content := range map[string][]byte{
		"already LZMA": fixture("cd-cdlz.chd"), "GD-ROM": fixture("gd.chd"), "no disc": fixture("raw-zstd.chd"),
		"no CHD": []byte("a cartridge"),
	} {
		service, repositories, files := compressionFixture(t, discimage.NewCompressor())
		file := indexCHD(t, service, repositories, files, content)
		if service.CanRecompressFile(ctx, file) {
			t.Errorf("%s is offered recompression", name)
		}
		if err := service.RequestCompression(ctx, file); err == nil {
			t.Errorf("%s was queued", name)
		}
	}
	// A compressor that only makes CDs offers nothing.
	service, repositories, files := compressionFixture(t, compressorFunc(func(context.Context, string, string, func(uint64, uint64)) error { return nil }))
	if service.CanRecompressFile(ctx, indexCHD(t, service, repositories, files, fixture("cd-cdzs.chd"))) {
		t.Error("offered by a compressor that cannot recompress")
	}
}
