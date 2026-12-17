const { chromium } = require('playwright');
const out = process.argv[2];
const B = 'http://localhost:8095';
(async () => {
  const br = await chromium.launch();
  async function ctx(opts, mode) {
    const c = await br.newContext({ locale: 'en-US', deviceScaleFactor: 1, ...opts });
    await c.addInitScript((m) => { localStorage.setItem('fjolka.mode', m); localStorage.setItem('PARAGLIDE_LOCALE', 'en'); }, mode);
    const p = await c.newPage();
    await p.goto(B + '/'); await p.waitForTimeout(800);
    if (await p.locator('input[type=password]').count()) {
      await p.locator('input').first().fill('demo'); await p.locator('input[type=password]').fill('demo-password-1');
      await p.keyboard.press('Enter'); await p.waitForTimeout(1500);
    }
    return p;
  }
  async function shot(p, path, name, wait=2500) {
    await p.goto(B + path); await p.waitForTimeout(wait);
    await p.screenshot({ path: `${out}/${name}.png` });
  }
  const d = { viewport: { width: 1440, height: 900 } };
  let p = await ctx(d, 'light');
  async function playShot(p, path, name, btn) {
    await p.goto(B + path); await p.waitForTimeout(2000);
    await p.getByRole('button', { name: btn }).first().click(); await p.waitForTimeout(3500);
    await p.screenshot({ path: `${out}/${name}.png` });
  }
  await playShot(p, '/', 'discover', /^Play$/);
  await p.goto(B + '/albums/6'); await p.waitForTimeout(1500);
  await p.getByRole('button', { name: /Play all/ }).click(); await p.waitForTimeout(4000);
  await p.screenshot({ path: `${out}/album.png` });
  await p.setViewportSize({ width: 1440, height: 1450 });
  await shot(p, '/artists/5', 'artist');
  await p.setViewportSize({ width: 1440, height: 900 });
  await playShot(p, '/mixes/1', 'mix', /Play/);
  await shot(p, '/radio', 'radio');
  await shot(p, '/settings/apps', 'settings-apps');
  p = await ctx(d, 'dark');
  await playShot(p, '/', 'discover-dark', /^Play$/);
  p = await ctx({ viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true }, 'light');
  await playShot(p, '/', 'mobile-discover', /^Play$/);
  await br.close();
})();
