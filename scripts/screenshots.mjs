// Renders the six product screens against a running server. This is a development tool, not part
// of the build. The README's and the docs site's pictures are taken on the Acme demo, so they show
// the stories the screens are built for, with "Invented data · Acme" in each page's top bar:
//
//   cardo-flash init --data-dir DIR --bind 127.0.0.1 --port 18083
//   cardo-flash demo seed --scenario acme --data-dir DIR
//   cardo-flash serve --data-dir DIR
//   CARDO_FLASH_URL=http://127.0.0.1:18083 CARDO_FLASH_ADMIN_TOKEN=<from init> \
//     npm run screenshots
//
// Optional: CARDO_FLASH_DEMO, the demo to switch to (acme by default; "off" shoots the live data,
// and then CARDO_FLASH_ME_TOKEN, a personal link's token, is needed for the private page);
// CARDO_FLASH_ARTIFACT, the artifact page to open (/artifacts/command/deploy-check on Acme); and
// CARDO_FLASH_BROWSER, webkit by default, or chromium where WebKit is not installed.
//
// The output is docs/screens/*.png at 1440x900, the size used in the README, and the same files in
// docs/site/assets/screens and landing/assets/screens for the docs site and the landing page. Then
// rerun scripts/og-shot.mjs, which puts the new Overview into the README's banner.
import { webkit, chromium } from "playwright";
import { mkdir, writeFile } from "node:fs/promises";
import path from "node:path";

const base = process.env.CARDO_FLASH_URL || "http://127.0.0.1:18083";
const admin = process.env.CARDO_FLASH_ADMIN_TOKEN;
const me = process.env.CARDO_FLASH_ME_TOKEN;
const demo = process.env.CARDO_FLASH_DEMO === "off" ? "" : process.env.CARDO_FLASH_DEMO || "acme";
const artifact = process.env.CARDO_FLASH_ARTIFACT || (demo ? "/artifacts/command/deploy-check" : "/artifacts/skill/bench-art-3");
const engine = process.env.CARDO_FLASH_BROWSER === "chromium" ? chromium : webkit;
if (!admin || (!demo && !me)) {
  console.error("set CARDO_FLASH_ADMIN_TOKEN (and CARDO_FLASH_ME_TOKEN with CARDO_FLASH_DEMO=off)");
  process.exit(2);
}

const outs = ["docs/screens", "docs/site/assets/screens", "landing/assets/screens"].map((d) => path.resolve(d));
for (const o of outs) await mkdir(o, { recursive: true });

const browser = await engine.launch({ headless: true });
const context = await browser.newContext({
  viewport: { width: 1440, height: 900 },
  deviceScaleFactor: 1,
});
const page = await context.newPage();

async function go(pathname) {
  await page.goto(base + pathname, { waitUntil: "networkidle" });
  await page.waitForTimeout(350);
}

async function shot(name) {
  const buf = await page.screenshot({ fullPage: false });
  for (const o of outs) await writeFile(path.join(o, name), buf);
  console.log("wrote", name);
}

// The login form mints the HttpOnly admin cookie for this browser context; /demo?on= then
// sets the demo cookie, so every page after it reads the demo's database.
await go("/login");
await page.fill('input[name="token"]', admin);
await Promise.all([page.waitForNavigation({ waitUntil: "networkidle" }), page.click('button[type="submit"]')]);
if (demo) await go("/demo?on=" + encodeURIComponent(demo));
await shot("overview.png");

await go("/artifacts");
await shot("artifacts.png");

// The picture is of "Did it help?", which sits under the reach chart: scroll it to the top.
await go(artifact);
await page.evaluate(() => {
  const help = document.getElementById("adHelp");
  if (help) window.scrollTo(0, help.getBoundingClientRect().top + window.scrollY - 24);
});
await shot("artifact-detail.png");

await go("/delivery");
await shot("delivery.png");

await go("/settings");
await shot("settings.png");

// On a demo, /demo/me is the invented engineer's page. On live data the private page uses its own
// bearer token, read from the fragment only (never sent in the URL the server sees).
if (demo) {
  await go("/demo/me");
} else {
  await go("/me#t=" + encodeURIComponent(me));
  await page.waitForSelector("#meTrendsBox svg", { timeout: 5000 }).catch(() => {});
}
await shot("me.png");

// One dark-theme image for the README's theme note.
await page.evaluate(() => {
  localStorage.setItem("cardo-theme", "dark");
  document.documentElement.dataset.theme = "dark";
});
await go("/");
await shot("overview-dark.png");

await browser.close();
