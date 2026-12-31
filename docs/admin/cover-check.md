# Cover check and retouch

This page helps you find bad covers, fix them and remove the Parental Advisory logo. Nothing here changes a cover without your click.

![Cover check with findings](../screenshots/admin-covers.png)

## Cover check

Open **Administration › Cover check**. The check runs after scans and cover downloads, or when you press **Check now**. It looks at the cover each album shows right now.

It finds, among others:

| Finding | Meaning |
|---|---|
| **Too small** | shorter side below **Minimum resolution** (default 500 px) |
| **Upscaled** | a small picture that was enlarged |
| **JPEG artifacts**, **Blocky artifacts** | heavy compression |
| **Not square** | width and height differ by more than 2 % |
| **Border**, **Skewed** | the margin of a photographed or scanned cover |
| **Parental Advisory logo** | needs the retouch service |

Frames and plain backgrounds that are part of the design are left alone.

**Problems** come first, then **Hints**. The thresholds are careful, so some bad covers slip through. Details: [Cover check](../covercheck.md).

## Fix a cover

Each entry offers:

- **Find a better cover:** opens the cover picker, see [choose or upload a cover](metadata.md#choose-or-upload-a-cover).
- **Make square** for square problems.
- **Retouch** for a logo.
- **Ignore:** the album stays hidden until its cover changes. You find it in the **Ignored** tab.
- **Check again**.

Covers that could not be read are in the **Errors** tab.

## Import history

![Import history](../screenshots/admin-import-history.png)

**Administration › Import history** shows new albums with their covers, newest first: downloads, upgrades and imports from the download folder. It is separate from the findings above.

- Filter by **Open**, **Checked** or **All** and by period.
- **Go through** shows one cover after another, large. Press **Looks good** or **Replace cover**.
- **Also albums that didn't come in through Fjolka** adds what the scanner found.

A cover is open again when it changes or the album is imported again.

## Retouch (optional)

Fjolka first looks for a cover without the logo. Retouching is the fallback: a separate service finds the logo, also the older "Parental Guidance" one, and paints over it. The original is always kept.

### Set it up

1. In `.env` set `FJOLKA_RETOUCH_URL=http://retouch:8091`.
2. Run `docker compose --profile retouch up -d` with the repository's `compose.yaml`. If you wrote your own file, add the service from the [retouch reference](../retouch.md#enable).
3. The first start downloads a model of about 200 MB. The service needs about 1 GB of memory.
4. Under **Administration › Library**, card **Parental Advisory logos**, wait for **Retouch service: ready**.

> **Note:** The service has no login. Do not publish its port.

### Use it

1. Press **Check library**. This only makes proposals.
2. Under **To review**, compare before and after. **Apply**, **Discard** or **Edit** the frame.
3. For one album, use **Remove logo** on the cover button of the album page. If the logo is not found, draw the frame yourself.

**Restore original** on the same button brings the old cover back. Files in your music folder are not changed.
