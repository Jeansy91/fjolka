// Takes the README and handbook screenshots from the demo server that run.sh
// seeded (port 8095, plus an unused server on 8097 for the first-run page).
//   NODE_PATH=$(npm root -g) node screenshots.js OUT_DIR [NAME...]
const { chromium } = require('playwright');
const out = process.argv[2];
const only = process.argv.slice(3);
const B = 'http://localhost:8095';
const SETUP = 'http://localhost:8097';
const desktop = { viewport: { width: 1440, height: 900 } };
const phone = { viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true };

const wanted = (name) => !only.length || only.includes(name);

(async () => {
  const br = await chromium.launch({ args: ['--autoplay-policy=no-user-gesture-required'] });
  const contexts = [];

  // Stops the music and closes all pages, so no page shows "playing elsewhere".
  async function closeAll() {
    for (const c of contexts.splice(0)) {
      for (const p of c.pages()) {
        const pause = p.locator('footer button[aria-label="Pause"]');
        if (await pause.count()) await pause.first().click();
        await p.waitForTimeout(1500);
      }
      await c.close();
    }
  }

  async function open(opts, { mode = 'light', theme = 'nordlicht', locale = 'en', base = B, login = true } = {}) {
    const c = await br.newContext({ locale: locale === 'de' ? 'de-DE' : 'en-US', deviceScaleFactor: 2, ...opts });
    contexts.push(c);
    await c.addInitScript(([m, t, l]) => {
      localStorage.setItem('fjolka.mode', m);
      localStorage.setItem('fjolka.theme', t);
      localStorage.setItem('PARAGLIDE_LOCALE', l);
    }, [mode, theme, locale]);
    const p = await c.newPage();
    p.on('pageerror', (e) => console.log('page error:', e.message));
    p.on('response', (r) => r.status() >= 500 && console.log('HTTP', r.status(), r.url()));
    await p.goto(base + '/');
    await p.waitForTimeout(800);
    if (login) {
      await p.locator('input').first().fill('demo');
      await p.locator('input[type=password]').fill('demo-password-1');
      await p.keyboard.press('Enter');
      await p.waitForTimeout(2000);
    }
    return p;
  }

  async function settle(p, wait = 2000) {
    await p.waitForLoadState('networkidle').catch(() => {});
    await p.waitForTimeout(wait);
  }
  async function visit(p, path, wait) {
    await p.goto(p.url().replace(/^(https?:\/\/[^/]+).*/, '$1') + path);
    await settle(p, wait);
  }
  async function shot(p, name) {
    if (!wanted(name)) return;
    await p.mouse.move(0, 0);
    await p.evaluate(() => document.activeElement?.blur());
    await p.waitForTimeout(300);
    await p.screenshot({ path: `${out}/${name}.png` });
    console.log(name);
  }
  // A queue of songs from many albums: play the first daily mix.
  async function playMix(p, n = 0) {
    await visit(p, '/', 1500);
    await p.locator('.mix-row button[aria-label]').nth(n).click();
    await p.waitForTimeout(3500);
    await p.evaluate(() => scrollTo(0, 0));
  }
  const get = (p, path) => p.evaluate((u) => fetch(u).then((r) => r.json()), path);
  // Client-side navigation, so the player keeps playing.
  async function go(p, path, wait = 2000) {
    await p.evaluate((u) => {
      const a = document.createElement('a');
      a.href = u;
      document.body.append(a);
      a.click();
      a.remove();
    }, path);
    await settle(p, wait);
  }

  let p = await open(desktop);
  const albums = (await get(p, '/api/albums?limit=200')).items;
  const artists = (await get(p, '/api/artists?limit=200')).items;
  const artist = artists.find((a) => a.name === 'Juniper Hollow');
  const album = albums.find((a) => a.artist.name === 'Juniper Hollow');
  const found = await get(p, '/api/mixes');
  const mixes = found.items ?? found.mixes ?? found;
  const playlists = await get(p, '/api/playlists');
  const list = (playlists.items ?? playlists).find((x) => x.name === 'Sunday Morning');

  // The pages of the user guide, in both languages (settings-apps and library in English only).
  for (const locale of ['en', 'de']) {
    const suffix = locale === 'de' ? '-de' : '';
    if (locale === 'de') {
      await closeAll();
      p = await open(desktop, { locale });
    }
    await playMix(p);
    await shot(p, 'discover-light' + suffix);
    for (const [name, path] of [
      ['album', `/albums/${album.id}`],
      ['artist', `/artists/${artist.id}`],
      ['mix', `/mixes/${mixes[0].id}`],
      ['radio', '/radio'],
      ['settings-apps', '/settings/apps'],
      ['library', '/library'],
      ['playlist', `/playlists/${list.id}`],
      ['requests', '/requests'],
    ]) {
      if (suffix && (name === 'settings-apps' || name === 'library')) continue;
      await go(p, path);
      await shot(p, name + suffix);
    }
  }

  for (const [name, opts] of [
    ['discover-dark', { mode: 'dark' }],
    ['discover-dark-de', { mode: 'dark', locale: 'de' }],
    ['discover-glut', { theme: 'glut' }],
    ['discover-fjord', { theme: 'fjord' }],
  ]) {
    if (!wanted(name)) continue;
    p = await open(desktop, opts);
    await playMix(p);
    await shot(p, name);
  }

  if (wanted('mobile-discover-de')) {
    await closeAll();
    p = await open(phone, { locale: 'de' });
    await playMix(p);
    await shot(p, 'mobile-discover-de');
  }

  if (wanted('mobile-discover') || wanted('mobile-player')) {
    await closeAll();
    p = await open(phone);
    await playMix(p);
    await shot(p, 'mobile-discover');
    await p.locator('footer button[aria-label="Queue"]:visible, [aria-label="Player"] button[aria-label="Queue"]:visible').first().click();
    await p.waitForTimeout(1500);
    await shot(p, 'mobile-player');
  }

  await closeAll();

  // The handbook: every admin section in English and German. The number is how
  // far the page is scrolled, to show what matters.
  const admin = [
    ['admin-people', 'people', 0],
    ['admin-library', 'library', 0],
    ['admin-covers', 'covers', 420],
    ['admin-cleanup', 'cleanup', 560],
    ['admin-downloads', 'downloads', 0],
    ['admin-requests', 'requests', 0],
    ['admin-import-history', 'imports', 260],
    ['admin-leftovers', 'leftovers', 250],
  ];
  for (const locale of ['en', 'de']) {
    const suffix = locale === 'de' ? '-de' : '';
    if (admin.some(([name]) => wanted(name + suffix))) {
      p = await open(desktop, { locale });
      for (const [name, section, down] of admin) {
        if (!wanted(name + suffix)) continue;
        await visit(p, `/admin/${section}`, 3000);
        await p.evaluate((y) => scrollTo(0, y), down);
        await shot(p, name + suffix);
      }
    }
    if (wanted('setup' + suffix)) {
      p = await open(desktop, { locale, base: SETUP, login: false });
      await settle(p);
      await shot(p, 'setup' + suffix);
    }
  }
  await br.close();
})().catch((e) => {
  console.error(e);
  process.exit(1);
});
