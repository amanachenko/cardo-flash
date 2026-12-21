// Capture the landing page at desktop and mobile widths. Development-only.
import { webkit } from "playwright";
import path from "node:path";

const browser = await webkit.launch({ headless: true });
const file = "file://" + path.resolve("landing/index.html");

const desktop = await browser.newPage({ viewport: { width: 1440, height: 1000 }, deviceScaleFactor: 1 });
const errors = [];
desktop.on("pageerror", (error) => errors.push(String(error)));
await desktop.goto(file, { waitUntil: "networkidle" });
await desktop.waitForTimeout(500);
await desktop.screenshot({ path: "landing/preview.png" });
await desktop.screenshot({ path: "landing/preview-full.png", fullPage: true });

const mobile = await browser.newPage({ viewport: { width: 390, height: 844 }, deviceScaleFactor: 1 });
await mobile.goto(file, { waitUntil: "networkidle" });
await mobile.waitForTimeout(300);
await mobile.screenshot({ path: "landing/preview-mobile.png" });

console.log("height", await desktop.evaluate(() => document.documentElement.scrollHeight));
console.log("errors", errors);
await browser.close();
