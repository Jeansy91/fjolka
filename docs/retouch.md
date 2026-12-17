# Cover retouch (optional)

Many albums ship with the "Parental Advisory / Explicit Content" logo burned into the
cover. The retouch service removes it and keeps the edges sharp. It is optional and off
unless `FJOLKA_RETOUCH_URL` is set.

## How Fjolka uses it

1. Fjolka first looks for a clean edition of the cover (MusicBrainz / Cover Art Archive,
   fanart.tv). A real clean cover always beats a reconstruction.
2. Only if none exists, retouch is the fallback: the service detects the logo, you confirm
   it per album, and the logo area is filled in.

The original cover is always kept and can be restored. Nothing changes without your
confirmation.

## What the service does

- `POST /detect`: finds the logo by multi-scale template matching with a synthetic
  template (both black and inverted logos), snaps the box to the real rectangle edges and
  verifies its structure. Plain covers return no box.
- `POST /inpaint?x&y&w&h`: removes the box with LaMa (ONNX Runtime, CPU only). To stay
  sharp it never shrinks the cover: it cuts a context window around the logo at native
  resolution (scaled down only if the window is larger than 512 px), fills it, and pastes
  back only the masked pixels with a 3 px feather. Every pixel outside the mask is
  byte-identical to the original.
- `GET /health`: `ready` is false while the model is downloading.

## Enable

```sh
# .env
FJOLKA_RETOUCH_URL=http://retouch:8091
docker compose --profile retouch up -d --build
```

The first start downloads `lama_fp32.onnx` (about 200 MB, Apache-2.0, from
`Carve/LaMa-ONNX`) into the `retouch-models` volume and verifies its SHA-256. Override with
`FJOLKA_RETOUCH_MODEL_URL` (and `FJOLKA_RETOUCH_MODEL_SHA256` for a different file).

| Variable | Default | |
| --- | --- | --- |
| `FJOLKA_RETOUCH_LISTEN` | `:8091` | listen address |
| `FJOLKA_RETOUCH_MODEL_DIR` | `/models` | model folder |
| `FJOLKA_RETOUCH_THREADS` | CPU count | ONNX Runtime threads |
| `FJOLKA_RETOUCH_DETECT_THRESHOLD` | `0.6` | minimum detection score |

The service has no authentication and is not published to the host. Do not expose it.

## Cost

CPU only, no GPU needed (amd64 and arm64 images). Detection takes roughly 0.1-0.2 s per
cover. Inpainting is one 512x512 LaMa pass: about 2.5 s on a 4-core x86 sandbox; expect
a few seconds on a modern desktop CPU and roughly 5-10 s on a Raspberry Pi 5. Memory is around
1 GB while the model is loaded. Requests are serialized.

## Limitations

- Anything hidden under the logo (text, a face, a pattern) can only be invented, not
  recovered. Complex or noisy backgrounds may look slightly smoother than the
  original grain.
- Detection is tuned for the standard rectangular logo, black or inverted, usually in a
  corner. Unusual redesigns or heavily recoloured logos may be missed, and you can
  always decline a suggestion.

## Trying it by hand

```sh
python retouch/tools/demo.py cover.jpg out/ [--box X Y W H]
```

writes `before.png`, `after.png`, `mask.png` and a zoomed `compare.png`.
