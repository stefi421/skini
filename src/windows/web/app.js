"use strict";
const $ = id => document.getElementById(id);
const token = new URLSearchParams(location.search).get("t") || "";
let PHONE = false, LOCAL = false;
let NOPC = "Can't reach your PC. Check that Skini is open there and both are on the same Wi-Fi.";
const api = async (path, body) => {
  const r = await fetch("/api/" + path, {method: body === undefined ? "GET" : "POST", headers: {"X-Token": token}, body: body === undefined ? undefined : JSON.stringify(body)})
    .catch(() => { throw new Error(PHONE ? NOPC : "Skini has closed. Start it again."); });
  const d = await r.json().catch(() => ({error: "Something went wrong. Restart Skini."}));
  if (!r.ok) throw new Error(d.error);
  return d;
};

let FORMATS = {
  video: [["mp4", "Plays everywhere and works best for editing."], ["mkv", "Highest quality, but some apps can't open it."], ["webm", "Smaller file, made for the web."]],
  audio: [["mp3", "Plays everywhere."], ["wav", "For editing. Large file."], ["m4a", "Original audio with no conversion. Fastest."], ["flac", "No further quality loss, smaller than WAV."], ["opus", "Original audio in the smallest file."]],
};
let VQ = [["best", "Best"], ["2160", "4K"], ["1440", "1440p"], ["1080", "1080p"], ["720", "720p"], ["480", "480p"], ["360", "360p"]];
const AQ = ["320", "256", "192", "128"];

// items su klipovi spremni za skidanje; sent znači da su već poslati, pa sledeći link počinje novu grupu.
let S, folders = [], items = [], sent = false, listId = "", info = null, seq = 0, cut = null, lastClip = "";
const titles = new Map(); // nazivi klipova koji još čekaju red
const isYT = id => /^[\w-]{11}$/.test(id);
const watch = id => isYT(id) ? "https://www.youtube.com/watch?v=" + id : id;
// Naziv dok naslov ne stigne
const label = id => isYT(id) ? "youtu.be/" + id : /tiktok/.test(id) ? "TikTok video" : /instagram/.test(id) ? "Instagram video" : "Facebook video";
const ICON = {
  video: "M4 6.5A2.5 2.5 0 0 1 6.500 4h11A2.5 2.5 0 0 1 20 6.500v11a2.5 2.5 0 0 1-2.500 2.500h-11A2.5 2.5 0 0 1 4 17.500zM10 8.800v6.400l5.200-3.200z",
  audio: "M4 10v4M8 7v10M12 4v16M16 8v8M20 10.500v3", close: "M6 6l12 12M18 6L6 18", folder: "M3.500 7a2 2 0 0 1 2-2h4l2 2.500h7a2 2 0 0 1 2 2V17a2 2 0 0 1-2 2h-13a2 2 0 0 1-2-2z",
};
function icon(n) {
  const s = document.createElementNS("http://www.w3.org/2000/svg", "svg"), p = document.createElementNS(s.namespaceURI, "path");
  s.setAttribute("viewBox", "0 0 24 24"); s.setAttribute("aria-hidden", "true"); p.setAttribute("d", ICON[n]); s.append(p);
  return s;
}
// edit je klip iz grupe čija se podešavanja upravo menjaju; isti ekran tada menja samo njega.
let edit = null;
const st = () => edit || S, one = () => !!edit || items.length === 1;
const cur = () => st()[st().mode];
const save = () => edit ? 0 : PHONE ? keepLocal() : api("settings", S).catch(e => say(e.message));
const keepLocal = () => { try { localStorage.setItem("skini", JSON.stringify(S)); } catch {} };
const say = t => { $("msg").textContent = t || ""; };
const size = b => b >= 1e9 ? (b / 1e9).toFixed(1) + " GB" : b >= 1e7 ? Math.round(b / 1e6) + " MB" : (b / 1e6).toFixed(1) + " MB";
const clock = s => { s = Math.round(s); const h = s / 3600 | 0, m = s / 60 % 60 | 0, z = String(s % 60).padStart(2, "0"); return h ? `${h}:${String(m).padStart(2, "0")}:${z}` : `${m}:${z}`; };
const make = (tag, cls, text) => { const e = document.createElement(tag); if (cls) e.className = cls; if (text !== undefined) e.textContent = text; return e; };

// Isti talas je na početnom ekranu i na slici u režimu Glas.
for (let i = 0; i < 40; i++) {
  const b = make("b"), t = i / 39, w = make("b");
  const h = .16 + .78 * Math.abs(Math.sin(i * 1.9) * .55 + Math.sin(i * .73) * .45) * Math.sin(Math.PI * (t * .86 + .07));
  w.style.setProperty("--h", h); w.style.setProperty("--d", Math.abs(i - 19.5) * 14 + "ms");
  $("wave").append(w);
  b.style.backgroundPosition = t * 100 + "% 50%";
  b.style.setProperty("--y", (1 - h) * 50 + "%");
  $("pic").querySelector(".bars").append(b);
}

function radios(box, name, opts, value, pick) {
  box.replaceChildren(...opts.map(o => {
    const l = make("label"), i = make("input", "r"), s = make("span", "", o.label);
    if (o.icon) s.prepend(icon(o.icon));
    i.type = "radio"; i.name = name; i.value = o.value; i.checked = o.value === value; i.disabled = !!o.off;
    i.onchange = () => { slide(box, opts, o.value); pick(o.value); save(); };
    l.append(i, s);
    return l;
  }));
  slide(box, opts, value);
}
function slide(box, opts, value) {
  box.style.setProperty("--n", opts.length);
  box.style.setProperty("--i", Math.max(0, opts.findIndex(o => o.value === value)));
}

const part = () => cut && info ? (cut[1] - cut[0]) / info.duration : 1;
function estimate() {
  if (!info || !one()) return 0;
  const e = wholeSize() * part(), l = st().limit * 1e6;
  return l ? Math.min(e, l) : e;
}
// Šta će se desiti sa klipom da stane u granicu. Isto računa i sam program pri skidanju.
function fitHint() {
  const s = st(), c = cur(), room = s.limit * 97e4, p = part();
  if (!s.limit || !info || !one() || !info.duration) return "";
  const under = e => e * p <= room, full = wholeSize(), mb = `${s.limit} MB`;
  if (!full || under(full)) return "";
  let last = full;
  if (s.fit === "quality" && s.mode === "video") for (const q of info.qualities) {
    if (c.quality !== "best" && +q.value > +c.quality) continue;
    last = q.size[c.format];
    if (under(last)) return `${q.label} is the best that fits in ${mb}.`;
  }
  if (s.fit === "quality" && s.mode === "audio" && c.format === "mp3") for (const q of AQ) if (+q <= +c.quality) {
    last = q * 125 * info.duration;
    if (under(last)) return `${q} kbps is the best that fits in ${mb}.`;
  }
  return `Only about the first ${clock(room / last * info.duration)} fits in ${mb}${s.fit === "quality" && last < full ? ", even at the lowest quality" : ""}.`;
}
function wholeSize() {
  const c = cur();
  if (st().mode === "audio") {
    if (c.format === "mp3") return c.quality * 125 * info.duration;
    if (c.format === "wav") return 192000 * info.duration;
    return info.audio[c.format] || 0;
  }
  const q = c.quality === "best" ? info.qualities[0] : info.qualities.find(x => +x.value <= +c.quality);
  return q ? q.size[c.format] : 0;
}

function drawFormats() {
  $("fbox").hidden = FORMATS[st().mode].length < 2;
  radios($("formats"), "format", FORMATS[st().mode].map(([v]) => ({value: v, label: v.toUpperCase()})), cur().format, v => { cur().format = v; drawQualities(); drawInfo(); });
}
function drawQualities() {
  const c = cur(), audio = st().mode === "audio";
  $("qbox").hidden = audio && c.format !== "mp3";
  let opts;
  if (audio) opts = AQ.map(v => ({value: v, label: v + " kbps"}));
  else {
    const have = info && info.qualities.length ? info.qualities : null;
    opts = VQ.map(([v, label]) => {
      const q = have && have.find(x => x.value === v);
      const fps = q && q.label.split("p")[1];
      return {value: v, label: label + (fps ? (label.endsWith("p") ? "" : " ") + fps : ""), off: have && v !== "best" && !q && v !== c.quality};
    });
    if (have && have[0].value === "4320") opts.splice(1, 0, {value: "4320", label: "8K"});
  }
  radios($("qualities"), "quality", opts, c.quality, v => { c.quality = v; drawInfo(); });
}
function drawInfo() {
  const c = cur(), top = info && info.qualities[0];
  let h = FORMATS[st().mode].find(f => f[0] === c.format)[1];
  const mode = st().mode, lim = fitHint();
  if (mode === "video" && top && c.quality !== "best" && +top.value < +c.quality) h = `This video tops out at ${top.label}, so you'll get that.`;
  else if (mode === "video" && c.format === "mp4" && (c.quality === "best" ? !top || +top.value > 1080 : +c.quality > 1080)) h = "Above 1080p YouTube has no H.264, so older editing apps may not open the file.";
  if (PHONE && mode === "video" && !cut) h = h.startsWith("This video tops") ? h : "Opens in Photos and Files.";
  if (cut && LOCAL) h = "Downloads the whole thing first, then cuts it. Use Wi-Fi for long videos.";
  else if (cut && mode === "video") h = "Clips keep the original quality and may start a second or two early.";
  $("hint").textContent = lim || h;
  const n = edit ? 1 : items.length, e = estimate();
  $("goText").textContent = edit ? "Done" : n > 1 ? `Download all ${n}` : cut ? "Download clip" : mode === "audio" ? "Download audio" : "Download video";
  $("goSize").textContent = e ? "about " + size(e) : "";
  $("easyV").textContent = n > 1 ? `All ${n}, picture and sound` : "Picture and sound";
  $("easyA").textContent = n > 1 ? `All ${n}, sound only` : "Sound only";
}
function drawFolder() {
  const sel = $("folder"), p = cur().folder, opts = folders.map(f => new Option(f.name, f.path));
  if (!folders.some(f => f.path === p)) opts.unshift(new Option(p, p));
  opts.push(new Option("Choose another folder…", "?"));
  sel.replaceChildren(...opts);
  sel.value = p;
  sel.title = p;
}
// Jednostavan ekran: link, pa samo Video ili Audio. Svi izbori su iza jednog dugmeta.
function drawMode() {
  document.body.classList.toggle("simple", !S.full && !edit);
  $("swap").hidden = !!edit;
  $("swap").textContent = S.full ? "Simple view" : "More options";
}
$("swap").onclick = () => { S.full = !S.full; cut = null; drawCut(); drawInfo(); drawMode(); save(); };
async function send(mode, choice) {
  // Dupli klik ne sme da skine isto dva puta, ali drugačiji izbor odmah prolazi.
  const key = JSON.stringify([items.map(x => [x.id, x.own]), mode, choice]);
  if (!items.length || key === adding) return false;
  adding = key;
  setTimeout(() => { if (adding === key) adding = ""; }, 900);
  let bad = "";
  const many = items.length > 1, base = many || S.full ? lim(S) : {};
  let todo = items.map(x => {
    const own = many && x.own, o = own && own.set, m = o && (S.full || o.moded) ? o.mode : mode, q = {mode: m, choice: o ? {...o[m], ...lim(o)} : {...base, ...choice}};
    if (own && own.cut) [q.choice.start, q.choice.end] = own.cut;
    return {x, q, key: JSON.stringify(q)};
  });
  // Kad posle skidanja grupe promeniš samo jedan klip, ponovo ide samo on.
  if (todo.some(t => t.x.did !== t.key)) todo = todo.filter(t => t.x.did !== t.key);
  for (const {x, q, key} of todo) try { await api("download", {url: watch(x.id), title: x.title || "", ...q}); x.did = key; } catch (e) { bad = bad || e.message; }
  say(bad);
  if (bad) return false;
  sent = true;
  setTimeout(() => $("jobs").scrollIntoView({behavior: "smooth", block: PHONE || items.length > 1 ? "start" : "nearest"}), 350);
  return true;
}
const lim = s => s.limit ? {limit: s.limit, fit: s.fit} : {};
const easyChoice = mode => ({...(mode === "video" ? {quality: "1080", format: "mp4"} : {quality: "320", format: LOCAL ? "m4a" : "mp3"}), ...(PHONE ? {} : {folder: S[mode].folder})});
const easy = mode => send(mode, easyChoice(mode));
$("easyVideo").onclick = () => easy("video");
$("easyAudio").onclick = () => easy("audio");

// Najveća veličina po klipu: za celu grupu stoji iznad klipova, za jedan klip u njegovim podešavanjima.
function drawLimit() {
  $(one() ? "limPanel" : "limHere").append($("lim"));
  if (document.activeElement !== $("limit")) $("limit").value = st().limit || "";
  $("fit").value = st().fit; $("fitBox").hidden = !st().limit;
}
$("limit").oninput = () => {
  const v = +$("limit").value.replace(/\D/g, "");
  st().limit = v >= 5 ? Math.min(v, 100000) : 0;
  $("fitBox").hidden = !st().limit; drawInfo(); save();
};
$("limit").onblur = drawLimit;
$("limit").onkeydown = e => { if (e.key === "Enter") { e.preventDefault(); e.target.blur(); } };
$("fit").onchange = () => { st().fit = $("fit").value; drawInfo(); save(); };

// Podešavanja jednog klipa iz grupe. Pamti se samo ono što odstupa od grupe.
const groupSet = () => JSON.parse(JSON.stringify(S.full ? {mode: S.mode, video: S.video, audio: S.audio, limit: S.limit, fit: S.fit} : {mode: S.mode, video: easyChoice("video"), audio: easyChoice("audio"), limit: S.limit, fit: S.fit}));
const gist = s => JSON.stringify([s.mode, s[s.mode], s.limit, s.limit && s.fit]);
let was = "";
function openEdit(x) {
  const my = ++seq, g = groupSet();
  was = gist(g);
  edit = {x, ...(x.own && x.own.set ? JSON.parse(JSON.stringify(x.own.set)) : g)};
  info = null; cut = x.own && x.own.cut;
  $("many").hidden = true; $("one").hidden = false; $("editBar").hidden = false;
  $("back").textContent = `Back to all ${items.length}`;
  tint(`url(${thumb(x.id)})`); say(""); drawModes(); drawAll(); drawCut();
  if (PHONE) $("form").scrollIntoView({block: "start"});
  open(x, my);
}
function closeEdit(keep = true) {
  if (!edit) return;
  const {x, moded, ...set} = edit, changed = gist(set) !== was;
  set.moded = set.mode !== S.mode;
  x.own = keep && (changed || cut) ? {cut, set: changed ? set : null} : null;
  edit = null;
  $("editBar").hidden = true;
  drawOwn(x); drawModes(); drawAll(); drawItems();
}
$("back").onclick = () => closeEdit();
$("asGroup").onclick = () => closeEdit(false);
function drawOwn(x) {
  const o = x.own, s = o && o.set, b = x.el.querySelector(".own"), t = [];
  if (s) {
    const c = s[s.mode], q = VQ.find(v => v[0] === c.quality);
    t.push(s.mode === "audio" ? c.format.toUpperCase() : (c.format === "mp4" ? "" : c.format.toUpperCase() + " ") + (q ? q[1] : c.quality + "p"));
    if (s.limit) t.push(`max ${s.limit} MB${s.fit === "length" ? ", shortened" : ""}`);
    else if (S.limit) t.push("any size");
  }
  if (o && o.cut) t.unshift(o.cut.map(clock).join("–"));
  b.textContent = t.join(", ") || "Adjust"; b.classList.toggle("set", !!t.length);
}
const drawModes = () => radios($("modes"), "mode", [{value: "video", label: "Video", icon: "video"}, {value: "audio", label: "Audio", icon: "audio"}], st().mode, v => { st().mode = v; drawAll(); });

function drawAll() {
  drawMode();
  $("pic").classList.toggle("audio", st().mode === "audio");
  drawFormats(); drawQualities(); drawFolder(); drawLimit(); drawInfo();
}

// Isečak: klizači i polja uvek pokazuju isto
const secs = t => { const p = t.trim().split(/[:.]/).map(Number); return p.length > 3 || p.some(x => !(x >= 0)) || !t.trim() ? NaN : p.reduce((a, x) => a * 60 + x, 0); };
function drawCut() {
  const on = !!(info && info.duration >= 2 && one()), d = on ? Math.floor(info.duration) : 1;
  const [a, b] = cut || [0, d];
  $("cut").classList.toggle("off", !on);
  $("cut").inert = !on;
  for (const [id, v] of [["r0", a], ["r1", b]]) { $(id).max = d; $(id).value = v; $(id).setAttribute("aria-valuetext", clock(v)); }
  $("t0").value = on ? clock(a) : ""; $("t1").value = on ? clock(b) : "";
  $("fill").style.setProperty("--a", a / d * 100 + "%"); $("fill").style.setProperty("--b", 100 - b / d * 100 + "%");
  $("cutInfo").textContent = cut ? clock(b - a) + " long" : on ? "Full video. Drag the ends to trim." : "";
  $("cutReset").hidden = !cut;
  document.querySelectorAll(".bars b").forEach((x, i) => x.classList.toggle("out", !!cut && ((i + 1) / 40 * d <= a || i / 40 * d >= b)));
}
function setCut(a, b, moved) {
  const d = Math.floor(info.duration);
  a = Math.min(Math.max(0, a), d - 1); b = Math.min(Math.max(1, b), d);
  if (b <= a) moved ? b = a + 1 : a = b - 1;
  cut = a === 0 && b === d ? null : [a, b];
  drawCut(); drawInfo();
}
for (const i of [0, 1]) {
  const now = () => cut || [0, Math.floor(info.duration)];
  $("r" + i).oninput = e => { const c = [...now()]; c[i] = +e.target.value; setCut(c[0], c[1], i === 0); };
  $("t" + i).onfocus = e => e.target.select();
  $("t" + i).onchange = e => { const v = secs(e.target.value), c = [...now()]; if (isNaN(v)) return drawCut(); c[i] = v; setCut(c[0], c[1], i === 0); };
  $("t" + i).onkeydown = e => { if (e.key === "Enter") { e.preventDefault(); e.target.blur(); } };
}
$("cutReset").onclick = () => { cut = null; drawCut(); drawInfo(); };

let glow = 0;
function tint(url) {
  glow ^= 1;
  const on = $(glow ? "glowA" : "glowB"), off = $(glow ? "glowB" : "glowA");
  on.style.backgroundImage = url; on.classList.toggle("on", url !== "none"); off.classList.remove("on");
}

const splitLinks = t => [...new Set(t.split(/[\s,]+/).map(x => x.replace(/^[("'<\[]+|[)"'>\].;]+$/g, "")).filter(x => /youtu\.?be|tiktok\.com|instagram\.com|facebook\.com|fb\.watch|fb\.com/i.test(x)))];
// Isto pravilo kao u programu: YouTube daje ID, ostali sajtovi sređen link bez dodataka za praćenje.
function idOf(raw) {
  let u;
  try { u = new URL(/:\/\//.test(raw) ? raw : "https://" + raw); } catch { return; }
  if (!/^https?:$/i.test(u.protocol)) return;
  let h = u.hostname.toLowerCase().replace(/^www\./, "");
  if (/(^|\.)(youtube\.com|youtu\.be|youtube-nocookie\.com)$/.test(h)) return (raw.match(/(?:[?&]v=|youtu\.be\/|\/(?:shorts|live|embed|v)\/)([\w-]{11})(?![\w-])/) || [])[1];
  h = h.replace(/^(m|web|mobile|mbasic)\./, "");
  const seg = u.pathname.replace(/^\/+|\/+$/g, "").split("/");
  let path = u.pathname.replace(/\/+$/, ""), q = "";
  if (h === "tiktok.com") { h = "www.tiktok.com"; if (!/\/(video|photo)\//.test(u.pathname) && seg[0] !== "t") return; }
  else if (h === "vm.tiktok.com" || h === "vt.tiktok.com") { if (!path) return; }
  else if (h === "instagram.com") {
    h = "www.instagram.com";
    if (!(seg.length >= 2 && ["p", "reel", "reels", "tv", "share"].includes(seg[0]))) {
      if (seg.length >= 3 && ["p", "reel", "tv"].includes(seg[1])) path = "/" + seg.slice(1, 3).join("/"); else return;
    }
  } else if (["facebook.com", "fb.com", "fb.watch"].includes(h)) {
    if (h !== "fb.watch") h = "www.facebook.com";
    const k = new URLSearchParams();
    for (const n of ["id", "story_fbid", "v"]) if (u.searchParams.get(n)) k.set(n, u.searchParams.get(n));
    if (k.size) q = "?" + k;
    if (!path || (path === "/watch" && !q)) return;
  } else return;
  return "https://" + h + path + q;
}
const listOf = u => (u.match(/[?&]list=([\w-]{10,80})/) || [])[1];
const thumb = id => isYT(id) ? `https://i.ytimg.com/vi/${id}/mqdefault.jpg` : `/api/thumb?id=${encodeURIComponent(id)}&t=${token}`;

// Svaki nalepljen link se dodaje na gomilu, dok se ona ne skine.
async function add(text) {
  closeEdit();
  say("");
  const found = splitLinks(text);
  $("url").value = "";
  if (!found.length) { if (text.trim()) { $("url").value = text.trim().slice(0, 300); say("That link isn't from YouTube, TikTok, Instagram or Facebook."); } return; }
  if (sent) { items = []; sent = false; }
  const lists = [], had = items.length;
  let bad = false;
  for (const u of found) {
    const id = idOf(u), list = listOf(u);
    if (id) put({id, list});
    else if (list) lists.push(list);
    else bad = true;
  }
  if (bad) say("There's no video in that link. Open the video and copy its link.");
  if (items.length !== had) drawItems();
  for (const l of lists) await addList(l);
}
function put(x) { if (!items.some(y => y.id === x.id)) items.push(x); }
async function addList(id) {
  say(""); $("url").placeholder = "Opening the playlist…";
  try {
    const d = await api("playlist?list=" + id);
    if (sent) { items = []; sent = false; }
    d.items.forEach(put);
    items.forEach(x => delete x.list);
    closeEdit();
    drawItems();
  } catch (e) { say(e.message); }
  drawHint();
}
const drawHint = () => $("url").placeholder = items.length && !sent ? "Add another link" : "Paste a video link";
function clearAll() { closeEdit(); items = []; sent = false; say(""); $("url").value = ""; drawItems(); }

function drawItems() {
  const my = ++seq, n = items.length, last = items[n - 1];
  info = null; cut = null;
  $("clear").hidden = !n;
  document.body.classList.toggle("empty", !n);
  $("one").hidden = n > 1; $("many").hidden = n < 2;
  drawHint();
  tint(last ? `url(${thumb(last.id)})` : "none");
  if (n > 1) drawMany();
  drawLimit(); drawQualities(); drawInfo(); drawCut();
  for (const x of items) if (!x.title && !x.asked) {
    x.asked = true;
    api((isYT(x.id) ? "title" : "info") + "?url=" + encodeURIComponent(watch(x.id))).then(t => { // drugi sajtovi nemaju brz naslov
      if (t.title) titles.set(x.id, t.title);
      x.title = t.title || ""; x.channel = t.channel || "";
      if (x.el) x.el.querySelector("span").textContent = x.title || label(x.id);
      if ((edit ? edit.x : items.length === 1 && items[0]) === x && !info && x.title) head(x.title, x.channel);
    }).catch(() => {});
  }
  if (n === 1) open(items[0], my);
}
function head(title, channel) {
  document.querySelector(".name").classList.toggle("wait", title === null);
  $("title").textContent = title || ""; $("channel").textContent = channel || "";
}
// Slika i naslov stižu odmah, a tačni kvaliteti čim ih YouTube pošalje.
async function open(x, my) {
  $("pic").style.setProperty("--img", `url(${thumb(x.id)})`);
  $("time").textContent = "";
  $("wholeList").hidden = !x.list || !!edit;
  listId = x.list || "";
  head(x.title || null, x.channel);
  try {
    const d = await api("info?url=" + encodeURIComponent(watch(x.id)));
    if (my !== seq) return;
    info = d; x.title = d.title;
    if (x.el) x.el.querySelector("span").textContent = x.title;
    head(d.title, d.channel); $("time").textContent = d.duration ? clock(d.duration) : "";
    drawQualities(); drawInfo(); drawCut();
  } catch (e) {
    if (my !== seq) return;
    say(e.message);
    if (!x.title) head("Video didn't load", "");
  }
}
function drawMany() {
  $("manyTitle").textContent = items.length + " videos";
  for (const x of items) if (!x.el) {
    const el = x.el = make("div", "pick"), img = make("img"), t = make("span", "", x.title || label(x.id)), b = make("button", "rm"), p = make("button", "pic1"), own = make("button", "own", "Adjust");
    img.src = thumb(x.id); img.alt = ""; img.loading = "lazy"; img.onerror = () => img.style.visibility = "hidden";
    b.type = "button"; b.append(icon("close")); b.setAttribute("aria-label", "Remove " + (x.title || "video"));
    b.onclick = () => { items = items.filter(y => y !== x); drawItems(); };
    p.type = own.type = "button"; p.append(img); p.setAttribute("aria-label", "Adjust " + (x.title || "video"));
    p.onclick = own.onclick = () => openEdit(x);
    el.append(p, t, own, b);
    if (x.duration) el.append(make("i", "", clock(x.duration)));
  }
  const box = $("picks"), grew = box.childElementCount < items.length;
  box.replaceChildren(...items.map(x => x.el));
  if (grew) box.scrollTop = box.scrollHeight;
}

let typing, adding = "", picking = false, ready = null;
$("url").oninput = () => { clearTimeout(typing); typing = setTimeout(() => { const t = $("url").value; if (splitLinks(t).some(u => idOf(u) || listOf(u))) add(t); }, 250); };
$("clear").onclick = () => { clearAll(); $("url").focus(); };
$("manyClear").onclick = clearAll;
$("wholeList").onclick = () => { $("wholeList").hidden = true; addList(listId); };
// Kad se vratiš sa YouTube-a sa novim linkom, on je već ovde.
async function peek() {
  if (PHONE) return;
  try {
    const t = (await api("clipboard", {})).text.trim();
    if (t === lastClip) return;
    lastClip = t;
    const l = splitLinks(t);
    // Samo čist link ili spisak linkova, nikad tekst u kom se link usput pominje.
    if (l.length && l.every(u => idOf(u) || listOf(u)) && l.length === t.split(/[\s,]+/).length) add(t);
  } catch {}
}
addEventListener("focus", peek);
document.addEventListener("paste", e => { if (e.target.closest(".cutrow,.lim")) return; const t = e.clipboardData.getData("text"); if (t) { e.preventDefault(); add(t); } });
document.addEventListener("dragover", e => e.preventDefault());
document.addEventListener("drop", e => { e.preventDefault(); const t = e.dataTransfer.getData("text"); if (t) add(t); });
$("paste").onclick = async () => {
  try { const {text} = await api("clipboard", {}); text.trim() ? add(text) : say("Nothing copied yet. Copy a video link, then click again."); }
  catch (e) { say(e.message); }
};
$("folder").onchange = async () => {
  const v = $("folder").value;
  if (v !== "?") { cur().folder = v; drawFolder(); save(); return; }
  drawFolder();
  if (picking) return;
  picking = true;
  try { const c = cur(), {path} = await api("pick", {}); if (path) { c.folder = path; drawFolder(); save(); } } catch (e) { say(e.message); }
  picking = false;
};
$("form").onsubmit = async e => {
  e.preventDefault();
  clearTimeout(typing);
  if ($("url").value.trim()) { await add($("url").value); return; }
  if (edit) { closeEdit(); return; }
  if (!S.full) return;
  if (await send(S.mode, {...cur(), ...(cut && items.length === 1 ? {start: cut[0], end: cut[1]} : {})})) { $("goText").textContent = "Added"; $("goSize").textContent = ""; setTimeout(drawInfo, 900); }
};
for (const [id, path] of [["cancelAll", "cancelall"], ["retryAll", "retryall"]]) $(id).onclick = () => api(path, {}).catch(e => say(e.message));
$("atOnce").onchange = () => { S.atOnce = +$("atOnce").value; save(); if (LOCAL) api("atonce", {n: S.atOnce}).catch(e => say(e.message)); };
function drawAtOnce() {
  $("atBox").hidden = PHONE && !LOCAL; // tu odlučuje računar
  $("atOnce").replaceChildren(...Array.from({length: LOCAL ? 3 : 5}, (_, i) => new Option(i + 1, i + 1)));
  $("atOnce").value = S.atOnce;
}
$("clearDone").onclick = () => api("clear", {}).catch(e => say(e.message));
$("setupRetry").onclick = () => api("tools", {}).catch(e => say(e.message));

// Lista preuzimanja
const rows = new Map();
const rate = b => b >= 1e7 ? Math.round(b / 1e6) + " MB/s" : b >= 1e5 ? (b / 1e6).toFixed(1) + " MB/s" : Math.round(b / 1e3) + " KB/s";
const left = s => s < 1 ? "a moment" : clock(s);
function status(j) {
  const d = j.detail;
  if (j.state === "ceka") return d + ", waiting";
  if (j.state === "cita") return d + ", reading video";
  if (j.state === "obradjuje") return d + (j.mode === "audio" ? ", converting" : ", merging video and audio");
  if (j.state === "gotovo" && j.phone) return `${d}, ${size(j.size)}, ${PHONE ? "ready to save" : "for your phone"}`;
  if (j.state === "gotovo") return `${d}, ${size(j.size)}, saved to ${(folders.find(f => f.path === j.folder) || {name: j.folder}).name}`;
  if (j.state === "greska") return j.error;
  if (j.state === "otkazano") return d + ", canceled";
  return d;
}
// Prvo ono što se skida, pa red, pa završeno od najnovijeg.
const RANK = {cita: 0, skida: 0, obradjuje: 0, ceka: 1};
const rank = j => j.state in RANK ? RANK[j.state] : 2;
const sorted = jobs => [...jobs].sort((a, b) => rank(a) - rank(b) || (rank(a) === 2 ? b.finished - a.finished : a.id - b.id));

for (let i = 0; i < 64; i++) {
  const b = make("i"), t = i / 63;
  b.style.setProperty("--h", .2 + .8 * Math.abs(Math.sin(i * 1.9) * .55 + Math.sin(i * .73) * .45) * Math.sin(Math.PI * (t * .8 + .1)));
  $("meter").append(b);
}
let batch = new Set();
function drawTotal(jobs) {
  const act = jobs.filter(j => rank(j) < 2);
  if (!act.length) batch = new Set();
  act.forEach(j => batch.add(j.id));
  const all = jobs.filter(j => batch.has(j.id)), done = all.filter(j => j.state === "gotovo").length;
  const p = all.length ? all.reduce((s, j) => s + (rank(j) === 2 ? 1 : j.progress), 0) / all.length : 0, pct = Math.floor(p * 100);
  document.title = act.length ? pct + "% Skini" : "Skini";
  $("total").hidden = all.length < 2;
  if (all.length < 2) return;
  const bars = $("meter").children;
  for (let i = 0; i < bars.length; i++) bars[i].style.setProperty("--f", Math.max(0, Math.min(1, p * bars.length - i)));
  $("meter").setAttribute("aria-valuenow", pct);
  $("tPct").textContent = pct + "%";
  $("tDone").textContent = `${done} of ${all.length}`;
  const sp = act.reduce((s, j) => s + j.speed, 0), wait = act.filter(j => j.state === "ceka").length, eta = Math.max(...act.map(j => j.eta));
  $("tSpeed").textContent = sp ? rate(sp) : "–";
  $("tLabel").textContent = wait ? "Waiting" : "Time left";
  $("tLeft").textContent = wait || (eta ? left(eta) : "–");
}
const ACTS = {
  aktivno: [["Cancel", "cancel", 0, "close"]], gotovo: [["Play", "open", 1], ["Show in folder", "show", 0, "folder"], ["Remove", "remove", 0, "close"]],
  greska: [["Try again", "retry", 1], ["Remove", "remove", 0, "close"]], otkazano: [["Download again", "retry", 1], ["Remove", "remove", 0, "close"]],
};
function drawJobs(list) {
  const jobs = sorted(list), keep = new Set(jobs.map(j => j.id));
  for (const [id, r] of rows) if (!keep.has(id)) { r.el.remove(); rows.delete(id); }
  const order = jobs.map(j => j.id).join(), moved = order !== drawJobs.order, was = new Map();
  if (moved) for (const [id, r] of rows) was.set(id, r.el.offsetTop);
  drawJobs.order = order;
  jobs.forEach((j, n) => {
    let r = rows.get(j.id);
    if (!r) {
      const el = make("article"), img = make("img"), name = make("strong"), st = make("span", "st"), nums = make("div", "nums"), sp = make("span"), eta = make("span"), acts = make("div", "acts"), pct = make("span", "pct"), track = make("div", "line"), bar = make("i");
      img.src = thumb(j.video); img.alt = ""; img.onerror = () => img.style.visibility = "hidden";
      nums.append(pct, sp, eta); track.append(bar);
      el.append(img, name, st, nums, acts, track);
      r = {el, name, st, acts, pct, bar, sp, eta}; rows.set(j.id, r);
    }
    if ($("list").children[n] !== r.el) $("list").insertBefore(r.el, $("list").children[n] || null);
    const kind = ACTS[j.state] ? j.state : "aktivno";
    const cls = "job " + j.state;
    if (r.el.className !== cls) r.el.className = cls;
    const set = (el, t) => { if (el.textContent !== t) el.textContent = t; }; // ne diraj ono što se nije promenilo
    set(r.name, j.title || titles.get(j.video) || label(j.video)); r.name.title = r.name.textContent;
    set(r.st, status(j));
    set(r.pct, Math.floor(j.progress * 100) + "%");
    set(r.sp, j.speed ? rate(j.speed) : "");
    set(r.eta, j.eta ? left(j.eta) + " left" : j.state === "skida" ? "Starting" : "");
    r.bar.style.transform = `scaleX(${j.progress})`;
    if (r.kind !== kind) {
      r.kind = kind;
      const acts = PHONE && !LOCAL && kind === "gotovo" ? [["Save", "", 1], ACTS.gotovo[2]] : ACTS[kind];
      r.acts.replaceChildren(...acts.map(([t, a, m, ic]) => {
        const b = make("button", "small" + (m ? " main" : "") + (ic ? " ic" : ""), ic ? undefined : t);
        if (ic) { b.append(icon(ic)); b.title = t; b.setAttribute("aria-label", t); }
        if (!a) { // pravi link, jer Safari samo tako nudi čuvanje fajla
          const l = make("a", b.className, t);
          l.href = `/api/file?id=${j.id}&t=${token}`; l.download = "";
          return l;
        }
        b.onclick = () => api(a, {id: j.id}).catch(e => say(e.message));
        return b;
      }));
    }
  });
  // Stavka koja pređe u drugu grupu tamo i otklizi, da se vidi kuda je otišla.
  if (moved && !matchMedia("(prefers-reduced-motion:reduce)").matches) for (const [id, r] of rows) {
    const d = was.has(id) ? was.get(id) - r.el.offsetTop : null;
    if (d === null) r.el.animate([{opacity: 0, transform: "translateY(-10px)"}, {opacity: 1, transform: "none"}], {duration: 260, easing: "cubic-bezier(.2,.85,.2,1)"});
    else if (d) r.el.animate([{transform: `translateY(${d}px)`}, {transform: "none"}], {duration: 320, easing: "cubic-bezier(.2,.85,.2,1)"});
  }
  $("jobs").hidden = !jobs.length;
  $("saveTip").hidden = !PHONE || !jobs.some(j => j.state === "gotovo" && (LOCAL || j.mode === "video"));
  $("clearDone").hidden = !jobs.some(j => ACTS[j.state]);
  $("retryAll").hidden = jobs.filter(j => j.state === "greska").length < 2;
  drawTotal(jobs);
}
function drawTools(t) {
  if (t.ready && ready === false && items.length === 1 && !info && !edit) drawItems();
  ready = t.ready;
  $("setup").hidden = t.ready;
  $("setupRetry").hidden = !t.error;
  $("setupText").textContent = t.error || (t.totalMB ? `First-time setup: ${t.doneMB} of ${t.totalMB} MB. This happens only once, and you can paste a link now.` : "Getting ready…");
  $("setupBar").style.transform = `scaleX(${t.progress})`;
}

// Telefon: isti ekran, samo sa izborom koji iPhone i Android otvaraju bez problema
function phoneMode() {
  document.body.classList.add("onphone");
  if (LOCAL) localMode();
  FORMATS = {video: [["mp4", "Opens in Photos and Files."]], audio: [["m4a", "Original audio with no conversion. Fastest."], ["mp3", "Plays everywhere."], ["wav", "For editing. Large file."]]};
  VQ = VQ.filter(q => ["1080", "720", "480", "360"].includes(q[0]));
  S = {full: false, atOnce: 2, mode: "video", video: {quality: "1080", format: "mp4"}, audio: {quality: "320", format: LOCAL ? "m4a" : "mp3"}, limit: 0, fit: "quality"};
  try {
    const o = JSON.parse(localStorage.getItem("skini"));
    const ok = m => FORMATS[m].some(f => f[0] === o[m].format) && (m === "audio" ? AQ : VQ.map(q => q[0])).includes(o[m].quality);
    if (o && FORMATS[o.mode] && ok("video") && ok("audio")) S = {...o, limit: o.limit >= 5 ? o.limit : 0, fit: o.fit === "length" ? "length" : "quality", atOnce: [1, 2, 3].includes(o.atOnce) ? o.atOnce : 2};
  } catch {}
  $("tip").textContent = LOCAL ? "Copy a video link from YouTube, TikTok, Instagram or Facebook, then tap Paste." : "Your PC downloads it, then you save it here.";
  $("url").inputMode = "url"; $("url").enterKeyHint = "go"; $("url").autocapitalize = "off";
  $("url").blur();
}

// Cela aplikacija radi na telefonu, bez računara
function localMode() {
  document.body.classList.add("local");
  NOPC = "Skini is waking up. If this stays here, close the app completely and open it again.";
  $("saveTip").textContent = "Tap Save, then Save Video for Photos or Save to Files. Everything also stays in the Files app, in a-Shell mini's Skini folder.";
  ACTS.gotovo.splice(0, 2, ["Save", "share", 1]);
}

// Uparivanje sa telefonom
function drawPair(d) {
  if (!d.on) { $("pair").close(); return; }
  $("qr").hidden = !d.url;
  if (!d.url) { $("qr").replaceChildren(); $("pairNote").textContent = "This PC isn't on a home network. Connect it to Wi-Fi or a cable, then open this again."; return; }
  const q = qrcode(0, "M"); q.addData(d.url); q.make();
  const n = q.getModuleCount(), svg = document.createElementNS("http://www.w3.org/2000/svg", "svg"), path = document.createElementNS(svg.namespaceURI, "path");
  let p = "";
  for (let y = 0; y < n; y++) for (let x = 0; x < n; x++) if (q.isDark(y, x)) p += `M${x} ${y}h1v1h-1z`;
  svg.setAttribute("viewBox", `0 0 ${n} ${n}`); svg.setAttribute("role", "img"); svg.setAttribute("aria-label", "QR code for your phone"); svg.setAttribute("shape-rendering", "crispEdges");
  path.setAttribute("d", p); svg.append(path); $("qr").replaceChildren(svg);
  $("pairNote").textContent = "If Windows asks about network access, click Allow.";
}
$("phone").onclick = async () => {
  try { const d = await api("phone", {on: true}); $("pair").showModal(); drawPair(d); } catch (e) { say(e.message); }
};
$("pairClose").onclick = () => $("pair").close();
$("pair").onclick = e => { if (e.target === $("pair")) $("pair").close(); };
$("pairOff").onclick = async () => { try { drawPair(await api("phone", {on: false})); } catch (e) { say(e.message); } };

(async () => {
  try {
    const d = await api("start");
    LOCAL = !!d.local;
    if (PHONE = !!d.phone) phoneMode();
    else { S = d.settings; folders = d.folders; }
    drawModes(); drawAll(); drawCut(); drawAtOnce(); peek();
    if (LOCAL) api("atonce", {n: S.atOnce}).catch(() => {});
  } catch (e) { say(e.message); return; }
  if (LOCAL) { // iOS zamrzava aplikaciju u pozadini, pa stanje pitamo iznova umesto stalne veze
    let lock = null, misses = 0;
    const tick = async () => {
      try {
        const d = await api("state");
        misses = 0;
        if ($("msg").textContent === NOPC) say("");
        drawTools(d.tools); drawJobs(d.jobs);
        const on = d.jobs.some(j => !ACTS[j.state]);
        try { if (on && !lock) { lock = await navigator.wakeLock.request("screen"); lock.onrelease = () => lock = null; } else if (!on && lock) lock.release(); } catch {}
      } catch (e) { if (++misses > 3) say(NOPC); }
      setTimeout(tick, 350);
    };
    tick();
    return;
  }
  const es = new EventSource("/api/events?t=" + token);
  es.onmessage = e => { const d = JSON.parse(e.data); drawTools(d.tools); drawJobs(d.jobs); };
  es.onerror = () => say(PHONE ? NOPC : "Lost connection to Skini. If it doesn't come back, close this window and start it again.");
  es.onopen = () => { if ($("msg").textContent.startsWith("Lost connection") || $("msg").textContent === NOPC) say(""); };
})();
