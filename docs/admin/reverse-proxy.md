# Reverse proxy and HTTPS

A reverse proxy gives your server a name and an HTTPS certificate. You need it for access from the internet and for casting through the browser. This page has examples for Caddy, nginx and Traefik.

## What Fjolka needs from a proxy

- **Its own host name**, for example `music.example.com`. Fjolka cannot run under a sub path such as `example.com/music`.
- The **Host** header passed on unchanged.
- The headers **X-Forwarded-For** and **X-Forwarded-Proto**.
- **Request bodies of up to 200 MB** for the playlist import (YouTube Takeout ZIP). Cover uploads need 20 MB. The limit of the import is `FJOLKA_IMPORT_MAX_UPLOAD`.
- **No response buffering** for `/api/playback/events`. This is a server-sent events stream that keeps devices in step. Fjolka asks nginx not to buffer it, and sends a sign of life every 20 seconds.
- **Range requests** passed through, so seeking works. Proxies do this by default.

WebSockets are not used.

## Caddy

Caddy gets and renews certificates itself and needs no special settings. `Caddyfile`:

```
music.example.com {
    reverse_proxy 127.0.0.1:8090
}
```

## nginx

Certificate paths are those of Certbot; adjust them.

```nginx
server {
    listen 443 ssl;
    server_name music.example.com;

    ssl_certificate     /etc/letsencrypt/live/music.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/music.example.com/privkey.pem;

    # Playlist import uploads; nginx allows only 1 MB by default.
    client_max_body_size 210m;

    location / {
        proxy_pass http://127.0.0.1:8090;
        proxy_http_version 1.1;
        proxy_set_header Host $http_host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
    }
}
```

## Traefik

This assumes Traefik already runs with an entry point `websecure`, a certificate resolver called `letsencrypt` and a Docker network `proxy`. Change the `fjolka` service and remove its `ports`:

```yaml
services:
  fjolka:
    # ... as before, without "ports"
    networks: [default, proxy]
    labels:
      - traefik.enable=true
      - traefik.docker.network=proxy
      - traefik.http.routers.fjolka.rule=Host(`music.example.com`)
      - traefik.http.routers.fjolka.entrypoints=websecure
      - traefik.http.routers.fjolka.tls.certresolver=letsencrypt
      - traefik.http.services.fjolka.loadbalancer.server.port=8090

networks:
  proxy:
    external: true
```

Traefik limits how long it reads a request (`respondingTimeouts.readTimeout` of the entry point). Raise it if large uploads break off on a slow line.

## Publish the port to the proxy only

If the proxy runs on the same host, outside Docker, change the port line so nobody can go around the proxy:

```yaml
    ports:
      - "127.0.0.1:8090:8090"
```

Keep the port open on your network if Chromecasts should fetch music directly, see [below](#chromecast-behind-a-proxy).

## Trusted proxies and secure cookies

Two variables control how Fjolka treats the proxy. Add them under `environment` if you need them.

**`FJOLKA_TRUSTED_PROXIES`** says whose `X-Forwarded-For` and `X-Forwarded-Proto` are believed. By default these are loopback and private addresses, so a proxy on the same host or in a Docker network works without any setting.

- Set it (IP addresses or CIDR ranges, comma-separated) if your proxy connects from a public address.
- Set it narrowly, for example `172.18.0.0/16`, if other machines on your network can reach port 8090 directly. Otherwise they could fake their address.
- `none` trusts nobody.

Fjolka uses the address to limit failed sign-ins. It takes the last entry of `X-Forwarded-For`. With two proxies in a row (for example a CDN in front of nginx), make the inner proxy pass on the real client address.

**`FJOLKA_SECURE_COOKIES`** is `auto` by default: the sign-in cookie is marked Secure when the request came over HTTPS, also through a trusted proxy. `true` always marks it. Then you cannot sign in over plain `http://` any more, not even at home.

Over HTTPS, Fjolka also sends the HSTS header and its own content security policy. Do not add a second policy in the proxy.

## Passkeys

People can sign in with passkeys once Fjolka runs at a domain name with HTTPS. There is nothing to configure, but:

- The proxy must pass on the original `Host`, as in the examples above. Otherwise Fjolka refuses passkeys.
- A passkey is tied to the address. After a move to another name or port everyone adds new ones. Password and codes keep working.
- An IP address does not work, not even with a certificate. At home, a name that your own DNS points to the server is enough.

## Login walls in front of Fjolka

Fjolka has its own accounts. If you add single sign-on in the proxy, these paths must stay open, because their clients cannot sign in there:

- `/rest/` (Subsonic apps, authenticated with app passwords)
- `/api/cast/` (Chromecasts fetch songs with a signed address)

## Chromecast behind a proxy

A Chromecast fetches songs and covers itself.

- It gets the address you started playback with. That is why `Host` and `X-Forwarded-Proto` must be correct.
- The certificate must be one the Chromecast trusts. A self-signed one does not work.
- If the device cannot resolve or reach your public name, set `FJOLKA_CAST_URL` to an address in your network, for example `http://192.168.1.10:8090`. It is then used for all devices the server controls, and port 8090 must be reachable from them.

Details are in [casting.md](../casting.md) and [Playback and devices](playback.md#chromecast-and-airplay).

## Check it

1. Open `https://music.example.com` and sign in.
2. Play a song and jump to the middle of it.
3. Open Fjolka on a second device with the same account. It should appear under **Devices** in the player bar.
