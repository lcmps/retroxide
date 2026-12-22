package discs

import (
	"context"
	"log/slog"
)

// release deletes the stored files a disc's new content replaced, unless something still refers
// to them: a sheet kept for downloads, another ROM's file, or an upload of the same content since.
// It is done straight away, so the space is free for the next disc to compress; a file it cannot
// delete is left for the storage sweep.
func (service *Service) release(ctx context.Context, paths ...string) {
	ctx = context.WithoutCancel(ctx)
	referenced, err := service.repository.ReferencedStoragePaths(ctx, paths)
	if err != nil {
		slog.WarnContext(ctx, "could not check replaced files; the storage sweep will remove them", "error", err)
		return
	}
	for _, path := range paths {
		if path == "" || referenced[path] {
			continue
		}
		referenced[path] = true // each once
		if err := service.storage.Delete(ctx, path); err != nil {
			slog.WarnContext(ctx, "could not delete a replaced file; the storage sweep will remove it", "path", path, "error", err)
		}
	}
}
