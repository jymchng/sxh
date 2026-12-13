// Usage: node render.js [--chat] chart.html|chart.svg [out.png]: a 400px-wide PNG at 2.5x,
// with warnings. --chat adds a page shell and prints a data URI when nothing is wrong.
const CHAT_HEAD = `<style>
body{margin:0;box-sizing:border-box;height:300px;padding:12px 14px;display:flex;flex-direction:column;
  background:#fff;color:#666;font:11px/1.3 system-ui,sans-serif;text-wrap:balance}
h1{margin:0;color:#191919;font-size:15px} p{margin:2px 0}
svg{flex:1;min-height:0;width:100%;fill:#666;font-size:10px}
text:not([fill^="#fff" i],[fill="white"],[stroke]){paint-order:stroke;stroke:#fff;stroke-width:3px;stroke-linejoin:round}
</style><script type="module">
const svg=document.querySelector("svg"), {width:W,height:H}=svg.getBoundingClientRect();
const add=(tag,at,s="")=>{const e=document.createElementNS(svg.namespaceURI,tag);
  for(const k in at)e.setAttribute(k,at[k]);e.textContent=s;return svg.appendChild(e)};
const text=(x,y,s,anchor="start",at)=>add("text",{x,y,"text-anchor":anchor,...at},s);
const scale=(d0,d1,r0,r1)=>v=>r0+(v-d0)/(d1-d0)*(r1-r0);
Object.assign(window,{svg,W,H,add,text,scale});
</script>`;
const CHAT_TAIL = `<script type="module">
svg.append(...svg.querySelectorAll(":scope>text"));
const b=svg.getBBox(), x=Math.min(0,b.x), y=Math.min(0,b.y);
svg.setAttribute("viewBox",[x,y,Math.max(W,b.x+b.width)-x,Math.max(H,b.y+b.height)-y]);
</script>`;
(async () => {
  const { existsSync, readFileSync, writeFileSync } = await import("node:fs");
  const { createRequire } = await import("node:module");
  const { delimiter, resolve } = await import("node:path");
  const chat = process.argv[2] === "--chat";
  const [file, out = `${file}.png`] = process.argv.slice(chat ? 3 : 2);
  let html = readFileSync(file, "utf8");
  if (chat) html = CHAT_HEAD + html + CHAT_TAIL;
  let browser;
  try {
    // Only NODE_PATH: a project or temp folder could hold a planted Playwright.
    const found = (process.env.NODE_PATH ?? "")
      .split(delimiter)
      .map((dir) => dir && resolve(dir, "playwright"))
      .find((dir) => dir && existsSync(dir));
    if (!found) throw new Error("Playwright is not on NODE_PATH");
    browser = await createRequire(found)(found).chromium.launch();
  } catch (e) {
    const why = String(e.message).split("\n")[0];
    const whole = chat ? `${out}.html` : file;
    if (chat)
      writeFileSync(whole, `<!doctype html><meta charset="utf-8">${html}`);
    console.error(
      `render: could not start a browser (${why}). Render ${whole} with any other tool, 400 CSS px wide at 2.5x.`,
    );
    process.exit(1);
  }
  const page = await browser.newPage({
    viewport: { width: 400, height: 300 },
    deviceScaleFactor: 2.5,
    // Chat charts can quote other people's text, so they get no network.
    offline: chat,
  });
  const errors = [];
  page.on("pageerror", (e) => errors.push(`script error: ${e.message}`));
  const style = /\.svg$/i.test(file)
    ? "<style>body{margin:0}body>svg{display:block;width:100%;height:auto}</style>"
    : "";
  // Not page.goto: a file:// page could draw other local files into the image.
  await page.setContent(`<!doctype html><meta charset="utf-8">${style}${html}`);
  const { height, notes } = await page.evaluate((chat) => {
    const root = document.documentElement;
    let bottom = root.getBoundingClientRect().height;
    let min = Infinity;
    const cut = [];
    for (const el of document.querySelectorAll("body *")) {
      const own = [...el.childNodes].some(
        (n) => n.nodeName === "#text" && n.data.trim(),
      );
      if (!el.checkVisibility()) continue;
      const r = el.getBoundingClientRect();
      if (!el.ownerSVGElement) bottom = Math.max(bottom, r.bottom);
      if (!own) continue;
      const m = el.getScreenCTM?.();
      const scale = m ? Math.hypot(m.a, m.b) : 1;
      min = Math.min(min, parseFloat(getComputedStyle(el).fontSize) * scale);
      const box = el.ownerSVGElement?.getBoundingClientRect();
      if (
        box &&
        (r.left < box.left - 2 ||
          r.right > box.right + 2 ||
          r.top < box.top - 4 ||
          r.bottom > box.bottom + 4)
      )
        cut.push(el.textContent.trim());
    }
    const height = Math.ceil(Math.min(bottom, root.scrollHeight)) || 1;
    const lost = [...document.querySelectorAll("[src], link[href]")]
      .map((e) => e.getAttribute("src") ?? e.getAttribute("href"))
      .filter((url) => !/^(https?:|data:|blob:|#)/i.test(url));
    const notes = [];
    const fix = chat ? ", so shorten labels or keep marks inside W x H" : "";
    if (min < (chat ? 9 : Infinity))
      notes.push(`smallest text ${min.toFixed(1)}px${fix}`);
    if (cut.length) notes.push(`off the canvas: ${JSON.stringify(cut)}`);
    if (root.scrollWidth > 400)
      notes.push(
        `the page is ${root.scrollWidth}px wide, so its right side is cut`,
      );
    if (chat && height > 320)
      notes.push(
        `it is ${height}px tall and chat will crop it, so fit it in 300px: trim the text or show fewer rows`,
      );
    if (lost.length)
      notes.push(
        `local files don't load (${lost.join(", ")}), so put the chart's own CSS and JS in the file`,
      );
    return { height, notes };
  }, chat);
  const clip = { x: 0, y: 0, width: 400, height };
  const png = await page.screenshot({
    path: out,
    clip,
    fullPage: true,
    animations: "disabled",
  });
  await browser.close();
  const said = [...errors, ...notes].join("; ");
  console.log(
    chat && !said
      ? `data:image/png;base64,${png.toString("base64")}`
      : `${out}: ${said}`,
  );
})();
