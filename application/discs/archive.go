package discs

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"iter"
	"path"
	"strings"
	"time"

	"github.com/klauspost/compress/flate"

	"github.com/lcmps/retroxide/application/fault"
	romdomain "github.com/lcmps/retroxide/domain/rom"
)

// zipWriter writes the entries of a download zip: Deflate at the default level, stored for
// formats that are compressed already, every entry stamped with one modification time.
type zipWriter struct {
	archive  *zip.Writer
	modified time.Time
}

func newZipWriter(out io.Writer) *zipWriter {
	archive := zip.NewWriter(out)
	archive.RegisterCompressor(zip.Deflate, func(w io.Writer) (io.WriteCloser, error) {
		return flate.NewWriter(w, flate.DefaultCompression)
	})
	return &zipWriter{archive: archive, modified: time.Now()}
}

// zipMethod stores the disc formats that are compressed already, and deflates the rest.
func zipMethod(name string) uint16 {
	switch strings.ToLower(path.Ext(name)) {
	case ".chd", ".cso", ".rvz", ".pbp":
		return zip.Store
	}
	return zip.Deflate
}

// safeEntryName reports whether name is a relative zip path with forward slashes and no empty,
// "." or ".." segment, so extracting it cannot leave the folder it is extracted into.
func safeEntryName(name string) bool {
	if name == "" || strings.HasPrefix(name, "/") || strings.Contains(name, "\\") {
		return false
	}
	for segment := range strings.SplitSeq(name, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return false
		}
	}
	return true
}

func (writer *zipWriter) add(name string, size int64, write func(io.Writer) error) error {
	if !safeEntryName(name) {
		return fault.Validation(fmt.Sprintf("cannot put %q in a zip", name))
	}
	header := &zip.FileHeader{Name: name, Method: zipMethod(name), Modified: writer.modified}
	header.SetMode(0o644)
	if size >= 0 {
		header.UncompressedSize64 = uint64(size)
	}
	entry, err := writer.archive.CreateHeader(header)
	if err != nil {
		return err
	}
	return write(entry)
}

func (writer *zipWriter) close() error { return writer.archive.Close() }

// Archive writes a disc as a zip of its sheet and track files, named after base. A disc
// uploaded as a sheet and tracks comes back exactly as uploaded (its sheet, its file names,
// tracks that shared a file joined again), rebuilt from its CHD if it was compressed since; a
// disc uploaded as a CHD gets the sheet and files chdman extractcd would write.
func (service *Service) Archive(ctx context.Context, romFile romdomain.ROMFile, base string, out io.Writer) error {
	if romFile.Format != romdomain.FormatCHD && romFile.Format != romdomain.FormatTracks {
		return fault.Validation("this ROM is not a disc")
	}
	archive := newZipWriter(out)
	if err := service.writeDisc(ctx, romFile, base, archive.add); err != nil {
		return err
	}
	return archive.close()
}

// ArchiveDiscs writes every disc of a title in one zip, with a playlist, title.m3u, as its last
// entry. A disc kept as tracks goes in a folder named after it, since track names can repeat
// between discs; any other disc is one file, copied from storage as it is.
func (service *Service) ArchiveDiscs(ctx context.Context, title string, discs []romdomain.ArchiveDisc, out io.Writer) error {
	archive := newZipWriter(out)
	if err := service.writeDiscs(ctx, archive, "", title, discs); err != nil {
		return err
	}
	return archive.close()
}

// ArchiveTitles writes many titles in one zip, as they come, each in its folder: a title of one
// disc as one file (or, kept as tracks, a folder of them), a title of several discs as a folder
// of its discs and a playlist. A name already used in a folder, ignoring case, gets " (2)",
// " (3)" and so on. note, when it returns text, adds a file at the archive's root last.
func (service *Service) ArchiveTitles(ctx context.Context, titles iter.Seq2[romdomain.ArchiveTitle, error], note func() (name, text string), out io.Writer) error {
	archive := newZipWriter(out)
	used := map[string]bool{}
	for title, err := range titles {
		if err != nil {
			return err
		}
		folder := entrySegment(title.Folder, "Other")
		name := uniqueEntryName(used, folder, entrySegment(title.Name, "ROM"))
		switch len(title.Discs) {
		case 0:
			continue
		case 1:
			disc := title.Discs[0]
			disc.Name = name
			if _, err := service.writeArchiveDisc(ctx, archive, folder+"/", disc); err != nil {
				return err
			}
		default:
			if err := service.writeDiscs(ctx, archive, folder+"/"+name+"/", name, title.Discs); err != nil {
				return err
			}
		}
	}
	if note != nil {
		if name, text := note(); text != "" {
			if err := archive.add(name, int64(len(text)), func(w io.Writer) error {
				_, err := io.WriteString(w, text)
				return err
			}); err != nil {
				return err
			}
		}
	}
	return archive.close()
}

// entrySegment makes name usable as one segment of a zip path, or returns fallback.
func entrySegment(name, fallback string) string {
	name = strings.TrimSpace(strings.NewReplacer("/", " ", "\\", " ").Replace(name))
	if name == "" || name == "." || name == ".." {
		return fallback
	}
	return name
}

// uniqueEntryName returns name, numbered if folder already has it, and marks it used.
func uniqueEntryName(used map[string]bool, folder, name string) string {
	candidate := name
	for number := 2; used[strings.ToLower(folder+"/"+candidate)]; number++ {
		candidate = fmt.Sprintf("%s (%d)", name, number)
	}
	used[strings.ToLower(folder+"/"+candidate)] = true
	return candidate
}

// writeDiscs adds a title's discs under prefix, then a playlist of them, title.m3u, beside them.
func (service *Service) writeDiscs(ctx context.Context, archive *zipWriter, prefix, title string, discs []romdomain.ArchiveDisc) error {
	var playlist strings.Builder
	for _, disc := range discs {
		line, err := service.writeArchiveDisc(ctx, archive, prefix, disc)
		if err != nil {
			return err
		}
		playlist.WriteString(line)
		playlist.WriteByte('\n')
	}
	text := playlist.String()
	return archive.add(prefix+title+".m3u", int64(len(text)), func(w io.Writer) error {
		_, err := io.WriteString(w, text)
		return err
	})
}

// writeArchiveDisc adds one disc under prefix and returns the path, relative to prefix, a playlist
// names it by: a disc kept as tracks is a folder named after it, and its sheet is that path.
func (service *Service) writeArchiveDisc(ctx context.Context, archive *zipWriter, prefix string, disc romdomain.ArchiveDisc) (string, error) {
	if !disc.AsTracks {
		extension := path.Ext(disc.Filename)
		if disc.ROMFile.Format == romdomain.FormatCHD || disc.ROMFile.Format == romdomain.FormatDVD {
			extension = ".chd" // stored as a CHD, though perhaps uploaded as an ISO
		}
		line := disc.Name + extension
		return line, service.copyStored(ctx, disc.ROMFile, prefix+line, archive.add)
	}
	var line string
	add := func(name string, size int64, write func(io.Writer) error) error {
		entry := disc.Name + "/" + name
		if ext := strings.ToLower(path.Ext(name)); line == "" && (ext == ".cue" || ext == ".gdi") {
			line = entry
		}
		return archive.add(prefix+entry, size, write)
	}
	if err := service.writeDisc(ctx, disc.ROMFile, disc.Name, add); err != nil {
		return "", err
	}
	if line == "" {
		return "", fault.Internal(fmt.Errorf("disc %q has no sheet", disc.Name))
	}
	return line, nil
}

// copyStored adds a disc's stored file as one entry.
func (service *Service) copyStored(ctx context.Context, romFile romdomain.ROMFile, name string, add AddFile) error {
	content, err := service.storage.Open(ctx, romFile.StoragePath)
	if err != nil {
		return err
	}
	defer content.Close()
	return add(name, content.Size, func(w io.Writer) error {
		_, err := io.Copy(w, content)
		return err
	})
}

// writeDisc adds a disc's sheet and track files, named after base, through add.
func (service *Service) writeDisc(ctx context.Context, romFile romdomain.ROMFile, base string, add AddFile) error {
	if romFile.Format != romdomain.FormatCHD && romFile.Format != romdomain.FormatTracks {
		return fault.Validation("this ROM is not a disc")
	}
	var chd io.ReaderAt
	var chdSize int64
	if romFile.Format == romdomain.FormatCHD {
		content, err := service.storage.Open(ctx, romFile.StoragePath)
		if err != nil {
			return err
		}
		defer content.Close()
		if chd, err = readerAt(content); err != nil {
			return err
		}
		chdSize = content.Size
		if romFile.SheetPath == nil {
			return service.images.Extract(ctx, chd, chdSize, base, add)
		}
	}

	sheet, err := service.storage.Read(ctx, sheetPath(romFile))
	if err != nil {
		return err
	}
	extension := ".cue"
	if sheetKindOf(sheet) == SheetGDI {
		extension = ".gdi"
	}
	if err := add(base+extension, int64(len(sheet)), func(writer io.Writer) error {
		_, err := writer.Write(sheet)
		return err
	}); err != nil {
		return err
	}
	tracks, err := service.repository.FindDiscTracks(ctx, romFile.ID)
	if err != nil {
		return err
	}
	// Tracks are in order, so tracks that shared an uploaded file are consecutive.
	for start := 0; start < len(tracks); {
		end, size := start, int64(0)
		for end < len(tracks) && tracks[end].Filename == tracks[start].Filename {
			size += tracks[end].Size
			end++
		}
		group := tracks[start:end]
		if err := add(group[0].Filename, size, func(writer io.Writer) error {
			for _, track := range group {
				if err := service.writeTrack(ctx, chd, chdSize, track, writer); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return err
		}
		start = end
	}
	return nil
}

// writeTrack writes a track's file: rebuilt from the CHD when there is one, else as stored.
func (service *Service) writeTrack(ctx context.Context, chd io.ReaderAt, chdSize int64, track romdomain.DiscTrack, out io.Writer) error {
	if chd != nil {
		return service.images.WriteTrack(ctx, chd, chdSize, track.Number, out)
	}
	if track.StoragePath == nil {
		return fault.Internal(fmt.Errorf("track %d has no stored file", track.Number))
	}
	content, err := service.storage.Open(ctx, *track.StoragePath)
	if err != nil {
		return err
	}
	defer content.Close()
	_, err = io.Copy(out, content)
	return err
}
