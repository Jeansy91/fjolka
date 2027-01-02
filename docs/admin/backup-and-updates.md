# Backup and updates

This page shows what to save, how to restore it and how to install a new version. Run all commands in the folder with your `compose.yaml`.

## What to back up

| What | Where | Why |
|------|-------|-----|
| Database | volume `postgres` | Accounts, likes, history, playlists, settings, profile pictures |
| Covers | `/cache/artwork` in the volume `cache` | Uploaded and retouched covers cannot be recreated |
| `.env` and `compose.yaml` | your folder | Passwords and `FJOLKA_SECRET_KEY` |
| Music | your music folder | Fjolka is not a backup of your files |

The rest of the cache (converted songs, thumbnails, artist photos) is created again when needed. The models of the retouch service are downloaded again.

If `FJOLKA_SECRET_KEY` is set, keep it apart from the database dump. If it is not set, the key is inside the database and therefore inside the dump: protect the dump.

## Back up

```sh
docker compose exec -T postgres pg_dump -U fjolka fjolka > fjolka.sql
docker compose run --rm -T --no-deps --entrypoint tar fjolka -C /cache -czf - artwork > fjolka-artwork.tgz
```

The server can keep running. The second command fails with "No such file or directory" if no cover has been stored yet; then there is nothing to save.

## Restore

> **Note:** This replaces the current database.

```sh
docker compose stop fjolka
docker compose up -d --wait postgres
docker compose exec -T postgres dropdb -U fjolka fjolka
docker compose exec -T postgres createdb -U fjolka fjolka
docker compose exec -T postgres psql -U fjolka -d fjolka -v ON_ERROR_STOP=1 < fjolka.sql
docker compose run --rm -T --no-deps --entrypoint tar fjolka -C /cache -xzf - < fjolka-artwork.tgz
docker compose up -d
```

On a new machine, copy `compose.yaml`, `.env` and the two backup files into a folder and run the same commands. Use the same image version as before, or a newer one.

If you restore without the original `FJOLKA_SECRET_KEY`, stored download client, Prowlarr and Spotify secrets must be entered again. App passwords keep working for plain password and API key logins, but not for token logins; create new ones. With two-factor sign-in, codes from the authenticator app are refused, recovery codes still work: turn it off with one and set it up again.

## Update

1. Read the upgrade notes in the [changelog](https://github.com/Jeansy91/fjolka/blob/main/CHANGELOG.md).
2. Make a backup.
3. Run:

   ```sh
   docker compose pull
   docker compose up -d
   ```

4. Check the log with `docker compose logs fjolka`.

With the tag `0.5` this brings patch releases only. If you build from source, run `git pull` and then `docker compose up -d --build`.

## Database changes are one-way

A new version changes the database on start. The log shows `applied migration`. There is no automatic way back. To return to an older version, restore the backup made before the update and set the old image tag.

## Move to a new minor version

1. Read the upgrade notes of every version between yours and the new one.
2. Make a backup.
3. Change the tag in `compose.yaml`, for example from `0.5` to the next minor version.
4. Compare your `compose.yaml` with the current example. New settings only work if their lines are there.
5. Run `docker compose pull` and `docker compose up -d`.

Keep the PostgreSQL image on its major version (`pg17`). A new major version of PostgreSQL cannot read the old data files. To change it, dump, start with an empty volume and restore.
