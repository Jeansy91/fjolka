# Requests and new releases

This page is for deciding who may get new music: approvals, limits, monitored artists and automatic downloads. What people do is described in [Requesting music](../user/requests.md). Searching and downloading must be set up, see [Downloads](downloads.md). Until Prowlarr and a download client are set up, Fjolka hides the **Requests** tab, this section and everything else that is only there to get new music.

![Administration, requests](../screenshots/admin-requests.png)

## How a wish works

1. Someone searches under **Requests** and presses **Request** (or **Wish**) on an album, or asks to monitor an artist.
2. If approval is needed, it waits for an admin.
3. An approved album appears under **Being searched** on the **Albums** tab. An approved artist is monitored.

Admin wishes are approved at once and have no limit.

## Approval and weekly limit

Set the defaults under **Administration › Requests**:

- **Approval (default for everyone):** **Admin approves** (default) or **Approve automatically**.
- **Wishes per member and week (default for everyone):** `0` means unlimited. It counts the last 7 days. Withdrawn wishes do not count.

For one person, open **Administration › People** and set **Wishes need approval** and **Weekly limit**. See [People and permissions](users.md).

## Decide on requests

Under **Requests**, the **Albums** tab starts with **Waiting for you**: open requests, imports to review and albums whose downloads failed. On a request, press **Approve** or **Reject**, with an optional reason. **Show all** opens the full list.

**Remove** takes a wish off the list. Removing an approved album also drops it from the wanted list, unless it is downloading or imported.

## Monitored artists

**Monitor artist** (members: **Request monitoring**) follows new releases. It does not fetch the old albums unless you tick **Also load older albums**.

On the **Artists** tab, admins switch per artist:

- **New:** new albums are searched on their release day.
- **Older albums:** all earlier studio albums missing from the library go on the wanted list. Live albums and compilations do not.

A member with a weekly limit who asks for older albums always needs approval. Older albums are searched only when nothing else is waiting. Switching **Older albums** off removes those not yet downloaded.

## New releases and upgrades

Under **Administration › Downloads**, card **New releases and upgrades**:

| Setting | Meaning |
|---|---|
| **Check for new releases** | every 6 or 12 hours, daily (default), every 3 days or weekly |
| **Parallel searches** | albums searched at once (default 3) |
| **Search new EPs automatically too** | off by default; singles and live albums are never searched this way |
| **Skip EPs that are fully on albums** | on by default; an EP is not loaded automatically when all its songs are on albums in the library. Wishes are always loaded |
| **Upgrades for the whole library** | also look for better copies of albums that were there before Fjolka |

Below this setting, **Skipped EPs** lists what was left out, with the albums the songs are on. **Load anyway** fetches the EP after all. While an album of the same artist is still being loaded, an automatic EP shows **Waiting for an album** under **Being searched**. More: [EPs that are on albums already](../acquisition.md#eps-that-are-on-albums-already). EPs that are in the library already are handled under [Tidy up](cleanup.md#singles-and-eps).

On the **Albums** tab, **Coming soon** and **Newly released** show what monitored artists bring out. Upgrades need **Look for upgrades** in the quality profile. On an album page, **Look for upgrade** marks one album.

## Release radar and weekly picks

Each person sees a release radar and weekly picks of albums outside the library on the Discover page. Both can be wished from there, with the same rules.

> **Note:** People without approval and without a weekly limit, which includes admins, get up to 3 albums a week from their picks downloaded automatically. This needs downloads to be set up. Each person can switch it off under **Settings › Playback**, **Load new music for my mixes automatically**. To prevent it for a member, require approval or set a weekly limit.

## Arrivals

People see their imported wishes of the last 30 days under **New in your library** on the Requests page. There is no e-mail or push message.

More detail: [Acquisition reference](../acquisition.md#rules-administration-requests), [new releases](../acquisition.md#new-releases-of-monitored-artists).
