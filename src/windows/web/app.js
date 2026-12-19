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

let S, folders = [], links = [], info = null, seq = 0, cut = null, lastClip = "";
const ICON = {
  video: "M4 6.5A2.5 2.5 0 0 1 6.500 4h11A2.5 2.5 0 0 1 20 6.500v11a2.5 2.5 0 0 1-2.500 2.500h-11A2.5 2.5 0 0 1 4 17.500zM10 8.800v6.400l5.200-3.200z",
  audio: "M4 10v4M8 7v10M12 4v16M16 8v8M20 10.500v3", close: "M6 6l12 12M18 6L6 18", folder: "M3.500 7a2 2 0 0 1 2-2h4l2 2.500h7a2 2 0 0 1 2 2V17a2 2 0 0 1-2 2h-13a2 2 0 0 1-2-2z",
};
function icon(n) {
  const s = document.createElementNS("http://www.w3.org/2000/svg", "svg"), p = document.createElementNS(s.namespaceURI, "path");
  s.setAttribute("viewBox", "0 0 24 24"); s.setAttribute("aria-hidden", "true"); p.setAttribute("d", ICON[n]); s.append(p);
  return s;
}
const cur = () => S[S.mode];
const save = () => PHONE ? keepLocal() : api("settings", S).catch(e => say(e.message));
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
  if (!info || links.length !== 1) return 0;
  return wholeSize() * part();
}
function wholeSize() {
  const c = cur();
  if (S.mode === "audio") {
    if (c.format === "mp3") return c.quality * 125 * info.duration;
    if (c.format === "wav") return 192000 * info.duration;
    return info.audio[c.format] || 0;
  }
  const q = c.quality === "best" ? info.qualities[0] : info.qualities.find(x => +x.value <= +c.quality);
  return q ? q.size[c.format] : 0;
}

function drawFormats() {
  $("fbox").hidden = FORMATS[S.mode].length < 2;
  radios($("formats"), "format", FORMATS[S.mode].map(([v]) => ({value: v, label: v.toUpperCase()})), cur().format, v => { cur().format = v; drawQualities(); drawInfo(); });
}
function drawQualities() {
  const c = cur(), audio = S.mode === "audio";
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
  let h = FORMATS[S.mode].find(f => f[0] === c.format)[1];
  if (S.mode === "video" && top && c.quality !== "best" && +top.value < +c.quality) h = `This video tops out at ${top.label}, so you'll get that.`;
  else if (S.mode === "video" && c.format === "mp4" && (c.quality === "best" ? !top || +top.value > 1080 : +c.quality > 1080)) h = "Above 1080p YouTube has no H.264, so older editing apps may not open the file.";
  if (PHONE && S.mode === "video" && !cut) h = h.startsWith("This video tops") ? h : "Opens in Photos and Files.";
  if (cut && LOCAL) h = "Downloads the whole thing first, then cuts it. Use Wi-Fi for long videos.";
  else if (cut && S.mode === "video") h = "Clips keep the original quality and may start a second or two early.";
  $("hint").textContent = h;
  const n = links.length, e = estimate();
  $("goText").textContent = n > 1 ? `Download all (${n})` : cut ? "Download clip" : S.mode === "audio" ? "Download audio" : "Download video";
  $("goSize").textContent = e ? "about " + size(e) : "";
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
  document.body.classList.toggle("simple", !S.full);
  $("swap").textContent = S.full ? "Simple view" : "More options";
}
$("swap").onclick = () => { S.full = !S.full; cut = null; drawCut(); drawInfo(); drawMode(); save(); };
async function easy(mode) {
  if (!links.length || adding === mode) return;
  adding = mode;
  setTimeout(() => { if (adding === mode) adding = ""; }, 900);
  const choice = mode === "video" ? {quality: "1080", format: "mp4"} : {quality: "320", format: LOCAL ? "m4a" : "mp3"};
  if (!PHONE) choice.folder = S[mode].folder;
  const bad = [];
  for (const url of links) try { await api("download", {url, mode, title: links.length === 1 && info ? info.title : "", choice}); } catch (x) { bad.push(x.message); }
  say(bad[0]);
  if (!bad.length) setTimeout(() => $("jobs").scrollIntoView({behavior: "smooth", block: "nearest"}), 350);
}
$("easyVideo").onclick = () => easy("video");
$("easyAudio").onclick = () => easy("audio");

function drawAll() {
  drawMode();
  $("pic").classList.toggle("audio", S.mode === "audio");
  drawFormats(); drawQualities(); drawFolder(); drawInfo();
}

// Isečak: klizači i polja uvek pokazuju isto
const secs = t => { const p = t.trim().split(/[:.]/).map(Number); return p.length > 3 || p.some(x => !(x >= 0)) || !t.trim() ? NaN : p.reduce((a, x) => a * 60 + x, 0); };
function drawCut() {
  const on = !!(info && info.duration >= 2 && links.length === 1), d = on ? Math.floor(info.duration) : 1;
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

const splitLinks = t => [...new Set(t.split(/[\s,]+/).map(x => x.replace(/^[("'<\[]+|[)"'>\].;]+$/g, "")).filter(x => /youtu\.?be/i.test(x)))];
const idOf = u => (u.match(/(?:[?&]v=|youtu\.be\/|\/(?:shorts|live|embed|v)\/)([\w-]{11})(?![\w-])/) || [])[1];

// Slika i naslov stižu odmah, a tačni kvaliteti čim ih YouTube pošalje.
async function load(text) {
  const my = ++seq;
  info = null; cut = null; say("");
  text = text.trim();
  links = splitLinks(text);
  if (text && !links.length) say("That isn't a YouTube link. Paste a video link.");
  const id = links[0] && idOf(links[0]);
  const img = id ? `url(https://i.ytimg.com/vi/${id}/mqdefault.jpg)` : "none";
  $("clear").hidden = !text;
  document.body.classList.toggle("empty", !links.length);
  if (links.length) $("pic").style.setProperty("--img", img);
  tint(img);
  const wait = on => document.querySelector(".name").classList.toggle("wait", on);
  wait(links.length === 1);
  $("time").textContent = "";
  if (links.length > 1) {
    $("title").textContent = links.length + " videos";
    $("channel").textContent = "They'll all use the same settings.";
  } else {
    $("title").textContent = ""; $("channel").textContent = "";
  }
  drawQualities(); drawInfo(); drawCut();
  if (links.length !== 1) return;
  const q = encodeURIComponent(links[0]);
  api("title?url=" + q).then(t => {
    if (my !== seq || info || !t.title) return;
    wait(false);
    $("title").textContent = t.title; $("channel").textContent = t.channel;
  }).catch(() => {});
  try {
    const d = await api("info?url=" + q);
    if (my !== seq) return;
    info = d; wait(false);
    $("title").textContent = d.title; $("channel").textContent = d.channel || ""; $("time").textContent = d.duration ? clock(d.duration) : "";
    drawQualities(); drawInfo(); drawCut();
  } catch (e) {
    if (my !== seq) return;
    say(e.message); wait(false);
    if (!$("title").textContent) $("title").textContent = "Video didn't load";
  }
}
// Iz dužeg teksta uzmi samo linkove.
const setLink = t => { const l = splitLinks(t); t = l.length ? l.join(" ") : t.trim().replace(/\s+/g, " ").slice(0, 300); $("url").value = t; load(t); };

let typing, adding = "", picking = false, ready = null;
$("url").oninput = () => { clearTimeout(typing); typing = setTimeout(() => load($("url").value), 250); };
$("url").onfocus = () => $("url").select();
$("clear").onclick = () => { setLink(""); $("url").focus(); };
// Kad se vratiš sa YouTube-a sa novim linkom, on je već ovde.
async function peek() {
  if (PHONE) return;
  try {
    const t = (await api("clipboard", {})).text.trim();
    if (t === lastClip) return;
    lastClip = t;
    const l = splitLinks(t);
    // Samo čist link ili spisak linkova, nikad tekst u kom se link usput pominje.
    if (l.length && l.every(idOf) && l.length === t.split(/[\s,]+/).length && l.join(" ") !== $("url").value) setLink(t);
  } catch {}
}
addEventListener("focus", peek);
document.addEventListener("paste", e => { if (e.target.closest(".cutrow")) return; const t = e.clipboardData.getData("text"); if (t) { e.preventDefault(); setLink(t); } });
document.addEventListener("dragover", e => e.preventDefault());
document.addEventListener("drop", e => { e.preventDefault(); const t = e.dataTransfer.getData("text"); if (t) setLink(t); });
$("paste").onclick = async () => {
  try { const {text} = await api("clipboard", {}); text.trim() ? setLink(text) : say("Nothing copied yet. Copy a link on YouTube, then click again."); }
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
  if (!S.full) { if (splitLinks($("url").value).join() !== links.join()) load($("url").value); $("url").blur(); return; }
  clearTimeout(typing);
  const now = splitLinks($("url").value);
  if (now.join() !== links.join()) load($("url").value);
  if (!links.length) return;
  // Dupli klik ne sme da skine isto dva puta, ali drugačiji izbor odmah prolazi.
  const key = JSON.stringify([links, S.mode, cur(), cut]);
  if (key === adding) return;
  adding = key;
  setTimeout(() => { if (adding === key) adding = ""; }, 900);
  const bad = [];
  for (const url of links) {
    try { await api("download", {url, mode: S.mode, title: links.length === 1 && info ? info.title : "", choice: {...cur(), ...(cut && links.length === 1 ? {start: cut[0], end: cut[1]} : {})}}); }
    catch (x) { bad.push(x.message); }
  }
  say(bad[0]);
  if (!bad.length) { $("goText").textContent = "Added"; $("goSize").textContent = ""; clearTimeout(typing); setTimeout(drawInfo, 900); if (PHONE) setTimeout(() => $("jobs").scrollIntoView({behavior: "smooth", block: "start"}), 350); }
};
$("clearDone").onclick = () => api("clear", {}).catch(e => say(e.message));
$("setupRetry").onclick = () => api("tools", {}).catch(e => say(e.message));

// Lista preuzimanja
const rows = new Map();
function status(j) {
  const d = j.detail;
  if (j.state === "ceka") return d + ", waiting";
  if (j.state === "cita") return d + ", reading video";
  if (j.state === "obradjuje") return d + (j.mode === "audio" ? ", converting" : ", merging video and audio");
  if (j.state === "gotovo" && j.phone) return `${d}, ${size(j.size)}, ${PHONE ? "ready to save" : "for your phone"}`;
  if (j.state === "gotovo") return `${d}, ${size(j.size)}, saved to ${(folders.find(f => f.path === j.folder) || {name: j.folder}).name}`;
  if (j.state === "greska") return j.error;
  if (j.state === "otkazano") return d + ", canceled";
  let t = d;
  if (j.speed) t += `, ${size(j.speed)}/s`;
  if (j.eta >= 1) t += `, ${clock(j.eta)} left`;
  return t;
}
const ACTS = {
  aktivno: [["Cancel", "cancel", 0, "close"]], gotovo: [["Play", "open", 1], ["Show in folder", "show", 0, "folder"], ["Remove", "remove", 0, "close"]],
  greska: [["Try again", "retry", 1], ["Remove", "remove", 0, "close"]], otkazano: [["Download again", "retry", 1], ["Remove", "remove", 0, "close"]],
};
function drawJobs(jobs) {
  const keep = new Set(jobs.map(j => j.id));
  for (const [id, r] of rows) if (!keep.has(id)) { r.el.remove(); rows.delete(id); }
  jobs.forEach((j, n) => {
    let r = rows.get(j.id);
    if (!r) {
      const el = make("article"), img = make("img"), name = make("strong"), st = make("span", "st"), acts = make("div", "acts"), pct = make("span", "pct"), bar = make("i", "bar");
      img.src = `https://i.ytimg.com/vi/${j.video}/mqdefault.jpg`; img.alt = "";
      el.append(bar, img, name, st, acts);
      r = {el, name, st, acts, pct, bar, fresh: true}; rows.set(j.id, r);
    }
    if ($("list").children[n] !== r.el) $("list").insertBefore(r.el, $("list").children[n] || null);
    const kind = ACTS[j.state] ? j.state : "aktivno";
    r.el.className = "job " + j.state + (r.fresh ? " new" : "");
    if (r.fresh) { r.fresh = false; r.hold = setTimeout(() => r.hold = 0, 500); } else if (r.hold) r.el.classList.add("new");
    r.name.textContent = r.name.title = j.title || "youtu.be/" + j.video;
    r.st.textContent = status(j);
    r.pct.textContent = Math.round(j.progress * 100) + "%";
    r.bar.style.transform = `scaleX(${j.progress})`;
    if (r.kind !== kind) {
      r.kind = kind;
      const set = PHONE && !LOCAL && kind === "gotovo" ? [["Save", "", 1], ACTS.gotovo[2]] : ACTS[kind];
      r.acts.replaceChildren(...(kind === "aktivno" ? [r.pct] : []), ...set.map(([t, a, m, ic]) => {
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
  $("jobs").hidden = !jobs.length;
  $("saveTip").hidden = !PHONE || !jobs.some(j => j.state === "gotovo" && (LOCAL || j.mode === "video"));
  $("clearDone").hidden = !jobs.some(j => ACTS[j.state]);
  const act = jobs.filter(j => !ACTS[j.state]);
  document.title = act.length ? `${Math.round(act.reduce((s, j) => s + j.progress, 0) / act.length * 100)}% Skini` : "Skini";
}
function drawTools(t) {
  if (t.ready && ready === false && links.length === 1 && !info) load($("url").value);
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
  S = {full: false, mode: "video", video: {quality: "1080", format: "mp4"}, audio: {quality: "320", format: LOCAL ? "m4a" : "mp3"}};
  try {
    const o = JSON.parse(localStorage.getItem("skini"));
    const ok = m => FORMATS[m].some(f => f[0] === o[m].format) && (m === "audio" ? AQ : VQ.map(q => q[0])).includes(o[m].quality);
    if (o && FORMATS[o.mode] && ok("video") && ok("audio")) S = o;
  } catch {}
  $("tip").textContent = LOCAL ? "Copy a link in the YouTube app, then tap Paste." : "Your PC downloads it, then you save it here.";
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
    radios($("modes"), "mode", [{value: "video", label: "Video", icon: "video"}, {value: "audio", label: "Audio", icon: "audio"}], S.mode, v => { S.mode = v; drawAll(); });
    drawAll(); drawCut(); peek();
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
