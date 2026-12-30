# Cover retouch (optional)

Many albums ship with the "Parental Advisory / Explicit Content" logo burned into the
cover. The retouch service removes it and keeps the edges sharp. It is optional and off
unless `FJOLKA_RETOUCH_URL` is set.

## How Fjolka uses it

1. Fjolka first looks for a cover without the logo (MusicBrainz / Cover Art Archive,
   fanart.tv). A real logo-free cover always beats a reconstruction.
2. Only if none exists, retouch is the fallback: the service detects the logo, you confirm
   it per album, and the logo area is filled in.

The original cover is always kept and can be restored. Nothing changes without your
confirmation.

## What the service does

- `POST /detect`: finds the logo in two ways and keeps the better box. A multi-scale template
  match with a synthetic template (black and inverted logos) snaps the box to the real rectangle
  edges and verifies its structure. For the small, soft logo of real covers (no thin inner
  border, blurred text) a second path looks for the dark / bright / dark band layout and the
  regular rhythm of the lettering anywhere in the image, then fits the box to the white band.
  The older, wider UK variant "Parental Guidance / Explicit Lyrics" (about 2:1) is searched
  for in a pass of its own, by the thin black and white rows between its heavy lettering.
  Ordinary titles and labels can look much the same, so every box is then checked against the
  words of the logo: it is compared with a drawing of "PARENTAL ADVISORY EXPLICIT CONTENT" that
  the service makes itself (no artwork is shipped), and a small model trained on real covers
  rates the match. A box with a clear lettering rhythm needs little support from the words, one
  without needs a lot. Plain covers return no box.
- `POST /inpaint?x&y&w&h`: removes the box with LaMa (ONNX Runtime, CPU only). To stay
  sharp it never shrinks the cover: it cuts a context window around the logo at native
  resolution (scaled to 512 px if it is smaller or larger; small windows are scaled up, never padded, so no mirrored copy of the logo appears), fills it, and pastes
  back only the masked pixels with a 3 px feather. Every pixel outside the mask is
  byte-identical to the original. Afterwards the fill is made to look like its surroundings:
  a straight edge that runs through the logo box (cover frame, horizon) is found in the ring
  around the mask and rebuilt as a clean, straight edge with the same softness; edge-aware
  sharpening lifts the fill to about half the detail measured next to the mask (capped, so no
  new specks appear); and where the cover is grainy the fill gets matching grain. Optional
  `&method=patch` fills from real pixels around the box instead of LaMa (see below).
- `GET /health`: `ready` is false while the model is downloading. `detector` is the version of
  the detection (an integer); it is raised when the detection changes, so that covers without a
  finding and covers with an automatic finding are looked at again (accepted, rejected and
  hand-drawn ones are not).

## Enable

The service is published as a container image for amd64 and arm64 (Raspberry Pi 5
included): `ghcr.io/jeansy91/fjolka-retouch`. Tags: `latest` is the newest release,
`edge` follows `main`, and `0.x` pins a minor version.

With the `compose.yaml` of this repository the service is already defined:

1. Add `FJOLKA_RETOUCH_URL=http://retouch:8091` to your `.env`.
2. Optionally pin the image with `FJOLKA_RETOUCH_TAG` (default `latest`).
3. Start it with `docker compose --profile retouch up -d`.
4. Open Administration, Library in Fjolka. When the card "Parental Advisory logos" shows
   "Retouch service: ready", press "Check library".

With the quick-start `compose.yaml` from the README, add this service and volume:

```yaml
services:
  fjolka:
    environment:
      FJOLKA_RETOUCH_URL: http://retouch:8091

  retouch:
    image: ghcr.io/jeansy91/fjolka-retouch:latest
    restart: unless-stopped
    volumes:
      - retouch-models:/models
    security_opt:
      - no-new-privileges:true
    cap_drop:
      - ALL
    read_only: true
    tmpfs:
      - /tmp
    mem_limit: 3g

volumes:
  retouch-models:
```

Merge the `FJOLKA_RETOUCH_URL` line into the existing `fjolka` service and the volume into
your `volumes:`, then run `docker compose up -d`. Fjolka also has a step by step guide for
this in Administration, Library.

To build the image yourself: `docker build -t ghcr.io/jeansy91/fjolka-retouch:latest retouch`.

The first start downloads `lama_fp32.onnx` (about 200 MB, Apache-2.0, from
`Carve/LaMa-ONNX`) into the `retouch-models` volume and verifies its SHA-256. Until it is
there, Administration shows the service as still loading. Override with
`FJOLKA_RETOUCH_MODEL_URL` (and `FJOLKA_RETOUCH_MODEL_SHA256` for a different file).

| Variable | Default | |
| --- | --- | --- |
| `FJOLKA_RETOUCH_LISTEN` | `:8091` | listen address |
| `FJOLKA_RETOUCH_MODEL_DIR` | `/models` | model folder |
| `FJOLKA_RETOUCH_THREADS` | CPU count | ONNX Runtime threads |
| `FJOLKA_RETOUCH_DETECT_THRESHOLD` | `0.6` | minimum detection score |

The service has no authentication and is not published to the host. Do not expose it.

### Fill methods

`method=lama` (default) is the neural fill and the right choice for most covers. `method=patch`
is an exemplar-based fill (Criminisi priority order, numpy / OpenCV, no model): it copies real
pixels from a window around the logo, so flat colours, stripes, patterns and dark grainy
backgrounds stay exactly as crisp as the original and edges are not softened. It cannot invent
structure and copies whatever is nearby, so on busy covers (faces, hands, objects) it can paste
pieces of them into the hole. It is meant as a manual alternative, not as an automatic choice,
and takes 0.1-0.5 s at 300 px covers and about 3 s at 1000 px, with no model needed.

## Cost

CPU only, no GPU needed (amd64 and arm64 images). Detection takes roughly 0.2-0.5 s per
cover. Inpainting is one 512x512 LaMa pass: about 2.5 s on a 4-core x86 sandbox; expect
a few seconds on a modern desktop CPU and roughly 5-10 s on a Raspberry Pi 5. Memory is around
1 GB while the model is loaded. Requests are serialized.

## Limitations

- Anything hidden under the logo (text, a face, a pattern) can only be invented, not
  recovered. Complex or noisy backgrounds may look slightly smoother than the
  original grain.
- Detection is tuned for the standard rectangular logo, black or inverted, anywhere on the
  cover. Unusual redesigns, heavily recoloured logos, logos cut off by the cover edge and very
  small or very blurry ones (under about 35 px wide, or a grey, low-contrast mark) may be missed,
  and you can always decline a suggestion. The box is fitted to the logo but can be a few pixels
  loose on small covers.
- Measured on 3,000 real covers that were used neither for training nor for tuning, the check of
  the words reduced wrong hits from 19 to 0, and 23 logos were found instead of 19. Lettering
  can still be mistaken for the logo now and then.
- To check detection on your own library run `python retouch/tools/evaluate.py covers/
  --labels labels.json` (labels: `{"file.jpg": [x, y, w, h]}`, files not listed count as clean).

## Trying it by hand

```sh
python retouch/tools/demo.py cover.jpg out/ [--box X Y W H]
```

writes `before.png`, `after.png`, `mask.png` and a zoomed `compare.png`.
