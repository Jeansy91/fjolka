-- Artist biographies and photos, looked up through MusicBrainz, Wikidata,
-- Wikipedia and fanart.tv for artists with a MusicBrainz ID.
--
-- A row exists once the job has looked at the artist; checked_at says when,
-- and the lookup is repeated after about 90 days. Failed lookups leave no row
-- (or an old one), so the next run tries again.
--
--   bio_de, bio_en        plain-text summary of the Wikipedia article
--   wikipedia_de/en_url   the article, shown as the source of the text
--   website               official website (Wikidata, else MusicBrainz)
--   image_source          'fanart' (artistthumb) or 'wikipedia' (article image)
--   image_path            file name inside the artists cache dir
--   image_url             where the image was downloaded from
--   image_credit_url      page that credits the image (Wikipedia article, fanart.tv)
--   image_rev             grows when the stored image changes; part of the image URL
--   background_url        fanart.tv artistbackground, only remembered for now

CREATE TABLE artist_info (
    artist_id        bigint PRIMARY KEY REFERENCES artists (id) ON DELETE CASCADE,
    wikidata_qid     text,
    bio_de           text,
    bio_en           text,
    wikipedia_de_url text,
    wikipedia_en_url text,
    website          text,
    image_source     text CHECK (image_source IN ('fanart', 'wikipedia')),
    image_path       text,
    image_url        text,
    image_credit_url text,
    image_rev        int NOT NULL DEFAULT 0,
    background_url   text,
    checked_at       timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX artist_info_checked_idx ON artist_info (checked_at);
