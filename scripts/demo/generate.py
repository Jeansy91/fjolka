#!/usr/bin/env python3
"""Generate a small fictional music library (tones with tags, drawn covers)
and artist portraits for screenshots. Needs ffmpeg and Pillow.

    python3 generate.py OUT_DIR

Writes OUT_DIR/music/<Artist>/<Album>/NN Title.mp3 + cover.jpg (a few of them
untidy on purpose), OUT_DIR/downloads/ (old music) and
OUT_DIR/artists/<n>.jpg (portraits) plus OUT_DIR/artists.json (bios).
All names are made up; any resemblance to real acts is coincidence.
"""
import json, math, os, random, subprocess, sys, time
from PIL import Image, ImageDraw, ImageFont, ImageStat

KIDS = (["Kleiner", "Bunter", "Lustiger", "Fröhlicher", "Müder", "Singender", "Tanzender", "Schlauer"],
        ["Igel", "Regenbogen", "Traktor", "Mond", "Dackel", "Schmetterling", "Kater", "Bär", "Pinguin", "Hase"])
XMAS = (["Silent", "Weihnachts", "Winter", "Jingle", "Christmas", "Frohe", "Schnee", "Stille"],
        ["Night", "Glocken", "Bells", "Morgen", "Stern", "Tannenbaum", "Lichter", "Wunsch", "Kerzen"])
# name, genre, (hue palette index), fictional bio
ARTISTS = [
    ("Marlow Quist", "Indie Folk", "Fictional singer-songwriter from a made-up fishing town. Quiet guitars, long winters."),
    ("Ondine Vale", "Dream Pop", "Fictional dream-pop project that exists only in this demo library."),
    ("Kestrel Static", "Electronic", "A fictional duo of synthesizers and drum machines, invented for screenshots."),
    ("The Lowtide Orchestra", "Post-Rock", "Fictional seven-piece instrumental band. Slow builds, big finales."),
    ("Juniper Hollow", "Folk", "Fictional folk trio. Banjo, fiddle and imaginary porches."),
    ("Nico Brandt Quartet", "Jazz", "Fictional jazz quartet playing late-night sets in a club that does not exist."),
    ("Velour Skies", "Synthpop", "Fictional synthpop act with shiny pads and sentimental choruses."),
    ("Aster Moon", "Ambient", "Fictional ambient composer. Field recordings of nothing in particular."),
    ("Coda Rook", "Hip-Hop", "Fictional producer and MC. Dusty samples that were never sampled."),
    ("Saffron Avenue", "Soul", "Fictional soul band with brass section and a very patient drummer."),
    ("Bluebell Engine", "Rock", "Fictional garage rock band. Loud, short, and entirely made up."),
    ("Tove Lindqvist-Ray", "Classical", "Fictional pianist and composer of small, sunlit pieces."),
    # Theme playlists need genres with enough tracks: the extra fields are the
    # number of albums, an optional per-album genre list and optional title words.
    ("Iron Lantern", "Heavy Metal", "Fictional heavy metal band that lives in a cardboard amplifier.", 3,
     ["Heavy Metal", "Heavy Metal", "Metal; Doom Metal"], None),
    ("Grave Orchard", "Thrash Metal", "Fictional thrash metal quartet, fast and entirely harmless.", 3,
     ["Thrash Metal", "Thrash Metal", "Thrash Metal"], None),
    ("Kunterbunt Kapelle", "Kinderlieder", "Fiktive Kindermusik-Gruppe mit Liedern zum Mitsingen.", 4, None, KIDS),
    ("Tannenglanz Ensemble", "Christmas", "Fictional seasonal ensemble that only exists in December.", 1, ["Christmas"], XMAS),
    ("Rustbelt Riot", "Rock", "Fictional rock band with a rehearsal room and no tour bus.", 3, None, None),
    ("Pale Meridian", "Electronic", "Fictional electronic producer with a soft spot for arpeggios.", 3, None, None),
    ("Wanderlust Strings", "Folk", "Fictional folk duo with a van full of instruments.", 2, None, None),
    ("Obsidian Hammer", "Metal", "Fictional metal band, louder in the biography than on disk.", 3, None, None),
    ("Die Wolkenschafe", "Kinderlieder", "Fiktive Kinderliedergruppe, die nur in dieser Demo singt.", 3, None, KIDS),
    ("Mimi und die Mondmäuse", "Children's Music", "Fiktives Kinderlieder-Trio für Autofahrten und Kindergeburtstage.", 3, None, KIDS),
]
PALETTES = [
    [(255, 94, 98), (255, 195, 113)], [(67, 206, 162), (24, 90, 157)], [(142, 45, 226), (74, 0, 224)],
    [(255, 210, 63), (255, 122, 69)], [(17, 153, 142), (56, 239, 125)], [(236, 64, 122), (106, 27, 154)],
    [(30, 60, 114), (42, 82, 152)], [(240, 240, 230), (120, 144, 156)], [(253, 160, 133), (246, 211, 101)],
    [(8, 22, 42), (61, 219, 176)], [(200, 80, 192), (255, 204, 112)], [(35, 37, 38), (65, 67, 69)],
]
WORDS_A = ["Glass", "Paper", "Slow", "Northern", "Silver", "Hollow", "Quiet", "Amber", "Weather", "Harbour",
           "Velvet", "Winter", "Open", "Distant", "Copper", "Little", "Midnight", "Salt", "Morning", "Neon"]
WORDS_B = ["Rooms", "Tides", "Letters", "Maps", "Lanterns", "Fields", "Signals", "Gardens", "Echoes", "Trains",
           "Windows", "Rivers", "Seasons", "Colours", "Hours", "Birds", "Stairs", "Lights", "Houses", "Stories"]
random.seed(7)

FONTS = ["/usr/share/fonts", "/usr/local/share/fonts"]


def font(size, style="bold"):
    """A font of the system (Inter if there is one, else DejaVu or Pillow's own)."""
    names = {"bold": ["Inter-Black", "Inter-ExtraBold", "Inter-Bold", "DejaVuSans-Bold"],
             "regular": ["Inter-Medium", "Inter-Regular", "DejaVuSans"],
             "serif": ["DejaVuSerif-Bold", "LiberationSerif-Bold"],
             "variable": ["InterVariable"]}[style]
    if not hasattr(font, "files"):
        font.files = {os.path.splitext(f)[0]: os.path.join(d, f) for root in FONTS for d, _, fs in os.walk(root)
                      for f in fs if f.endswith((".ttf", ".otf", ".ttc"))}
    for n in names:
        if n in font.files:
            return ImageFont.truetype(font.files[n], size)
    return ImageFont.load_default(size)


def gradient(a, b, size, angle):
    """A smooth two colour gradient."""
    ramp = Image.linear_gradient("L").resize((size * 2, size * 2)).rotate(angle, resample=Image.BICUBIC)
    ramp = ramp.crop((size // 2, size // 2, size // 2 + size, size // 2 + size))
    return Image.composite(Image.new("RGB", (size, size), b), Image.new("RGB", (size, size), a), ramp)


def shade(c, f):
    """c made darker (f < 1) or lighter (f > 1)."""
    return tuple(int(v * f) if f <= 1 else int(v + (255 - v) * (f - 1)) for v in c)


def lines(draw, text, f, width):
    out = []
    for word in text.split():
        if out and draw.textlength(out[-1] + " " + word, font=f) <= width:
            out[-1] += " " + word
        else:
            out.append(word)
    return out


def label(img, title, artist, ink, serif, top):
    """Title and artist, the way a simple record sleeve has them."""
    size = img.width
    d = ImageDraw.Draw(img)
    pts = int(size * 0.11)
    while True:
        f = font(pts, "serif" if serif else "bold")
        rows = lines(d, title if serif else title.upper(), f, size * 0.86)
        if len(rows) <= 3 and all(d.textlength(r, font=f) <= size * 0.86 for r in rows):
            break
        pts -= 4
    small = font(int(size * 0.042), "regular")
    block = len(rows) * pts * 1.08 + size * 0.08
    y = size * 0.07 if top else size * 0.93 - block
    for r in rows:
        d.text((size * 0.07, y), r, font=f, fill=ink)
        y += pts * 1.08
    d.text((size * 0.07, y + size * 0.025), artist, font=small, fill=ink)


def cover(path, pal, seed, title="", artist="", size=600):
    """A flat, poster like cover in one of six styles."""
    r = random.Random(seed)
    a, b = pal
    if r.random() < 0.5:
        a, b = b, a
    style = seed % 6
    img = gradient(a, shade(b, 0.9), size, r.randint(0, 359))
    d = ImageDraw.Draw(img, "RGBA")
    top = True
    if style == 0:  # a sun over hills
        cx, cy, s = r.randint(200, 400), r.randint(300, 380), r.randint(100, 160)
        d.ellipse([cx - s, cy - s, cx + s, cy + s], fill=shade(a, 1.6))
        for k, f in enumerate((0.75, 0.55, 0.35)):
            y0 = 380 + k * 70
            pts = [(x, y0 + 40 * math.sin(x / r.uniform(60, 110) + k * 2 + seed)) for x in range(0, size + 20, 20)]
            d.polygon(pts + [(size, size), (0, size)], fill=shade(b, f))
    elif style == 1:  # concentric rings
        cx, cy = r.choice([(430, 470), (170, 480), (300, 460)])
        for k in range(8, 0, -1):
            s = k * 33
            d.ellipse([cx - s, cy - s, cx + s, cy + s], fill=shade(b, 0.45) if k % 2 else shade(a, 1.35))
    elif style == 2:  # stripes
        for k in range(7):
            y = 270 + k * 50
            d.polygon([(0, y), (size, y - 110), (size, y - 110 + 28), (0, y + 28)], fill=shade(a, 1.5) if k % 2 else shade(b, 0.4))
    elif style == 3:  # tiles of quarter circles
        n = 4
        c = size // n
        for gx in range(n):
            for gy in range(2, n):
                x, y = gx * c, gy * c
                col = r.choice([shade(a, 1.4), shade(b, 0.45), shade(a, 0.7), b])
                d.pieslice(*r.choice([([x, y, x + 2 * c, y + 2 * c], 180, 270), ([x - c, y, x + c, y + 2 * c], 270, 360),
                                      ([x - c, y - c, x + c, y + c], 0, 90), ([x, y - c, x + 2 * c, y + c], 90, 180)]), fill=col)
    elif style == 4:  # one big shape
        top = False
        if r.random() < 0.5:
            d.ellipse([120, 30, 480, 390], fill=shade(b, 0.4))
            d.ellipse([200, 110, 400, 310], fill=shade(a, 1.45))
        else:
            d.polygon([(300, 30), (500, 360), (100, 360)], fill=shade(b, 0.4))
            d.polygon([(300, 150), (420, 360), (180, 360)], fill=shade(a, 1.45))
    else:  # bars like a level meter
        for k in range(12):
            h = r.randint(70, 320)
            d.rounded_rectangle([42 + k * 44, 560 - h, 42 + k * 44 + 30, 560], radius=15, fill=shade(a, 1.5) if k % 3 else shade(b, 0.4))
    if title:
        # Ink that reads on the background where the words go.
        area = img.crop((40, 30, size - 40, 220) if top else (40, size - 170, size - 40, size - 30))
        lum = ImageStat.Stat(area.convert("L")).mean[0]
        label(img, title, artist, (24, 24, 34) if lum > 140 else (255, 255, 255), seed % 4 == 1, top)
    if size != 600:
        img = img.resize((size, size), Image.LANCZOS)
    img.save(path, quality=90)


def portrait(path, pal, seed, people=1):
    """An "artist photo": silhouettes of one to four people against a stage light."""
    r = random.Random(seed + 1000)
    a, b = pal
    w, h = 1000, 1000
    img = gradient(shade(a, 1.15), shade(b, 0.55), w, r.randint(150, 210))
    d = ImageDraw.Draw(img, "RGBA")
    cx, cy = r.randint(300, 700), r.randint(250, 400)
    for k in range(5, 0, -1):
        d.ellipse([cx - k * 90, cy - k * 90, cx + k * 90, cy + k * 90], fill=(255, 255, 255, 16))
    xs = {1: [500], 2: [350, 660], 3: [250, 500, 750], 4: [190, 390, 610, 810]}[people]
    for k, x in enumerate(xs):
        s = (1.35 if people == 1 else 1.0 if people == 2 else 0.8) * r.uniform(0.92, 1.08)
        y = 440 + r.randint(-40, 60) + (0 if people == 1 else 60)
        col = shade(b, 0.22 + 0.09 * (k % 2))
        d.ellipse([x - 90 * s, y - 115 * s, x + 90 * s, y + 105 * s], fill=col)
        d.rounded_rectangle([x - 190 * s, y + 130 * s, x + 190 * s, h + 300], radius=int(170 * s), fill=col)
        d.rectangle([x - 45 * s, y + 70 * s, x + 45 * s, y + 160 * s], fill=col)
    img.save(path, quality=90)


# Covers the cover check should complain about: (artist, index of the album).
SMALL_COVERS = {("Rustbelt Riot", 1), ("Pale Meridian", 0), ("Juniper Hollow", 0), ("Nico Brandt Quartet", 1)}
FRAMED_COVERS = {("Obsidian Hammer", 1)}
PEOPLE = {"Kestrel Static": 2, "The Lowtide Orchestra": 4, "Juniper Hollow": 3, "Nico Brandt Quartet": 4,
          "Velour Skies": 2, "Saffron Avenue": 4, "Bluebell Engine": 3, "Iron Lantern": 4, "Grave Orchard": 4,
          "Kunterbunt Kapelle": 3, "Tannenglanz Ensemble": 4, "Rustbelt Riot": 3, "Wanderlust Strings": 2,
          "Obsidian Hammer": 3, "Die Wolkenschafe": 3, "Mimi und die Mondmäuse": 3}

# Untidy names and left-over files, for Administration, Clean up.
MESSY = ["{n:02d} - {t} (1).mp3", "track{n:02d}.mp3", "{n:02d}_{u}.mp3", "{n}. {t} [320kbps].mp3"]
MESSY_ALBUMS = {("Marlow Quist", 1), ("Coda Rook", 0), ("Saffron Avenue", 0)}

# Folders in the download folder, for Administration, Download folder.
LEFTOVERS = [("Ondine Vale - Tidewater Sessions (2016) [MP3]", "Ondine Vale", "Tidewater Sessions", 8),
             ("Juniper.Hollow-Porch.Songs-2012", "Juniper Hollow", "Porch Songs", 7),
             ("old stuff/Velour Skies - Afterglow", "Velour Skies", "Afterglow", 9),
             ("The Paper Foxes - Little Atlas", "The Paper Foxes", "Little Atlas", 6),
             ("Coda Rook - Basement Tapes Vol. 2", "Coda Rook", "Basement Tapes Vol. 2", 10),
             ("unsorted/mixtape 2009", "Various", "Mixtape 2009", 5)]

LENGTHS = [162, 178, 185, 194, 201, 213, 224, 236, 247, 258, 274, 301]


def singular(word):
    return {"Stories": "Story", "Echoes": "Echo"}.get(word, word.rstrip("s"))


def bases(out):
    """A few quiet tones of song length; every song is a copy of one with its own tags."""
    d = os.path.join(out, "bases")
    os.makedirs(d, exist_ok=True)
    scale = [220, 246.94, 277.18, 293.66, 329.63, 369.99, 415.3, 440, 493.88, 554.37, 261.63, 196]
    paths = []
    for i, (freq, dur) in enumerate(zip(scale, LENGTHS)):
        p = os.path.join(d, f"{i}.mp3")
        f = f"aevalsrc='0.08*sin(2*PI*{freq}*t)+0.04*sin(2*PI*{freq*1.5:.2f}*t)*sin(2*PI*0.5*t)':d={dur}:s=22050"
        subprocess.run(["ffmpeg", "-y", "-loglevel", "error", "-f", "lavfi", "-i", f, "-c:a", "libmp3lame", "-b:a", "32k", p], check=True)
        paths.append(p)
    return paths


def song(base, path, title, artist, album, n, year, genre, **more):
    cmd = ["ffmpeg", "-y", "-loglevel", "error", "-i", base, "-map_metadata", "-1", "-c", "copy", "-fflags", "+bitexact",
           "-id3v2_version", "3"]
    for k, v in (("title", title), ("artist", artist), ("album_artist", artist), ("album", album),
                 ("track", str(n)), ("date", str(year)), ("genre", genre), *more.items()):
        cmd += ["-metadata", f"{k}={v}"]
    subprocess.run(cmd + [path], check=True)


def main(out):
    music = os.path.join(out, "music"); arts = os.path.join(out, "artists")
    os.makedirs(arts, exist_ok=True)
    used, bios = set(), {}
    tones = bases(out)
    albums = 0
    for i, (name, genre, bio, *extra) in enumerate(ARTISTS):
        nalb, genres, words = (extra + [None, None, None])[:3] if extra else (None, None, None)
        wa, wb = words if words else (WORDS_A, WORDS_B)
        portrait(os.path.join(arts, f"{i + 1}.jpg"), PALETTES[i % len(PALETTES)], i, PEOPLE.get(name, 1))
        bios[name] = bio
        for j in range(nalb or (3 if i % 3 else 2 + (i % 2))):
            while True:
                title = f"{random.choice(wa)} {random.choice(wb)}"
                if title not in used: used.add(title); break
            year = random.randint(2003, 2024)
            d = os.path.join(music, name, f"{title} ({year})"); os.makedirs(d, exist_ok=True)
            art = os.path.join(d, "cover.jpg")
            size = 320 if (name, j) in SMALL_COVERS else 600
            cover(art, PALETTES[(i + j * 5) % len(PALETTES)], i * 5 + j, title, name, size)
            if (name, j) in FRAMED_COVERS:
                framed = Image.new("RGB", (600, 600), "white")
                framed.paste(Image.open(art).resize((540, 540), Image.LANCZOS), (30, 30))
                framed.save(art, quality=90)
            ntr = random.randint(8, 11)
            tracks = set()
            for n in range(1, ntr + 1):
                while True:
                    t = f"{random.choice(wa)} {singular(random.choice(wb)) if not words else random.choice(wb)}"
                    if t not in tracks: tracks.add(t); break
                pattern = "{n:02d} {t}.mp3"
                if (name, j) in MESSY_ALBUMS and n % 2 == 0:
                    pattern = MESSY[(n // 2) % len(MESSY)]
                extra_tags = {"comment": "ripped with DemoRip"} if (name, j) in MESSY_ALBUMS else {}
                song(random.choice(tones), os.path.join(d, pattern.format(n=n, t=t, u=t.lower().replace(" ", "_"))),
                     t, name, title, n, year, genres[j] if genres else genre, **extra_tags)
            if (name, j) in MESSY_ALBUMS:
                for junk in ("Thumbs.db", ".DS_Store"):
                    open(os.path.join(d, junk), "wb").write(b"demo")
                for lyrics in ("old take.lrc", "bonus track.lrc"):  # lyrics without a song
                    open(os.path.join(d, lyrics), "w").write("[00:01.00] la la\n")
            albums += 1
    for d in ("Ondine Vale/Demos", "Kestrel Static/_incoming", "New folder"):
        os.makedirs(os.path.join(music, d), exist_ok=True)
    for folder, artist, album, ntr in LEFTOVERS:
        d = os.path.join(out, "downloads", folder); os.makedirs(d, exist_ok=True)
        for n in range(1, ntr + 1):
            t = f"{random.choice(WORDS_A)} {random.choice(WORDS_B)}"
            song(random.choice(tones), os.path.join(d, f"{n:02d} {t}.mp3"), t, artist, album, n, 2011, "Pop")
    # Old files: the download folder scan leaves out what is still changing.
    old = time.time() - 30 * 86400
    for root, _, files in os.walk(os.path.join(out, "downloads")):
        for f in files + ["."]:
            os.utime(os.path.join(root, f), (old, old))
    json.dump(bios, open(os.path.join(out, "artists.json"), "w"), indent=1)
    print("albums:", albums)


if __name__ == "__main__":
    main(sys.argv[1])
