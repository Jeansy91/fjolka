# Troubleshooting

This page lists common problems with cause and fix. Start with the log: `docker compose logs fjolka`.

## The server does not start

**Cause and fix**, by what the log says:

- `fatal` with a variable name, such as `FJOLKA_SCAN_INTERVAL`: the value cannot be read. Correct it, see [Configuration](configuration.md).
- `waiting for database`, then `fatal`: PostgreSQL is not reachable or refuses the sign-in. Check `docker compose logs postgres`.
- `parse database url` or `invalid port`: the database password contains a character such as `/` or `@`. Use letters and digits.

## The database password was changed

**Cause:** `POSTGRES_PASSWORD` only counts when the database volume is created. Changing `.env` later makes the sign-in fail with `password authentication failed`.

**Fix:** set the new password in the database too, then restart:

```sh
docker compose exec postgres psql -U fjolka -d fjolka -c "\password fjolka"
docker compose up -d
```

Type the same password as in `.env`.

## The setup token is lost or refused

**Cause:** the token is only in memory. Each restart makes a new one.

**Fix:** `docker compose restart fjolka`, then read the log again and use the newest `setup_token`. A token from `FJOLKA_SETUP_TOKEN` is not printed; it needs at least 16 characters. No token is made if an account exists or `FJOLKA_ADMIN_USER` is set.

## The second factor is lost

**Cause:** the phone with the authenticator app and the recovery codes are gone.

**Fix:** another admin chooses **Reset 2FA and passkeys** under **Administration › People**. If you are the only admin, run this on the server and replace `anna` with your username:

```sh
docker compose exec fjolka fjolka reset-login-security anna
```

It removes the second factor, the recovery codes and the passkeys of that account and ends its sessions within a minute. Then sign in with your password.

## The admin password is forgotten

If another admin exists, they use **Set password** under **Administration › People**.

`FJOLKA_ADMIN_USER` does not help: it only works while no account exists. There is no reset command either. You can create a password hash with a throwaway database and copy it over. Make a [backup](backup-and-updates.md) first. Replace `anna` with your username and `new-password` with a password of at least 8 characters.

```sh
docker compose exec -T postgres createdb -U fjolka fjolka_reset
URL=$(docker compose exec -T fjolka printenv FJOLKA_DATABASE_URL)
docker compose run -d --name fjolka-reset \
  -e FJOLKA_DATABASE_URL="${URL%/*}/fjolka_reset" \
  -e FJOLKA_ADMIN_USER=tmp -e FJOLKA_ADMIN_PASSWORD=new-password \
  -e FJOLKA_CACHE_DIR=/tmp/cache -e FJOLKA_SCAN_ON_START=false \
  -e FJOLKA_SCAN_INTERVAL=0 -e FJOLKA_METADATA_ONLINE=false fjolka
docker logs -f fjolka-reset
```

Wait for `created admin account`, press Ctrl+C, then:

```sh
docker rm -f fjolka-reset
HASH=$(docker compose exec -T postgres psql -U fjolka -d fjolka_reset -tAc "SELECT password_hash FROM users")
printf "UPDATE users SET password_hash = :'h' WHERE username_key = 'anna';\n" |
  docker compose exec -T postgres psql -U fjolka -d fjolka -v h="$HASH"
docker compose exec -T postgres dropdb -U fjolka fjolka_reset
docker compose restart fjolka
```

The output must say `UPDATE 1`. Write the username in `username_key` in lower case. Then sign in and change the password again under **Settings › Security**, which also ends old sessions.

## "Too many attempts" when signing in

**Cause:** too many failed sign-ins. Behind a proxy that Fjolka does not trust, all people share the proxy's address, so the limit is reached quickly.

**Fix:** wait 15 minutes or restart Fjolka. Set `FJOLKA_TRUSTED_PROXIES`, see [Reverse proxy and HTTPS](reverse-proxy.md#trusted-proxies-and-secure-cookies).

## Sign-in does not stick or is refused behind a proxy

- You are sent back to the sign-in page on `http://`: `FJOLKA_SECURE_COOKIES=true` only allows HTTPS. Use HTTPS or set `auto`.
- Signing in answers with a cross-origin error: the proxy changes the `Host` header. Pass it on unchanged.

## The library stays empty

- Log says `music folder ... is not available`: the folder is not mounted. Check the path left of `:/music`.
- `permission denied` or `cannot access path`: user 1000 cannot read the folder, see [Installation](installation.md#folder-permissions).
- The path is right but nothing appears: files and folders whose names start with a dot are skipped, and so are unknown formats. Fjolka reads MP3, FLAC, M4A/MP4, AAC, OGG, OGA, Opus, WAV, AIFF, WavPack, APE, WMA, Musepack and DSF.

After a fix press **Scan library** under **Administration › Library**.

## The first scan is slow

**Cause:** every file is read once. On a network share or a Raspberry Pi this takes time. The matching with MusicBrainz that follows allows one request per second and can take hours.

**Fix:** wait. Progress is shown under **Administration › Library**. Later scans only read new and changed files.

## Imports or tidying up say the library is not writable

**Cause:** the music folder is mounted with `:ro`, or user 1000 has no write access.

**Fix:** remove `:ro`, give user 1000 write access and run `docker compose up -d`. Waiting downloads are imported once it works.

## A finished download is not found

**Cause:** the download client sees the folder under another path than Fjolka, or the folder is outside `FJOLKA_DOWNLOADS_DIR`.

**Fix:** mount the download folder into Fjolka, then set **Path mapping (optional)** in the client's settings under **Administration › Downloads** and press **Test connection**. See [Downloads](downloads.md) and [acquisition.md](../acquisition.md#folders-containers-and-permissions).

## Requests are missing from the menu

**Cause:** Fjolka hides requests, the release radar and searches outside the library until downloads are set up. Nothing is deleted.

**Fix:** under **Administration › Downloads**, set up and enable Prowlarr and at least one download client, see [Downloads](downloads.md).

## Chromecast devices are not found

**Cause:** a container in Docker's default network receives no multicast. Or you are outside your home network.

**Fix:** add the device by IP address or use host networking, see [Playback and devices](playback.md#chromecast-and-airplay). If the device is listed but does not play, it may not reach the address: set `FJOLKA_CAST_URL`.

## Retouch is not ready

The card shows **Retouch service: not reachable, or still loading its model**.

- On the first start the model is downloaded (about 200 MB). Wait a few minutes.
- Check that the service runs: `docker compose logs retouch`. With the repository `compose.yaml` start it with `docker compose --profile retouch up -d`.
- `FJOLKA_RETOUCH_URL` must be passed to Fjolka, usually `http://retouch:8091`.

See [Cover check and retouch](cover-check.md).

## MusicBrainz is busy

**Cause:** the public server is overloaded or limits requests.

**Fix:** none needed for background work, Fjolka tries again. Repeat a search after a moment. Do not raise `FJOLKA_MUSICBRAINZ_RATE` for the public server.

## A setting in .env has no effect

**Cause:** `compose.yaml` does not pass the variable on. **Fix:** see [Configuration](configuration.md#how-settings-reach-the-server). Check with `docker compose exec fjolka printenv`.

## Stored passwords can no longer be read

The log says `cannot decrypt a stored secret` or mentions a key the server does not have.

**Cause:** `FJOLKA_SECRET_KEY` was changed or removed. **Fix:** put the old key back. Otherwise enter the client and Prowlarr secrets again, reconnect Spotify and create new app passwords.
