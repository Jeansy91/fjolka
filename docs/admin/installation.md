# Installation

This page takes you from an empty folder to a running server with an admin account. It takes two files and one command.

## Requirements

- A Linux machine with Docker and Docker Compose.
- A 64-bit processor: amd64 or arm64. A Raspberry Pi 5 works.
- A folder with your music.
- Disk space for the database and a cache (converted songs take up to 2 GB by default).

## Create the two files

Make a folder, for example `fjolka`, and put these two files into it.

`compose.yaml`:

```yaml
services:
  fjolka:
    image: ghcr.io/jeansy91/fjolka:0.5
    restart: unless-stopped
    depends_on:
      postgres:
        condition: service_healthy
    environment:
      FJOLKA_DATABASE_URL: postgres://fjolka:${POSTGRES_PASSWORD}@postgres:5432/fjolka
      FJOLKA_SECRET_KEY: ${FJOLKA_SECRET_KEY:-}
    ports:
      - "8090:8090"
    volumes:
      - /srv/music:/music:ro   # your music folder
      - cache:/cache

  postgres:
    image: pgvector/pgvector:pg17
    restart: unless-stopped
    environment:
      POSTGRES_USER: fjolka
      POSTGRES_PASSWORD: ${POSTGRES_PASSWORD:?set POSTGRES_PASSWORD in .env}
      POSTGRES_DB: fjolka
    volumes:
      - postgres:/var/lib/postgresql/data
    healthcheck:
      test: ["CMD-SHELL", "pg_isready -U fjolka -d fjolka"]
      interval: 5s
      timeout: 3s
      retries: 20

volumes:
  postgres:
  cache:
```

`.env`:

```sh
# openssl rand -hex 24
POSTGRES_PASSWORD=replace-with-a-long-random-password
# openssl rand -base64 32
FJOLKA_SECRET_KEY=replace-with-the-output
```

Create both values with the commands in the comments. The database password is part of a URL, so use letters and digits only. A `/` or `@` in it keeps the server from starting, which is why the command uses `-hex`.

`FJOLKA_SECRET_KEY` encrypts stored passwords for mobile apps and download clients. It is optional: without it Fjolka creates a key and keeps it in the database. Setting it is safer. Keep it with your backups.

> **Note:** A variable in `.env` only reaches Fjolka if `compose.yaml` passes it on under `environment`. See [Configuration](configuration.md#how-settings-reach-the-server).

## Start and create the admin account

1. Start the services:

   ```sh
   docker compose up -d
   ```

2. Read the setup token from the log:

   ```sh
   docker compose logs fjolka
   ```

   Look for `SETUP NOT FINISHED` and the value `setup_token=`.

3. Open `http://your-server:8090`. Enter the **Setup token**, a **Username** and a **Password** of at least 8 characters, then press **Create account**.

![First-run page asking for the setup token](../screenshots/setup.png)

The first scan of the music folder starts when the server starts. Continue with [First steps](first-steps.md).

The token proves that you can read the server log, so a stranger who finds the page cannot claim your server. A new token is created at every restart until an account exists. You can also:

- set your own token with `FJOLKA_SETUP_TOKEN` (at least 16 characters, not counting dashes and spaces), or
- set `FJOLKA_ADMIN_USER` and `FJOLKA_ADMIN_PASSWORD` to create the admin on start.

Add these lines under `environment` of the `fjolka` service.

## Image tags

Images are published at `ghcr.io/jeansy91/fjolka`.

| Tag | What you get |
|-----|--------------|
| `0.5.0` | Exactly this release |
| `0.5` | Patch releases of 0.5 |
| `latest` | The newest release |
| `edge` | The current development state |

Use `0.5`. The version is below 1.0, so a new minor version may contain breaking changes. See [Backup and updates](backup-and-updates.md#move-to-a-new-minor-version).

## Music folder: read-only or writable

Replace `/srv/music` with your folder.

- **Read-only** (`:ro`): enough for listening, search, mixes and playlists. Fjolka cannot change your files. This is the safe start.
- **Writable** (remove `:ro`): needed to import downloads, to [tidy up the library](cleanup.md) and to write [artist files](metadata.md). Back up your music first.

For downloads you also mount the folder of your download client, by default as `/downloads`. See [Downloads](downloads.md).

## Folder permissions

The container runs as the user `fjolka` with user ID 1000, not as root. There is no `PUID` or `PGID` setting.

- To listen, user 1000 must be able to read the music folder.
- To write, user 1000 must be able to write to it. For example:

  ```sh
  sudo chown -R 1000:1000 /srv/music
  ```

Check ownership first if other programs use the same files. An access control list is an alternative that leaves the owner unchanged: `sudo setfacl -R -m u:1000:rwX -m d:u:1000:rwX /srv/music`.

The named volumes `cache` and `postgres` need nothing from you.

## Build from source

```sh
git clone https://github.com/Jeansy91/fjolka.git
cd fjolka
cp .env.example .env
```

In `.env` set `MUSIC_DIR` to your music folder and set `POSTGRES_PASSWORD` (again, letters and digits only). Then run:

```sh
docker compose up -d --build
```

This `compose.yaml` builds the image itself. It passes on more variables than the example above and has the optional [retouch service](cover-check.md). An image you build yourself does not contain the [Android app](playback.md#android-app).

## Before you expose it

Fjolka has no TLS of its own. Do not forward port 8090 from your router. Use a [reverse proxy with HTTPS](reverse-proxy.md) or a VPN, and never publish the database port.
