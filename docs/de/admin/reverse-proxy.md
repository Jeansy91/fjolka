# Reverse-Proxy und HTTPS

Ein Reverse-Proxy gibt deinem Server einen Namen und ein HTTPS-Zertifikat. Du brauchst ihn für den Zugriff aus dem Internet und zum Streamen auf Chromecasts über den Browser. Hier findest du Beispiele für Caddy, nginx und Traefik.

## Was Fjolka von einem Proxy braucht

- **Einen eigenen Hostnamen**, zum Beispiel `music.example.com`. Unter einem Unterpfad wie `example.com/music` läuft Fjolka nicht.
- Den **Host**-Header unverändert.
- Die Header **X-Forwarded-For** und **X-Forwarded-Proto**.
- **Anfragen bis 200 MB** für den Playlist-Import (ZIP aus Google Takeout). Cover-Uploads brauchen 20 MB. Die Grenze des Imports ist `FJOLKA_IMPORT_MAX_UPLOAD`.
- **Keine Pufferung** für `/api/playback/events`. Dieser Server-Sent-Events-Strom hält die Geräte auf demselben Stand. Fjolka bittet nginx, ihn nicht zu puffern, und sendet alle 20 Sekunden ein Lebenszeichen.
- **Range-Anfragen** werden durchgereicht, damit Spulen funktioniert. Das tun Proxys von sich aus.

WebSockets werden nicht benutzt.

## Caddy

Caddy holt und erneuert Zertifikate selbst und braucht keine besonderen Einstellungen. `Caddyfile`:

```
music.example.com {
    reverse_proxy 127.0.0.1:8090
}
```

## nginx

Die Zertifikatspfade sind die von Certbot; passe sie an.

```nginx
server {
    listen 443 ssl;
    server_name music.example.com;

    ssl_certificate     /etc/letsencrypt/live/music.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/music.example.com/privkey.pem;

    # Uploads beim Playlist-Import; nginx erlaubt sonst nur 1 MB.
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

Vorausgesetzt ist, dass Traefik schon läuft, mit einem Entrypoint `websecure`, einem Certificate Resolver `letsencrypt` und einem Docker-Netzwerk `proxy`. Ändere den Dienst `fjolka` und entferne seine `ports`:

```yaml
services:
  fjolka:
    # ... wie bisher, ohne "ports"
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

Traefik begrenzt, wie lange es eine Anfrage liest (`respondingTimeouts.readTimeout` am Entrypoint). Erhöhe den Wert, wenn große Uploads bei langsamer Leitung abbrechen.

## Den Port nur für den Proxy veröffentlichen

Läuft der Proxy auf demselben Rechner außerhalb von Docker, ändere die Portzeile, damit niemand am Proxy vorbeikommt:

```yaml
    ports:
      - "127.0.0.1:8090:8090"
```

Lass den Port im Heimnetz offen, wenn Chromecasts die Musik direkt holen sollen, siehe [unten](#chromecast-hinter-einem-proxy).

## Vertrauenswürdige Proxys und sichere Cookies

Zwei Variablen steuern, wie Fjolka mit dem Proxy umgeht. Trage sie bei Bedarf unter `environment` ein.

**`FJOLKA_TRUSTED_PROXIES`** legt fest, wessen `X-Forwarded-For` und `X-Forwarded-Proto` geglaubt werden. Standard sind Loopback und private Adressen. Ein Proxy auf demselben Rechner oder in einem Docker-Netzwerk funktioniert also ohne Einstellung.

- Setze die Variable (IP-Adressen oder CIDR-Bereiche, durch Komma getrennt), wenn dein Proxy von einer öffentlichen Adresse kommt.
- Setze sie eng, zum Beispiel `172.18.0.0/16`, wenn andere Rechner im Netz Port 8090 direkt erreichen. Sonst könnten sie ihre Adresse fälschen.
- `none` vertraut niemandem.

Fjolka nutzt die Adresse, um fehlgeschlagene Anmeldungen zu begrenzen. Es nimmt den letzten Eintrag von `X-Forwarded-For`. Bei zwei Proxys hintereinander (etwa ein CDN vor nginx) muss der innere die echte Adresse weitergeben.

**`FJOLKA_SECURE_COOKIES`** steht auf `auto`: Das Anmelde-Cookie wird als Secure markiert, wenn die Anfrage über HTTPS kam, auch über einen vertrauenswürdigen Proxy. `true` markiert es immer. Dann kannst du dich über reines `http://` nicht mehr anmelden, auch nicht zu Hause.

Über HTTPS sendet Fjolka außerdem den HSTS-Header und eine eigene Content Security Policy. Setze im Proxy keine zweite.

## Passkeys

Sobald Fjolka unter einem Domainnamen mit HTTPS läuft, können sich alle mit Passkeys anmelden. Einzustellen gibt es nichts, aber:

- Der Proxy muss den ursprünglichen `Host` weitergeben wie in den Beispielen oben. Sonst lehnt Fjolka Passkeys ab.
- Ein Passkey hängt an der Adresse. Nach einem Umzug auf einen anderen Namen oder Port legen alle neue an. Passwort und Codes gelten weiter.
- Eine IP-Adresse geht nicht, auch nicht mit Zertifikat. Zu Hause reicht ein Name, den dein eigenes DNS auf den Server zeigen lässt.

## Anmeldeschranken vor Fjolka

Fjolka hat eigene Konten. Wenn du im Proxy ein Single Sign-on davorschaltest, müssen diese Pfade offen bleiben, weil sich die Gegenstellen dort nicht anmelden können:

- `/rest/` (Subsonic-Apps, Anmeldung mit App-Passwörtern)
- `/api/cast/` (Chromecasts holen Songs über eine signierte Adresse)

## Chromecast hinter einem Proxy

Ein Chromecast holt Songs und Cover selbst.

- Er bekommt die Adresse, mit der du die Wiedergabe gestartet hast. Deshalb müssen `Host` und `X-Forwarded-Proto` stimmen.
- Der Chromecast muss dem Zertifikat vertrauen. Ein selbst signiertes funktioniert nicht.
- Kann das Gerät deinen öffentlichen Namen nicht auflösen oder erreichen, setze `FJOLKA_CAST_URL` auf eine Adresse im Heimnetz, zum Beispiel `http://192.168.1.10:8090`. Sie gilt dann für alle Geräte, die der Server steuert, und Port 8090 muss von dort erreichbar sein.

Einzelheiten stehen in [casting.md](../../casting.md) und unter [Wiedergabe und Geräte](playback.md#chromecast-und-airplay).

## Prüfen

1. Öffne `https://music.example.com` und melde dich an.
2. Spiele einen Song und springe in die Mitte.
3. Öffne Fjolka auf einem zweiten Gerät mit demselben Konto. Es sollte in der Wiedergabeleiste unter **Geräte** erscheinen.
