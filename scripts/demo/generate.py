#!/usr/bin/env python3
"""Generate a small fictional music library (tones with tags, abstract covers)
and artist portraits for screenshots. Needs ffmpeg and Pillow.

    python3 generate.py OUT_DIR

Writes OUT_DIR/music/<Artist>/<Album>/NN Title.mp3 + cover.jpg, and
OUT_DIR/artists/<n>.jpg (portraits) plus OUT_DIR/artists.json (bios).
All names are made up; any resemblance to real acts is coincidence.
"""
import json, math, os, random, subprocess, sys
from PIL import Image, ImageDraw, ImageFilter

KIDS = (["Kleiner", "Bunter", "Lustiger", "Fröhlicher", "Müder", "Singender", "Tanzender", "Kleine"],
        ["Igel", "Regenbogen", "Traktor", "Mond", "Dackel", "Schmetterling", "Wolkenschaf", "Bär", "Pinguin", "Hase"])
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

def cover(path, pal, seed, size=600):
    r = random.Random(seed)
    a, b = pal
    img = Image.new("RGB", (size, size))
    px = img.load()
    ang = r.random() * math.pi
    for y in range(size):
        for x in range(size):
            t = ((x * math.cos(ang) + y * math.sin(ang)) / size) % 1.0
            t = min(1, max(0, (x * math.cos(ang) + y * math.sin(ang)) / (size * 1.4)))
            px[x, y] = tuple(int(a[i] * (1 - t) + b[i] * t) for i in range(3))
    d = ImageDraw.Draw(img, "RGBA")
    for _ in range(r.randint(4, 8)):
        c = tuple(r.choice([a, b, (255, 255, 255), (20, 20, 30)])) + (r.randint(50, 150),)
        x, y, s = r.randint(0, size), r.randint(0, size), r.randint(60, 280)
        kind = r.choice(["circle", "rect", "ring", "tri"])
        if kind == "circle": d.ellipse([x - s, y - s, x + s, y + s], fill=c)
        elif kind == "rect": d.rectangle([x - s, y - s // 2, x + s, y + s // 2], fill=c)
        elif kind == "ring": d.ellipse([x - s, y - s, x + s, y + s], outline=c, width=r.randint(8, 30))
        else: d.polygon([(x, y - s), (x - s, y + s), (x + s, y + s)], fill=c)
    img.filter(ImageFilter.GaussianBlur(1.2)).save(path, quality=88)

def portrait(path, pal, seed):
    cover(path, pal, seed + 1000, 500)

def tone(path, title, artist, album, n, year, genre, freq, dur, cov=None):
    f = f"aevalsrc='0.22*sin(2*PI*{freq}*t)+0.10*sin(2*PI*{freq*1.5:.2f}*t)*sin(2*PI*0.5*t)+0.06*sin(2*PI*{freq*2:.2f}*t)':d={dur}:s=44100"
    af = f"afade=t=in:d=0.5,afade=t=out:st={dur-1.5}:d=1.5"
    cmd = ["ffmpeg", "-y", "-loglevel", "error", "-f", "lavfi", "-i", f, "-af", af, "-c:a", "libmp3lame", "-b:a", "128k",
           "-id3v2_version", "3"]
    for k, v in (("title", title), ("artist", artist), ("album_artist", artist), ("album", album),
                 ("track", str(n)), ("date", str(year)), ("genre", genre)):
        cmd += ["-metadata", f"{k}={v}"]
    subprocess.run(cmd + [path], check=True)

def main(out):
    music = os.path.join(out, "music"); arts = os.path.join(out, "artists")
    os.makedirs(arts, exist_ok=True)
    used, bios = set(), {}
    scale = [220, 246.94, 277.18, 293.66, 329.63, 369.99, 415.3, 440, 493.88, 554.37]
    albums = 0
    for i, (name, genre, bio, *extra) in enumerate(ARTISTS):
        nalb, genres, words = (extra + [None, None, None])[:3] if extra else (None, None, None)
        wa, wb = words if words else (WORDS_A, WORDS_B)
        pal = PALETTES[i % len(PALETTES)]
        portrait(os.path.join(arts, f"{i + 1}.jpg"), pal, i)
        bios[name] = bio
        for j in range(nalb or (2 if i % 3 else 1 + (i % 2) + 1)):
            while True:
                title = f"{random.choice(wa)} {random.choice(wb)}"
                if title not in used: used.add(title); break
            year = random.randint(2003, 2024)
            d = os.path.join(music, name, f"{title} ({year})"); os.makedirs(d, exist_ok=True)
            cover(os.path.join(d, "cover.jpg"), PALETTES[(i + j * 5) % len(PALETTES)], i * 10 + j)
            ntr = random.randint(6, 9)
            for n in range(1, ntr + 1):
                t = f"{random.choice(wa)} {random.choice(wb).rstrip('s') if not words else random.choice(wb)}"
                tone(os.path.join(d, f"{n:02d} {t.replace('/', '-')}.mp3"), t, name, title, n, year, genres[j] if genres else genre,
                     random.choice(scale) * random.choice([0.5, 1, 1, 2]), random.randint(10, 16))
            albums += 1
    json.dump(bios, open(os.path.join(out, "artists.json"), "w"), indent=1)
    print("albums:", albums)

if __name__ == "__main__":
    main(sys.argv[1])
