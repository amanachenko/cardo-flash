// Capture and smoke-test the documentation site. Development-only.
import { webkit } from "playwright";
import path from "node:path";

const root = path.resolve("docs/site");
const browser = await webkit.launch({ headless: true });
const pages = ["index", "what-is", "admin-install", "connect-developer", "dashboard", "settings", "privacy", "operations", "troubleshooting", "glossary", "reference"];
const errors = [];

for (const slug of pages) {
  const page = await browser.newPage({ viewport: { width: 1440, height: 1000 }, deviceScaleFactor: 1 });
  page.on("pageerror", (error) => errors.push(`${slug}: ${String(error)}`));
  page.on("console", (msg) => {
    if (msg.type() === "error") errors.push(`${slug}: ${msg.text()}`);
  });
  await page.goto("file://" + path.join(root, `${slug}.html`), { waitUntil: "networkidle" });
  await page.waitForTimeout(150);
  const info = await page.evaluate(() => ({
    title: document.title,
    h1: document.querySelectorAll("h1").length,
    sideLinks: document.querySelectorAll(".side-group a").length,
    toc: document.querySelectorAll(".toc a").length,
    images: Array.from(document.images).map((image) => ({ src: image.getAttribute("src"), width: image.naturalWidth })),
  }));
  if (info.h1 !== 1) errors.push(`${slug}: expected one h1, found ${info.h1}`);
  if (info.images.some((image) => !image.width)) errors.push(`${slug}: image failed to load`);
  console.log(slug, JSON.stringify(info));
  if (["index", "admin-install", "dashboard", "glossary"].includes(slug)) {
    await page.screenshot({ path: path.join(root, `preview-${slug}.png`), fullPage: false });
  }
  await page.close();
}

const mobile = await browser.newPage({ viewport: { width: 390, height: 844 }, deviceScaleFactor: 1 });
mobile.on("pageerror", (error) => errors.push(`mobile: ${String(error)}`));
await mobile.goto("file://" + path.join(root, "index.html"), { waitUntil: "networkidle" });
await mobile.waitForTimeout(200);
console.log("mobile", await mobile.evaluate(() => ({ width: innerWidth, height: innerHeight, h1: document.querySelectorAll("h1").length, menu: getComputedStyle(document.getElementById("menu")).display })));
await mobile.screenshot({ path: path.join(root, "preview-mobile.png") });
await mobile.close();

console.log("errors", errors);
await browser.close();
