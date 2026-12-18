# Retroxide

Retroxide is a Go backend and SvelteKit frontend maintained in one repository and shipped as a single self-contained binary: the frontend is built as static files and embedded into the Go executable, which serves the web interface and the API on one port.

## Layout

- `main.go`: Go backend entry point
- `domain/`: entities, value objects, identity, and invariant checks
- `application/`: use cases, DTOs, dependency interfaces, workers, and application errors
- `infrastructure/`: GORM repositories, filesystem storage, hashing, tokens, configuration, scraping, and audit logging
- `interface/http/`: Gin routing, middleware, presenters, and embedded locale catalogs
- `interface/web/`: embedded frontend build (`dist/`, generated) and its static file server
- `factory/`: explicit factories for configuration, repositories, storage, services, routing, and application assembly
- `bootstrap/`: HTTP/worker lifecycle, signals, and shutdown
- `frontend/`: SvelteKit 3, Svelte 5, Vite, TypeScript, and Vitest frontend

## Backend Architecture

Domain packages depend only on domain packages and the standard library.
Application use cases consume domain types and define the interfaces implemented
by infrastructure. HTTP adapts requests to application use cases. Concrete
dependencies are constructed only at the composition boundary in `factory/`,
using ordinary typed constructors without a DI framework or global registry.

`bootstrap.Build` delegates to `factory.NewApplication`, which opens one database,
shares repositories between HTTP services and workers, seeds the configured admin,
and builds the router. Failed construction closes the database; after successful
construction, bootstrap owns runtime startup and shutdown. Tests in `factory/`
enforce dependency direction and cover assembly and failure cleanup.

## Building and Running

Requirements: Go 1.27+ and Node.js/npm compatible with `frontend/package-lock.json`. No C compiler is needed: SQLite uses a pure-Go driver and all builds run with `CGO_ENABLED=0`.

```sh
make build          # installs frontend deps if needed, builds the frontend, then bin/retroxide
./bin/retroxide     # serves the web interface and API on http://localhost:3000
make release        # cross-compiles bin/retroxide-<os>-<arch> for Linux, macOS, and Windows
```

The binary needs no other files. On first run it opens the setup wizard; the database, ROM storage, and config file it creates live outside the binary. Paths outside `/api` serve the web app (client routes fall back to `index.html`); fingerprinted assets are cached for a year, `index.html` is revalidated on every load, and pre-compressed Brotli/gzip files are served when the browser accepts them. Building the backend without the frontend (`make backend-build`, `go build`) still works and serves a notice in place of the web interface.

The binary serves plain HTTP. To expose it beyond a trusted network, put it behind a TLS-terminating reverse proxy such as Caddy or nginx.

`docker compose up` builds the same single binary in a multi-stage image (Node for the frontend, then Go) and serves everything on port 3000.

## Development

For live reload, run the backend and the Vite dev server side by side.

### First-run setup

If `RETROXIDE_JWT_SECRET` is not set in the environment or config file, the backend starts in setup mode and the frontend redirects to `/setup`. The wizard configures the database (SQLite, or MySQL with a connection test), the ROM storage folder, and the administrator account. It generates a JWT secret, verifies the database, writes the configuration to `RETROXIDE_CONFIG_FILE` (default `./.env`, mode `0600`), and switches to the full application without a restart. Admin credentials are used once for seeding and are not saved. Fields already set through environment variables are shown read-only.

Setup endpoints require no authentication and are available only until the configuration is saved; complete setup before exposing the server to untrusted networks.

The backend requires `RETROXIDE_JWT_SECRET` with at least 32 characters, which the setup wizard generates. The development `.env` placeholder is not accepted in production. To provide your own instead, set a random value, for example:

```sh
export RETROXIDE_JWT_SECRET="$(openssl rand -base64 48)"
```

Access tokens last one hour (`RETROXIDE_JWT_ACCESS_EXPIRY_SECS`) and refresh tokens seven days (`RETROXIDE_JWT_REFRESH_EXPIRY_SECS`). Every request re-checks the token against the user record (kept in memory for up to ten seconds, and dropped at once when the user logs out, is changed, or is deleted), so logging out ends all of that user's sessions immediately and role changes apply on the next request. The web app keeps a session for its tab only, unless *Keep me signed in* is ticked when signing in; then it is kept in the browser until it expires or the user logs out.

Uploads are limited to 64 MB by default. Set `RETROXIDE_MAX_UPLOAD_SIZE` in megabytes to change it, for example `RETROXIDE_MAX_UPLOAD_SIZE=4096MB` for 4 GB ROMs (a bare number also means megabytes, and `GB` works too). The older `RETROXIDE_MAX_UPLOAD_BYTES` is still read when the new setting is absent.

ROM files and images are stored under `RETROXIDE_STORAGE_ROOT` by their SHA-256, in 256 subfolders named after the first two hex digits (`4d/4d8e…`), which keeps lookups fast on filesystems that search large folders slowly, such as exFAT USB drives. The database records these keys, not absolute paths, so the storage folder can be moved: point `RETROXIDE_STORAGE_ROOT` at the new location. On first start after upgrading, files stored by earlier versions move into the subfolders automatically (and are found by name if the folder moved since); the log reports how many moved and any that are missing. Uploads are flushed to disk before they count as stored, so a power cut cannot leave a truncated ROM behind; uploads abandoned by a crash are removed on the next start. An upload that would leave less than 256 MB free is refused before any of it is written, with a clear message.

While a large file uploads, the browser also computes its SHA-256; hashing is far faster than any home connection, so a ROM the library already has is refused after its first parts instead of after the whole file. Files of 16 MB or more are uploaded in 8 MB parts that survive a dropped connection: the upload page retries a failed part with growing waits (waiting for the browser to come back online), and choosing the same file again, even after reloading the page or restarting the server, continues where it stopped. The space for the whole file is reserved when the upload starts. Partial uploads idle for 24 hours are abandoned and their space freed. The API is `POST /api/v1/upload/session` (`filename`, `size`, optional `mime_type`), then `PATCH /api/v1/upload/session/{id}` with each part's raw bytes and an `Upload-Offset` header giving where it starts (at most 64 MB per part), with `GET` to ask how much has arrived and `DELETE` to abandon it. The response to the last part carries the `upload_id`, as a single-request upload does.

On Linux, uploads reserve their disk space before writing (so the file is not fragmented and a full disk is reported at once), and ROMs of 32 MB or more are dropped from the operating system's memory cache once written or downloaded, so on a small board a large ROM never pushes the database out of memory. Every six hours the server removes stored files nothing references any more, such as a replaced cover and its thumbnail; files are only ever removed after the database no longer records them. The same round makes any missing cover thumbnails and, on SQLite, refreshes the query planner's statistics (`PRAGMA optimize`).

### More storage

The library can grow past one disk. Under **Storage** on the Profile & settings page, administrators see how much room is left for new files, a bar for each storage showing what fills it (ROMs, covers and screenshots, other files, free space, and the space kept free), the 90-day trend of used and total space, and the ten platforms taking the most room.

To add a disk or a network share, mount it on the server first (NFS, SMB or sshfs all work; Retroxide only sees a folder), then choose **Add storage** and give the folder's full path. The folder must be empty, on a different disk from the other storage, and writable. Retroxide writes a small `.retroxide-volume` file into it: if the share is ever not mounted, the folder is missing that file, so the storage is shown as offline instead of filling the empty mount point on the system disk. Files on an offline storage can't be downloaded (the API answers `503 storage_offline`) until it is back; everything else keeps working, and new files go to the other storage. Going offline and coming back are recorded in the audit log and can be sent as notifications.

New files go to the first storage in the list that has room, then the next, so the order can be changed with the arrows. Each storage keeps some space free (10 GB unless changed; the main storage also keeps 256 MB for the system). **Empty** moves every file off a storage onto the others, checking each copy against its SHA-256 before deleting the original; it waits if the others run out of room, and the page shows how far it has got. Once a storage is empty it can be removed. Its folder and marker are left in place, so adding the same folder again later brings it back. The main storage, `RETROXIDE_STORAGE_ROOT`, can be emptied but not removed.

Each storage is measured every 15 minutes, or within a minute of files being added to or removed from it, and its size is saved once a day for the trend. Monitoring gets `retroxide_storage_volume_online{volume}` and `retroxide_storage_bytes{volume,kind}`. The API is under `/api/v1/storage`, for administrators only.

### Discs (CHD, CUE/BIN, GDI)

CD and GD-ROM images are understood track by track. Disc databases (Redump, which libretro and Hasheous use) list the hashes of each *track file*, not of a CHD, so Retroxide records every track's size and SHA-1, MD5, CRC32, and SHA-256 and identifies the disc by its first data track. A built-in reader (pure Go, no external tools) reads CHD v5 images with every codec chdman writes (CD LZMA, deflate, FLAC, and zstd; LZMA, zlib, Huffman, FLAC, and zstd for other images) and rebuilds track files byte for byte as `chdman extractcd` does; the ROM page lists the tracks with their hashes.

- **Uploading a CHD** indexes its tracks automatically. CHDs already in the library are indexed in the background after upgrading.
- **Uploading CUE/BIN or GDI**: select the `.cue` (or `.gdi`) together with its track files; the upload page groups them into one disc, reports missing tracks before anything is sent, and uploads each file resumably. The sheet is kept exactly as uploaded, and each track remembers its file, so a single `.bin` holding several tracks is stored per track but downloads as the one file it was.
- **The same disc is recognized in any form**: a CHD and a CUE/BIN set of the same disc count as one, however the CHD was compressed, so uploading it again is refused.
- **Compression is optional and built in**: tick *Compress discs to CHD* when uploading, or press *Compress to CHD* on a disc's ROM page later. Nothing has to be installed, in the Docker image or anywhere else: it uses the pure Go [chdman-go](https://github.com/lcmps/chdman-go) library. It applies to CD discs uploaded as CUE/BIN and to ISO images; GD-ROM discs, as GDI files or as Redump's Dreamcast CUE sheets, stay as uploaded (GD-ROM CHDs can still be uploaded, read, and downloaded). Compression runs in the background, one disc at a time, leaving one CPU core free, and the CHD replaces the track files only after reading it back reproduces every track's exact hashes. The uploaded sheet is kept beside the CHD, so the disc still downloads exactly as uploaded. It runs inside the server process and needs a few hundred MB of extra memory while a disc compresses. Leave room for that under a container memory limit: if the server is killed mid-compression, it tries the same disc again after restarting. `RETROXIDE_COMPRESS_DISCS=true` ticks the upload option by default (it is off by default).
- **ISO images become a CD or a DVD CHD**, as emulators expect: a PlayStation ISO becomes a CD CHD (one MODE1/2048 track, as `chdman createcd` makes it); a PlayStation 2 ISO becomes a DVD CHD (as `chdman createdvd` makes it) when it has a UDF file system, as every PlayStation 2 DVD was mastered with, or is larger than an 80-minute CD holds, and a CD CHD otherwise, since some PlayStation 2 games shipped on CD; a PSP ISO always becomes a DVD CHD, the only kind PPSSPP reads. Other ISOs are judged as PlayStation 2 ones, and so is an ISO labelled PlayStation that has UDF or is too large for a CD, since an `.iso` is labelled so until it is identified. A file counts as an ISO image when it is whole 2048-byte sectors with an ISO 9660 or UDF volume descriptor at sector 16. The CHD keeps the ISO's hashes as its one track, so the disc is still identified, scraped, and recognized as the same disc by the ISO's hashes; it downloads as the `.iso` it was uploaded as, rebuilt byte for byte, or as the CHD. Uploaded DVD CHDs are recognized too, and recorded with the hashes of the ISO they hold.
- **Choosing the download format**: the ROM page lists every format a ROM downloads in, the one it was uploaded in first. A cartridge or other single file downloads as it was uploaded (`.sfc`, `.gba`...). A disc downloads as its CHD, or as a zip of its CUE/BIN (or GDI) sheet and track files, rebuilt from the CHD when it is stored as one; a disc with a single MODE1 data track can also download as an `.iso` (discs with audio tracks or MODE2 data, such as PlayStation's, are not offered as ISO, which would lose that data). The API takes the format as `GET /api/v1/rom/{id}/download?format=chd|tracks|iso|file`, and the ROM's details list the formats under `downloads`.

#### Multi-disc titles

- **Grouping by filename**: discs of one game upload as one title. Retroxide reads `(Disc N)`, `(CD N)`, `(DVD N)`, `[Disc N]`, `Disc N of M`, `Game - Disc 2` and `Game_disc2` from the filename. Discs join only when they have the same uploader, the same disc-format platform, and every other filename tag identical, so regions and revisions stay separate titles.
- **What starts a separate title**: a file that claims a disc number the title already has becomes a title of its own.
- **Manual fixes**: in edit mode on the ROM page you can merge titles (refused across known regions, platforms or owners), make a disc a separate title, move a disc up or down within its title, and remove a disc. ROMs from before this feature stay one-disc titles; merge them by hand.
- **Download all**: a title with several discs offers one zip, with Deflate for most files and CHD, CSO, RVZ and PBP stored as they are, plus one `.m3u` playlist. The server builds it as it sends, so it can't be resumed.
- **Upload size**: DVD images are large. Raise `RETROXIDE_MAX_UPLOAD_SIZE` (default 64 MB) before uploading them.

Multi-file disc uploads use upload sessions with `"part": true` for each track file (the last part's response carries a `part_id`), then `POST /api/v1/upload/disc` with `sheet_name`, the `sheet` text, the `parts`, and optionally `"compress": true`. `GET /api/v1/upload/options` says whether compression is available, and `POST /api/v1/rom/{id}/compress` asks for a stored disc to be compressed. While it runs, the ROM's details carry `disc.compression_percent`: how far along it is, and 100 while the result is being checked. It is absent while the disc waits its turn. Multi-disc titles add `discs` to the ROM's details and `disc_count` to the list's summaries. `download`, `download-link` and `compress` take `disc=N` to pick a disc, and `download` takes `format=all` for the zip of every disc. Titles are fixed with `POST /api/v1/rom/{id}/merge`, `POST /api/v1/rom/{id}/discs/{n}/split`, `PUT /api/v1/rom/{id}/discs/order` and `DELETE /api/v1/rom/{id}/discs/{n}?rom_file_id=`.

### Verification

Every ROM file is checked against a DAT, a list of known good dumps for its platform, right after it is identified and again whenever its platform's DAT changes or a disc is compressed. Retroxide downloads libretro's DAT for each platform it holds ROMs for (No-Intro for cartridges, Redump for discs) and checks for newer ones with the periodic maintenance. An administrator can upload a No-Intro or Redump DAT (`.dat`, `.xml`, or a `.zip` holding one; at most 128 MB) under **DAT files** on the Collection page: the platform is told from the DAT's name, or chosen if it can't be. An uploaded DAT is used instead of libretro's for its platform; deleting it goes back to libretro's. Set `RETROXIDE_DAT_DOWNLOAD=false` to never download DATs, and only uploaded ones are used. Imports run in the background, and a failed one keeps its reason.

A file matches a DAT entry by SHA-1, then by CRC32 and size. For platforms whose dumps carry a header (NES, Famicom Disk System, SNES copier dumps, Atari 7800, Atari Lynx), the header is skipped as well, so headered and headerless dumps both match. Each file ends up with one status:

| Status | Meaning |
|---|---|
| `verified` | it matches a known dump |
| `mismatch` | some of a disc's tracks match a dump and others don't |
| `unknown` | it is not in the DAT: a hack, translation, bad dump, or a game the DAT lacks |
| `no_dat` | its platform has no DAT yet |
| `unsupported` | it is stored compressed (CSO, RVZ, PBP, WBFS, or a zip or 7z archive), so its contents can't be compared |

The DATs also identify uploads. A file is checked as part of being identified, before its metadata is fetched. If it matches its platform's DAT, the ROM is named after the DAT's game: the title without its tags, and the DAT's regions. If its platform's DAT doesn't know it, every other platform's DAT is searched by SHA-1 (a disc by its first data track), and when exactly one platform's DAT knows the file, the ROM moves to that platform and is named the same way. So an `.iso` or `.chd` lands on PlayStation 2, Saturn or Xbox 360 at once, instead of on PlayStation until a metadata service says otherwise. This happens only to a ROM still named from its filename; one edited by hand or named by a metadata fetch is left alone. A ROM named this way is marked `identified_by: "dat"`, and a later metadata fetch only fills in what is missing. Files already in the library when DAT checks arrived are checked by the background maintenance (shortly after the server starts, then every 6 hours). Fetching a ROM's metadata, on its page or in bulk, also checks its file against the DAT again unless it is already verified, and keeps that result even when the metadata services find nothing.

Metadata services report some platforms by name, such as "Xbox 360" or "Sega Mega Drive", and older versions stored such a name as the ROM's platform, so those ROMs were listed and counted apart from the platform's others and never checked against its DAT. The periodic maintenance moves ROMs whose stored platform is a name the platform list knows onto that platform, checks their files against its DAT, and records the move in the audit log (`rom.platforms_moved`). A name the platform list doesn't know is left as it is.

The DAT's own tags on the matched game are kept as flags: `bad` (a known bad dump), `unlicensed`, `aftermarket`, `pirate`, `prototype`, `beta`, `demo`, `sample` and `hack`. A file that turns out to be a known bad dump, or a `mismatch`, is recorded in the audit log as `rom.bad_dump` (once, not each time it is checked again) and can be sent as a notification.

For discs, libretro's Redump DATs list only each game's first track, so under them a disc is verified when its data track matches, and the page says **Data track verified**. An uploaded Redump DAT lists every track, and then every track must match and the disc must have no more tracks than the dump. A CHD is checked by the tracks it holds.

The ROM page shows the result, the DAT game it matched, and which DAT and version it was checked against; a title of several discs shows each disc's. **Use the DAT name** opens the editor with the DAT's name for the game, without its tags, as the title; nothing changes until you save. The library can be filtered by verification, and each cover carries a mark in its top-left corner: ✓ verified, ! a mismatch, ? not in the DAT (other results show none). Each user can turn the marks off under **Verification badges on covers** on the Profile & settings page; the choice is saved to their account (`cover_badges` on `PATCH /api/v1/me`).

The **Collection** page shows, for each platform with a DAT, how many of the DAT's titles you own, and lists the missing ones. Administrators see the whole library; everyone else sees their own uploads. A title is owned when every one of its games (each disc, for a game on several) has a verified file that isn't a bad dump; versions of a game are separate titles. Games flagged as unlicensed, pirate, prototype, beta, demo, sample, hack or bad are left out unless ticked under **Also count**, and the list can be narrowed to a region. **Export CSV** saves the whole missing list, as filtered and searched, for a shopping list or a spreadsheet; cells that would start a formula are prefixed with `'`.

The API is `GET /api/v1/dat/completeness` and `GET /api/v1/dat/missing?platform=` (with `region`, `include` as a comma-separated list of flags, `q`, `limit` up to 200 and `cursor`) and `GET /api/v1/dat/missing.csv?platform=` (the same filters and `q`; the whole list, up to 50,000 titles, one row per title with its games, regions and flags joined by `; `, and the DAT's name and version), for signed-in users, and `GET /api/v1/dat`, `POST /api/v1/dat` (multipart, with an optional `platform` part before the `file` part; `422 platform_required` when it can't be told), `POST /api/v1/dat/refresh` and `DELETE /api/v1/dat/{id}`, for administrators. API client tokens are refused all of them. ROM details carry `verification` (`status`, `dat_game`, `flags`, `dat`), each disc its own, and the list's summaries a `verification` status; `GET /api/v1/rom?verification=` takes a status or `flagged`. Monitoring gets `retroxide_dat_files{source}` and `retroxide_rom_files_by_dat_status{status}`.

Covers are kept at full size for the ROM page, plus a 256-pixel copy (typically 15–30 KB instead of up to a few MB) for the library grid, made when the cover is scraped or uploaded. Covers stored by earlier versions get theirs from the periodic maintenance, or the first time the library shows them. Image URLs in API responses carry a signed `token` tied to the requester and the ROM, so the web app shows covers with plain `<img>` tags; a URL stays the same for a day (so the browser caches it) and works until the end of the next day, and access is checked again when the image is served. Bearer tokens still work on image routes. Images and downloads are streamed from disk; on Linux, downloads are sent by the kernel (`sendfile`) without passing through the application.

Uploads are identified by `RETROXIDE_WORKER_COUNT` background workers (default 1), and each new ROM is then scraped for metadata and artwork by `RETROXIDE_SCRAPE_WORKER_COUNT` separate workers (default 2), so slow metadata services never delay identification.

**Bulk actions:** press **Select** in the library to act on many ROMs at once. In selection mode a click picks a cover instead of opening it, shift-click picks a range, and **Select all matching** takes every ROM the current search and platform match (you can then unpick some). Escape or **Done** leaves selection mode, and changing the search starts a new selection. One action covers at most 5,000 ROMs. Each action first shows what the selection covers, then reports how many ROMs it was done for and why any were skipped:
- **Download zip**: one zip with a folder per platform. Each ROM is in the format it downloads in on its own, and a title of several discs gets its own folder with an `.m3u` playlist. Entries with the same name are numbered (`Mario.nes`, `Mario (2).nes`), and selected ROMs that are gone are listed in `SKIPPED.txt`. The zip streams as it is built, so a large one starts at once.
- **Add to library…**: adds the selection to a library you pick; ROMs already in it are left as they are. In a library's view, **Remove from this library** takes ROMs out of it (they stay in the catalog).
- **Fetch metadata**: fills in missing details and artwork, as on the ROM page. The fetches are queued in the background, on the same workers as new uploads' fetches, and administrators can follow them on the Jobs page under Metadata. A ROM that already has one waiting is skipped.
- **Use DAT names**: renames each ROM verified against its DAT after the game it matched, without the DAT's tags, as **Use the DAT name** on the ROM page does but saved at once. An empty region or version is filled in from the DAT; one you set is kept. ROMs not verified, or already named so, are skipped.
- **Compress**: asks for every disc of the selection that can be compressed to CHD, skipping discs already waiting.
- **Delete**: deletes each ROM as its own delete button would. Deleting more than 20 asks you to type how many.

Each ROM goes through the same checks, audit event and clean-up as acting on it alone, so you can only act on your own ROMs (administrators on anyone's), and a ROM that fails is reported while the rest carry on. API client tokens are refused. The API is `POST /api/v1/rom/bulk` with `action` (`delete`, `compress`, `rescrape`, `dat_name`, `library_add` or `library_remove`, the last two with a `library_id`) and a `selection`: either `{"rom_ids": [...]}` or `{"filter": {"search": ..., "platform": ..., "library": ...}, "exclude": [...]}`. `POST /api/v1/rom/bulk/preview` reports what a selection covers. For a zip, get a token from `POST /api/v1/rom/bulk/download-token` (valid for 10 minutes), then send a form to `POST /api/v1/rom/bulk/download` with `token` and `selection` (as JSON).

**Libraries** are your own sets of ROMs, such as favourites or what to play next; a ROM can be in several. The **Libraries** page lists yours with how many ROMs each holds (administrators see everyone's), and creates, renames and deletes them; deleting a library keeps its ROMs. Opening one shows the library grid limited to it (`/library?library=<id>`), with the same search, platform filter, sort and selection. The API is `GET /api/v1/library` (each with `rom_count`), `POST /api/v1/library` (`name`), `PATCH /api/v1/library/{id}` (`name`), `DELETE /api/v1/library/{id}`, `GET /api/v1/library/{id}`, `POST /api/v1/library/{id}/item` (`rom_id`) and `DELETE /api/v1/library/{id}/item/{rom_id}`; `GET /api/v1/rom?library=<id>` lists one library's ROMs, paged like the rest. Another person's library is not found, and lists nothing, unless you are an administrator.

The **Profile & settings** page (the user icon at the top right) lets everyone change their email and password and read the settings that affect them. Administrators also see the server and storage settings and can edit the upload, session, network, and worker settings there. Edits are saved to `RETROXIDE_CONFIG_FILE` and take effect after a restart, except the interface font (`RETROXIDE_UI_FONT`: `pixel`, the default Press Start 2P; `ubuntu`; or `system`, the operating system's font) and colour theme (`RETROXIDE_UI_THEME`: `classic`, the default dark theme; `light`; `phosphor`, green on black; `amber`; or one of the `ff7-` themes, which draw panels as gradient windows with a bevelled silver frame in the style of classic JRPG menus: `ff7-classic` (blue), `ff7-mako`, `ff7-crimson`, `ff7-amethyst`, `ff7-midnight`, or `ff7-gold`), which apply immediately as the defaults for every visitor, including the sign-in page. Each user can also pick their own font, theme, and interface language on the same page; all three are saved to their account, the font and theme overriding the application defaults and the language overriding the browser's. Settings set through process environment variables override the file and stay read-only on the page.

Users sign in with their email or, if they set one, a username (3 to 32 lowercase letters, digits, dots, dashes, or underscores; matched case-insensitively). Administrators manage accounts on the **Users** page: they can create users, change emails, usernames, and roles, reset passwords (which signs that user out everywhere), sign a user out of every device, and see each user's ROM count, storage used, uploads, active sessions, and platforms. Deleting a user moves their ROMs, libraries, and uploads to the administrator who deleted them, so nothing is lost; administrators cannot delete or demote themselves, so at least one administrator always remains.

The **Audit log** (in the user menu, for administrators) records who did what, from which address, and when:
- sign-ins, failed sign-ins and sign-outs
- changes to your own account
- account administration
- settings changes
- API clients created and revoked
- uploads, and uploads refused as duplicates
- ROM edits, deletions, cover uploads, merges and disc changes
- compression requests
- share links created and redeemed
- BIOS files added, relabelled and deleted
- webhooks added, changed, deleted and tested
- what the server does by itself, recorded as **Retroxide**: uploads identified, jobs that failed for good, metadata fetches that found nothing, discs compressed (with the space saved) or not, DATs imported or deleted, bad dumps found, ROMs moved onto known platforms, and free disk space falling low

Downloads are not recorded. Nothing secret is stored:
- a failed sign-in keeps only the email or username that was tried
- settings changes list the keys, never their values
- passwords and tokens never appear

Each event keeps the account's email and the ROM's title as they were at the time, so it still reads correctly after either is deleted. The page filters by kind of action, by account, and by date, and exports the matching events as CSV (at most 50,000 per export; cells that a spreadsheet would run as a formula are prefixed with `'`).

Events are kept for `RETROXIDE_AUDIT_RETENTION_DAYS` days (default 90; `0` keeps them forever) and pruned by the periodic maintenance, a thousand at a time. Behind a reverse proxy, set `RETROXIDE_TRUSTED_PROXIES` so the recorded address is the client's, not the proxy's. Recording never makes an action fail: if an event cannot be saved, a warning is logged and the action goes ahead. The audit lines in the server log (`"event":"audit"`) are unchanged. The API is `GET /api/v1/audit` (filters `action`, which may be a group such as `rom.`, `actor`, `target_type`, `target_id`, `from` and `to`, plus `limit` and `cursor`) and `GET /api/v1/audit/export.csv`, both for administrators only.

The **Jobs** page (in the user menu, for administrators) shows the work Retroxide does in the background, split into **Queued**, **Running** and **Failed**:
- **Identify:** turning uploads into ROMs.
- **Metadata:** fetching titles and artwork.
- **Compression:** compressing discs to CHD.

What can be done:
- **Retry** a failure, or **Retry all** failures of one kind. **Dismiss** forgets one failure, and **Clear all** forgets every failure of that kind. Failures stay until you do one of these.
- **Cancel** a queued metadata fetch, a disc waiting to be compressed, or the disc being compressed right now.
  - A cancelled disc keeps its original tracks or ISO. The tracks are only replaced once the CHD has been checked.
  - A cancel that arrives after the CHD has been saved is too late, and the page says so.
- Identifying can't be cancelled: it is part of the upload, which would otherwise be left processing forever. Identify and metadata jobs already running finish within a few minutes.

A compression that fails now keeps its reason, which the ROM page shows next to the **Compress** button. Asking to compress again clears it. A red badge on the user menu counts the failures. Retries, cancels and clears are recorded in the audit log. Monitoring gets two more gauges, `retroxide_compressions_queued` and `retroxide_compressions_failed`. The API is under `/api/v1/jobs`, for administrators only.

**Notifications:** administrators can have Retroxide tell them what it does by itself, under **Notifications** on the Profile & settings page. Each webhook has a name, a format, an address and the events it wants. Four formats are offered:
- **JSON (signed):** any address that takes a JSON `POST`, such as a home-automation hook or a script. Each request is signed (see below).
- **Discord:** paste a channel's webhook URL (Server Settings → Integrations → Webhooks). Messages arrive as an embed.
- **ntfy:** the topic's address, such as `https://ntfy.sh/my-topic`, and an access token if the topic is protected.
- **Gotify:** the server's address and an application token.

| Event | When | Ticked for a new webhook |
|---|---|---|
| `upload.identified` | an upload became a ROM: title, platform, confidence | yes |
| `upload.duplicate` | an upload was a ROM already in the library | yes |
| `job.failed` | identifying a file or fetching its metadata failed for good | yes |
| `rom.scrape_no_match` | a metadata fetch found nothing | no |
| `disc.compressed` | a disc was compressed to CHD: bytes before, after and saved | yes |
| `disc.compression_failed` | a compression failed, with why | yes |
| `storage.low_space` | the room left for new files, on all storage together, fell below `RETROXIDE_LOW_SPACE_WARNING` | yes |
| `storage.volume_offline` | a storage went offline, such as a network share that is not mounted, with why | yes |
| `storage.volume_online` | a storage came back online | yes |
| `storage.drain_finished` | every file was moved off a storage being emptied | no |
| `rom.bad_dump` | a ROM file matched a known bad dump in its DAT, or a disc's tracks only partly matched a dump | yes |
| `auth.login_failed` | someone failed to sign in | no |

The room left for new files is checked every 10 minutes against `RETROXIDE_LOW_SPACE_WARNING` (default `10GB`; `0` turns it off). It is reported once as it falls below, then again only after recovering past 110% of the warning, or after a day still below it. Set `RETROXIDE_PUBLIC_URL` to the address people open Retroxide at (such as `https://roms.example.com`) and messages link to the ROM page they are about; without it they carry no links. Messages are written in English.

A JSON webhook receives `{id, event, at, actor, target, details, title, text, link}` with the headers `X-Retroxide-Event`, `X-Retroxide-Delivery` (the same for every attempt at one delivery), `X-Retroxide-Timestamp` (Unix seconds) and `X-Retroxide-Signature: sha256=<hex>`. The signature is HMAC-SHA256, keyed with the webhook's signing secret, over the timestamp, a dot, and the raw body. The secret is shown once, when the webhook is added or given a new one. To check a request, for example in Python:

```python
import hashlib, hmac, time

def verify(secret: str, headers, body: bytes) -> bool:
    timestamp = headers["X-Retroxide-Timestamp"]
    expected = "sha256=" + hmac.new(secret.encode(), timestamp.encode() + b"." + body, hashlib.sha256).hexdigest()
    fresh = abs(time.time() - int(timestamp)) < 300  # refuse replays
    return fresh and hmac.compare_digest(expected, headers["X-Retroxide-Signature"])
```

Sending never holds up the action that caused the event: the event is queued, and a sender beside the background workers sends it, at most four at a time and one at a time per webhook, so each receives its events in order. Redirects are not followed and count as failures. A failed attempt is retried after 1, 2, 4, … minutes (up to 6 hours apart, or when the receiver's `Retry-After` says), 8 attempts in all, after which the delivery shows as failed and can be retried by hand. **Send test** sends a test at once and shows how it went. Each webhook lists its recent deliveries, which are kept for 14 days. Private and LAN addresses are allowed, as only administrators can add webhooks.

Webhook addresses and tokens are stored encrypted with a key derived from `RETROXIDE_JWT_SECRET`; only the address's host is shown or logged. If that secret changes, the stored addresses can no longer be read: those webhooks are marked **Needs re-entering**, stop sending, and work again once their address (and token) is entered again. Monitoring gains `retroxide_webhook_deliveries_pending`, `retroxide_webhook_deliveries_failed` and `retroxide_webhook_deliveries_total{format,result}`.

The API, for administrators only, is under `/api/v1/webhooks`: `GET` lists them and `POST` adds one (`name`, `format` — `generic`, `discord`, `ntfy` or `gotify` — `url`, optional `token`, `events` and `enabled`), returning `signing_secret` once for JSON webhooks. `PATCH /api/v1/webhooks/{id}` changes the fields given (a missing `url` or `token` keeps the stored one; `"token": ""` removes it), `DELETE` removes a webhook with its history, and `POST /api/v1/webhooks/{id}/rotate-secret` and `/test` do what their names say. `GET /api/v1/webhooks/{id}/deliveries` lists deliveries (`limit`, `cursor`), and `POST /api/v1/webhooks/deliveries/{id}/retry` sends a failed one again.

The Library page can be sorted by title, release date, publisher, or genre with the buttons beside its title: each click cycles that order through ascending, descending, and back to the default (the order ROMs were added). ROMs without a value for the chosen field are listed last either way, and the order is kept in the page URL with the search and platform filter. Genres are scraped from libretro's genre databases (not every system has one) and can be edited on the ROM page. The API takes the same order as `sort` (`title`, `release`, `publisher`, or `genre`) and `order` (`asc` or `desc`) on `GET /api/v1/rom`; each order is paged through indexes, so large libraries sort as quickly as they list. The first page (requested without a `cursor`) also carries `total`, the number of ROMs matching the filters over every page; the Library page shows it under its title. The header's search box and platform filter work from any page and open the Library with that filter.

Library search uses a full-text index. On SQLite it matches any part of a title or platform; on MySQL it matches words by their beginning (`mario k` finds "Super Mario Kart", a fragment from inside a word does not), which keeps searches fast on large libraries. MySQL connections send queries with client-side parameter interpolation (one round trip per query instead of three); add `interpolateParams=false` to `RETROXIDE_MYSQL_URL` to turn it off.

Scraping uses libretro's name and genre databases, which are kept in `.cache/libretro` inside the storage folder: a restart reads them from disk, and after a week they are revalidated with the server (a cheap request when unchanged) or used as they are while offline. A database unused for 15 minutes is released from memory.

`GET /api/v1/bootstrap` returns, in one request, whether setup is required, the appearance settings, and the signed-in profile (when the request carries a bearer token); the web app makes it before its first paint. Successful requests for images and web-app assets are logged at debug level, others at info. Gin runs in release mode unless `GIN_MODE` is set.

Set `RETROXIDE_METRICS_TOKEN` (at least 16 characters) to serve Prometheus metrics at `/metrics` to requests with `Authorization: Bearer <token>`; without it the path serves nothing. Metrics cover uploads (accepted, duplicates, bytes), downloads, scrape outcomes, HTTP responses by status class, ROM and user counts, stored bytes, queued and failed jobs, uploads in progress and their reserved space, free disk space, and basic Go runtime figures. Database figures are cached for 30 seconds between scrapes. A Prometheus job looks like:

```yaml
scrape_configs:
  - job_name: retroxide
    authorization:
      credentials: <token>
    static_configs:
      - targets: ["retroxide.local:3000"]
```

Login and token-refresh requests are throttled per client IP. By default the backend ignores `X-Forwarded-For`/`X-Real-IP` and uses the TCP peer address. Behind a reverse proxy, set `RETROXIDE_TRUSTED_PROXIES` to the proxy's addresses (comma-separated IPs or CIDR ranges, for example `127.0.0.1,10.0.0.0/8`) so throttling applies to real clients instead of the proxy.

Run the backend from the repository root:

```sh
make run
```

In a second terminal, run the frontend dev server:

```sh
make frontend-install
make frontend-dev
```

Vite proxies `/api` and `/health` to `http://127.0.0.1:3000` by default. Set `VITE_API_PROXY_TARGET` to change the backend target.

Run checks independently or together:

```sh
make check       # Go tests, race detector (requires a C compiler), vet
make frontend-test frontend-check frontend-build
make check-all
```