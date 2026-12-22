# Retroxide web app

The SvelteKit frontend of Retroxide, built into the Go binary from `../interface/web/dist`.

From the repository root:

```sh
make frontend-install   # once
make frontend-dev       # live reload, with the API proxied to the backend on port 3000
make frontend-test frontend-check
```

See [Development](https://github.com/lcmps/retroxide/wiki/Development) for the rest.
