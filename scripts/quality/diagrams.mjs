import { chromium } from "playwright-core";
import { existsSync, globSync, readFileSync } from "node:fs";
import { resolve } from "node:path";
import assert from "node:assert/strict";

const executablePath = [
  process.env.HALO_BROWSER,
  ...[process.env["ProgramFiles(x86)"], process.env.ProgramFiles, process.env.LOCALAPPDATA]
    .filter(Boolean)
    .flatMap(dir => ["Microsoft/Edge/Application/msedge.exe", "Google/Chrome/Application/chrome.exe"]
      .map(p => resolve(dir, p))),
  "/usr/bin/chromium", "/usr/bin/google-chrome",
].find(p => p && existsSync(p));
assert(executablePath, "请通过 HALO_BROWSER 指定 Edge 或 Chrome 可执行文件");
const browser = await chromium.launch({ executablePath, headless: true });
try {
  const page = await browser.newPage({ viewport: { width: 1280, height: 900 } });
  await page.route("**/*", route => route.abort());
  await page.addScriptTag({path: "node_modules/mermaid/dist/mermaid.min.js"});
  await page.evaluate(() => window.mermaid.initialize({
    startOnLoad: false, securityLevel: "strict", theme: "default",
  }));
  let count = 0;
  for (const path of globSync("docs/design/**/*.md").sort()) {
    const text = readFileSync(path, "utf8").replaceAll("\r\n", "\n");
    const blocks = [...text.matchAll(/^```mermaid\n([\s\S]*?)^```/gm)];
    assert.equal(blocks.length, text.match(/^```mermaid/gm)?.length ?? 0, path);
    for (const block of blocks) {
      const location = path + ":" + text.slice(0, block.index).split("\n").length;
      try {
        const size = await page.evaluate(async ({code, id}) => {
          const {svg} = await window.mermaid.render(id, code);
          document.body.innerHTML = svg;
          const el = document.querySelector("svg");
          if (!el || el.querySelector(".error-icon")) throw Error("图形渲染失败");
          const {width, height} = el.getBBox();
          document.body.replaceChildren();
          return [width, height];
        }, {code: block[1], id: "figure" + (++count)});
        assert(size.every(n => Number.isFinite(n) && n > 0), "图形无显示区域");
      } catch (error) {
        throw Error(location + "\n" + error.message);
      }
    }
  }
  assert(count > 0);
  console.log("Mermaid 渲染通过", count);
} finally {
  await browser.close();
}
