// Takes the screenshots of the manual of a product from its demo
// (webui/webuitest/demo) with a local Chrome in headless mode. No other
// program is needed. docs/images/capture.mjs of the product names the shots.
//
// CHROME names the browser if it is not at the usual place.
import { spawn } from "node:child_process";
import { mkdirSync, mkdtempSync, readFileSync, readdirSync, renameSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";

const port = 19222;
const chrome = process.env.CHROME ?? (process.platform === "win32"
  ? "C:/Program Files/Google/Chrome/Application/chrome.exe" : "google-chrome");

const sleep = ms => new Promise(done => setTimeout(done, ms));

async function until(what, check, seconds) {
  for (let i = 0; i < seconds * 5; i++) {
    try { const value = await check(); if (value) return value; } catch { /* not yet */ }
    await sleep(200);
  }
  throw new Error(`${what} does not answer`);
}

function connect(url) {
  const socket = new WebSocket(url), open = new Map();
  let id = 0;
  socket.onmessage = event => {
    const message = JSON.parse(event.data), call = open.get(message.id);
    if (!call) return;
    open.delete(message.id);
    message.error ? call.reject(new Error(message.error.message)) : call.resolve(message.result);
  };
  const send = (method, params = {}) => new Promise((resolve, reject) => {
    open.set(++id, { resolve, reject });
    socket.send(JSON.stringify({ id, method, params }));
  });
  return new Promise((resolve, reject) => { socket.onopen = () => resolve(send); socket.onerror = reject; });
}

// capture takes the shots, or only those named in the arguments. root is the
// folder of the product, address that of its demo. A shot has a name, a path
// and options: height of the picture (0: whole page), width, dark, run: script
// in the page before the picture, fresh: before the commissioning, from: page
// and selector of the link to follow, add: what to append to it, form: page,
// field and value to save first, pdf: text of the page of the documentation.
export async function capture({ root, address, shots }) {
  const base = "http://" + address, only = process.argv.slice(2);

  async function take(send, language, [name, path, o]) {
    const run = async expression => {
      const { result, exceptionDetails } = await send("Runtime.evaluate", { expression, returnByValue: true });
      if (exceptionDetails) throw new Error(`${name}: ${exceptionDetails.exception?.description}`);
      return result.value;
    };
    const go = async target => {
      await run("window.old = true");
      await send("Page.navigate", { url: base + target });
      await until(target, () => run("!window.old && document.readyState === 'complete'"), 20);
      await sleep(400);
    };
    const width = o.width ?? 1440;
    const size = height => send("Emulation.setDeviceMetricsOverride", { width, height, deviceScaleFactor: 1.5, mobile: false });
    await send("Emulation.setEmulatedMedia", { features: [{ name: "prefers-color-scheme", value: o.dark ? "dark" : "light" }] });
    await size(800);
    if (o.from) {
      await go(o.from[0]);
      path = await run(`document.querySelector(${JSON.stringify(o.from[1])}).getAttribute("href")`) + (o.add ?? "");
    }
    if (o.pdf) {
      await go(path);
      await send("Browser.setDownloadBehavior", { behavior: "allow", downloadPath: work });
      await run(`document.querySelector('form[action="/documentation"]').requestSubmit()`);
      const found = await until("The documentation", () => readdirSync(work).find(f => f.endsWith(".pdf") && f !== "document.pdf"), 30);
      const file = join(work, "document.pdf");
      renameSync(join(work, found), file);
      // The content of the pages is not compressed: one stream for each page.
      const streams = readFileSync(file, "latin1").split("endstream").filter(s => s.includes("Tj") || s.includes("TJ"));
      const page = Math.max(1, streams.findIndex(s => s.includes(o.pdf)) + 1);
      path = null;
      await send("Page.navigate", { url: "about:blank" });
      await size(1230);
      await send("Page.navigate", { url: "file:///" + file.replaceAll("\\", "/") + "#toolbar=0&navpanes=0&view=Fit&page=" + page });
      await sleep(3000);
    }
    if (o.form) {
      await go(o.form[0]);
      await run(`(() => { const e = document.querySelector("main [name=${o.form[1]}]"); e.value = ${JSON.stringify(o.form[2])};
        e.dispatchEvent(new Event("input", { bubbles: true })); window.old = true; e.form.requestSubmit(); })()`);
      await sleep(1500);
      path = o.path;
    }
    if (path) await go(path);
    if (o.run) { await run(o.run); await sleep(300); }
    const full = path ? await run("document.documentElement.scrollHeight") : 1230;
    await size(Math.min(full, o.height ?? 1800));
    await sleep(300);
    const { data } = await send("Page.captureScreenshot", { format: "webp", quality: 82, ...(o.pdf && { clip: { x: 12, y: 2, width: 575, height: 813, scale: 1 } }) });
    const file = join(root, "docs", "images", language, name + ".webp");
    mkdirSync(dirname(file), { recursive: true });
    writeFileSync(file, Buffer.from(data, "base64"));
    console.log(language, name, full, Math.round(data.length * 3 / 4096) + " KB");
  }

  const work = mkdtempSync(join(tmpdir(), "gate-demo-"));
  const demo = join(work, process.platform === "win32" ? "demo.exe" : "demo");
  await new Promise((done, fail) => spawn("go", ["test", "-tags", "demo", "-c", "-o", demo, "./internal/web"], { cwd: root, stdio: "inherit" })
    .on("exit", code => code ? fail(new Error("the demo does not build")) : done()));
  const browser = spawn(chrome, ["--headless=new", `--remote-debugging-port=${port}`, `--user-data-dir=${join(work, "profile")}`, "--hide-scrollbars", "about:blank"], { stdio: "ignore" });
  try {
    const pages = await until("Chrome", async () => (await fetch(`http://127.0.0.1:${port}/json`)).json(), 20);
    const send = await connect(pages.find(p => p.type === "page").webSocketDebuggerUrl);
    for (const language of ["de", "en"]) for (const fresh of [true, false]) {
      const list = shots.filter(([name, , o]) => !!o.fresh === fresh && (!only.length || only.includes(name)));
      if (!list.length) continue;
      const env = { ...process.env, DEMO_LANG: language, DEMO_FRESH: fresh ? "1" : "" };
      const server = spawn(demo, ["-test.run", "TestDemo", "-test.timeout", "0"], { cwd: work, env, stdio: "inherit" });
      const ended = new Promise(done => server.on("exit", done));
      try {
        await until("The demo", async () => (await fetch(base)).ok, 90);
        for (const shot of list) await take(send, language, shot).catch(e => { console.error(language, shot[0], e.message); process.exitCode = 1; });
      } finally {
        server.kill();
        await ended;
      }
    }
  } finally {
    browser.kill();
    await sleep(1000);
    rmSync(work, { recursive: true, force: true, maxRetries: 5, retryDelay: 500 });
  }
}
