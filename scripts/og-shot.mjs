// Render the share image (brand/og.html, 1200x630) to docs/og.png, the README's banner, and to
// landing/assets/og.png, the landing page's og:image. Development-only. It embeds
// docs/screens/overview.png, so run it after scripts/screenshots.mjs.
import { webkit } from "playwright";
import { copyFile } from "node:fs/promises";
import path from "node:path";

const browser = await webkit.launch({ headless: true });
const page = await browser.newPage({ viewport: { width: 1200, height: 630 }, deviceScaleFactor: 1 });
await page.goto("file://" + path.resolve("brand/og.html"), { waitUntil: "networkidle" });
await page.waitForTimeout(200);
await page.screenshot({ path: "docs/og.png" });
await copyFile("docs/og.png", "landing/assets/og.png");
console.log("wrote docs/og.png and landing/assets/og.png");
await browser.close();
