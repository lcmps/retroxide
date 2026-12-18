# Retroxide

A self-hosted library for your game ROMs. Upload them, and Retroxide identifies, verifies and organises them, and serves them to any browser. It is one binary with the web app built in.

- **Identifies and verifies** ROMs against No-Intro and Redump DATs, then fetches covers and details
- **Understands discs**: CHD, CUE/BIN, GDI and ISO, with built-in CHD compression and multi-disc titles
- **Tracks your collection**: what you own for each platform, and what is missing
- **Handles large files**: uploads resume after a dropped connection, and storage can span several disks
- **Made for sharing**: user accounts, personal libraries and share links
- **Easy to look after**: background jobs, an audit log, Prometheus metrics, and notifications to Discord, ntfy, Gotify or your own webhook

## Quick start

```sh
docker run -d --name retroxide -p 3000:3000 \
  -v retroxide-data:/app/data \
  -v retroxide-storage:/app/storage \
  ghcr.io/lcmps/retroxide:latest
```

Open http://localhost:3000 and follow the setup wizard. Finish it before exposing the server to an untrusted network.

Prefer no Docker? Download a binary for Linux, macOS or Windows from [Releases](https://github.com/lcmps/retroxide/releases) and run it.

Uploads are limited to 64 MB by default. Set `RETROXIDE_MAX_UPLOAD_SIZE=8GB` for disc images.

## Documentation

Everything else is in the [wiki](https://github.com/lcmps/retroxide/wiki):

| Running it | Using it | Going further |
|---|---|---|
| [Installation](https://github.com/lcmps/retroxide/wiki/Installation) | [Library](https://github.com/lcmps/retroxide/wiki/Library) | [Users and settings](https://github.com/lcmps/retroxide/wiki/Users-and-Settings) |
| [Configuration](https://github.com/lcmps/retroxide/wiki/Configuration) | [Uploads](https://github.com/lcmps/retroxide/wiki/Uploads) | [Jobs and audit log](https://github.com/lcmps/retroxide/wiki/Jobs-and-Audit-Log) |
| [Storage](https://github.com/lcmps/retroxide/wiki/Storage) | [Discs](https://github.com/lcmps/retroxide/wiki/Discs) | [Notifications](https://github.com/lcmps/retroxide/wiki/Notifications) |
| [Monitoring](https://github.com/lcmps/retroxide/wiki/Monitoring) | [Verification and collection](https://github.com/lcmps/retroxide/wiki/Verification-and-Collection) | [API](https://github.com/lcmps/retroxide/wiki/API) |

## Development

A Go backend and a SvelteKit frontend. You need Go 1.27+ and Node.js with npm.

```sh
make build        # bin/retroxide, with the frontend built in
make run          # backend on port 3000
make frontend-install frontend-dev   # frontend with live reload, in a second terminal
make check-all    # every test and check
```

See [Development](https://github.com/lcmps/retroxide/wiki/Development) for the layout and architecture.

## License

[GPL-3.0](LICENSE). Third-party notices are in [NOTICE](NOTICE).
