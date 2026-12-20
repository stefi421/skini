#!/usr/bin/env python3
"""Skini for iPhone. Runs entirely on the phone, inside the free app a-Shell mini.

First run:  python3 skini.py
After that it opens by itself every time you open a-Shell mini.
Turn that off with:  python3 skini.py --autostart-off
"""
import base64, hashlib, http.server, io, json, math, os, queue, re, secrets, shutil, socket
import ssl, subprocess, sys, threading, time, traceback, urllib.parse, urllib.request, zipfile, zlib

HOME = os.path.expanduser(os.environ.get("SKINI_HOME", "~/Documents"))
DONE = os.path.join(HOME, "Skini")          # gotovi fajlovi, vide se u aplikaciji Files
DATA = os.path.join(HOME, ".skini")         # alat i privremeni fajlovi
TMP = os.path.join(DATA, "tmp")
PORT = int(os.environ.get("SKINI_PORT", "8787"))
PYPI = "https://pypi.org/pypi/yt-dlp/json"
WEB = {}  # @@WEB@@

TOKEN = secrets.token_hex(16)
lock = threading.RLock()
jobs, infos, shell = [], {}, queue.Queue()
at_once = 2  # koliko se skida istovremeno
tools = {"ready": False, "error": "", "progress": 0, "doneMB": 0, "totalMB": 0}
yt_dlp = None


# ---------- alat ----------

def fetch(url, timeout=20):
    req = urllib.request.Request(url, headers={"User-Agent": "Skini"})
    try:
        return urllib.request.urlopen(req, timeout=timeout)
    except urllib.error.URLError as e:
        if not isinstance(e.reason, ssl.SSLError):
            raise
        from pip._vendor import certifi  # sertifikati koji dolaze uz Python
        return urllib.request.urlopen(req, timeout=timeout, context=ssl.create_default_context(cafile=certifi.where()))


def read_state():
    try:
        with open(os.path.join(DATA, "alat.json")) as f:
            s = json.load(f)
        if re.fullmatch(r"[0-9.]+", s["version"]) and os.path.isfile(os.path.join(DATA, "yt-dlp-" + s["version"], "yt_dlp", "__init__.py")):
            return s
    except (OSError, ValueError, KeyError, TypeError):
        pass
    return {"version": "", "checked": 0}


def write_state(version):
    with open(os.path.join(DATA, "alat.json"), "w") as f:
        json.dump({"version": version, "checked": time.time()}, f)


def update_tool(state):
    """Preuzme najnoviji yt-dlp sa PyPI-ja i proveri mu SHA-256."""
    with fetch(PYPI) as r:
        meta = json.load(r)
    version = meta["info"]["version"]
    if not re.fullmatch(r"[0-9.]+", version):
        raise ValueError("unknown version")
    if version == state["version"]:
        write_state(version)
        return version
    wheel = next(u for u in meta["urls"] if u["packagetype"] == "bdist_wheel")
    buf, h = io.BytesIO(), hashlib.sha256()
    with fetch(wheel["url"], 60) as r:
        total = wheel.get("size") or 1
        while chunk := r.read(65536):
            buf.write(chunk)
            h.update(chunk)
            tools.update(progress=buf.tell() / total, doneMB=round(buf.tell() / 1e6, 1), totalMB=round(total / 1e6, 1))
    if h.hexdigest() != wheel["digests"]["sha256"]:
        raise ValueError("the download was damaged")
    stage, dst = os.path.join(DATA, "novo"), os.path.join(DATA, "yt-dlp-" + version)
    for d in (stage, dst):
        shutil.rmtree(d, ignore_errors=True)
    with zipfile.ZipFile(buf) as z:
        z.extractall(stage)
    os.rename(stage, dst)
    write_state(version)
    for n in os.listdir(DATA):
        if n.startswith("yt-dlp-") and n not in ("yt-dlp-" + version, "yt-dlp-" + state["version"]):
            shutil.rmtree(os.path.join(DATA, n), ignore_errors=True)
    return version


def prepare():
    global yt_dlp
    tools.update(ready=False, error="", progress=0, doneMB=0, totalMB=0)
    state = read_state()
    version = state["version"]
    try:
        if not version or time.time() - state["checked"] > 20 * 3600:
            version = update_tool(state)
    except Exception as e:  # bez interneta radi i postojeća verzija
        if not version:
            off = isinstance(e, (urllib.error.URLError, OSError))
            tools["error"] = "Setup didn't finish. Check your internet connection and try again." + ("" if off else f" ({e})")
            return
    sys.path.insert(0, os.path.join(DATA, "yt-dlp-" + version))
    try:
        import yt_dlp as y
        yt_dlp = y
        tools["ready"] = True
    except Exception as e:
        tools["error"] = f"Skini's downloader didn't start ({type(e).__name__}: {e})."
        shutil.rmtree(os.path.join(DATA, "yt-dlp-" + version), ignore_errors=True)


# ---------- YouTube ----------

class Problem(Exception):
    pass


class Cancelled(Exception):
    pass


BAD_LINK = "That link isn't from YouTube, TikTok, Instagram or Facebook. Copy the video's link and paste it here."
NO_VIDEO = "There's no video in that link. Open the video and copy its link."


def other_site(u, host):
    """TikTok, Instagram i Facebook: ključ je sređen link bez dodataka za praćenje (isto kao na Windowsu)."""
    for p in ("m.", "web.", "mobile.", "mbasic."):
        host = host.removeprefix(p)
    seg, path, query = u.path.strip("/").split("/"), urllib.parse.quote(u.path, safe="/%@:+!$&'()*,;=~-._").rstrip("/"), ""
    if host == "tiktok.com":
        host = "www.tiktok.com"
        if "/video/" not in u.path and "/photo/" not in u.path and seg[0] != "t":
            raise Problem(NO_VIDEO)
    elif host in ("vm.tiktok.com", "vt.tiktok.com"):
        if not path:
            raise Problem(NO_VIDEO)
    elif host == "instagram.com":
        host = "www.instagram.com"
        if not (len(seg) >= 2 and seg[0] in ("p", "reel", "reels", "tv", "share")):
            if len(seg) >= 3 and seg[1] in ("p", "reel", "tv"):
                path = "/" + "/".join(seg[1:3])
            else:
                raise Problem(NO_VIDEO)
    elif host in ("facebook.com", "fb.com", "fb.watch"):
        if host != "fb.watch":
            host = "www.facebook.com"
        q = urllib.parse.parse_qs(u.query)
        keep = {k: q[k][0] for k in ("id", "story_fbid", "v") if q.get(k, [""])[0]}
        query = "?" + urllib.parse.urlencode(keep) if keep else ""
        if not path or (path == "/watch" and not query):
            raise Problem(NO_VIDEO)
    else:
        raise Problem(BAD_LINK)
    key = "https://" + host + path + query
    if len(key) > 400:
        raise Problem(BAD_LINK)
    return key


def is_yt(vid):
    return bool(re.fullmatch(r"[\w-]{11}", vid, re.ASCII))


def watch(vid):
    return "https://www.youtube.com/watch?v=" + vid if is_yt(vid) else vid


def video_id(raw):
    raw = (raw or "").strip()
    if "://" not in raw:
        raw = "https://" + raw
    try:
        u = urllib.parse.urlsplit(raw)
        host = (u.hostname or "").lower().removeprefix("www.")
    except ValueError:
        raise Problem(BAD_LINK) from None
    if u.scheme.lower() not in ("http", "https"):
        raise Problem(BAD_LINK)
    parts, q = u.path.strip("/").split("/"), urllib.parse.parse_qs(u.query)
    if host == "youtu.be":
        vid = parts[0]
    elif host in ("youtube.com", "m.youtube.com", "music.youtube.com", "youtube-nocookie.com"):
        vid = q.get("v", [""])[0]
        if not vid and len(parts) == 2 and parts[0] in ("shorts", "live", "embed", "v"):
            vid = parts[1]
        if not vid and "list" in q:
            raise Problem("That link is a whole playlist. Open one video from it and paste that link.")
    else:
        return other_site(u, host)
    if not re.fullmatch(r"[\w-]{11}", vid, re.ASCII):
        raise Problem("There's no video in that link. Open the video on YouTube and copy its link.")
    return vid


ERRORS = (
    ("login required", "This post isn't public, or the site wants a sign-in for it. Only public videos can be downloaded."),
    ("use --cookies", "This post isn't public, or the site wants a sign-in for it. Only public videos can be downloaded."),
    ("logged-in", "This post isn't public, or the site wants a sign-in for it. Only public videos can be downloaded."),
    ("ip address is blocked", "TikTok is blocking this network right now. Switch between Wi-Fi and mobile data, or try later."),
    ("unsupported url", "There's no video Skini can download in that link."),
    ("no video formats", "There's no video in that post. It may be photos only."),
    ("not a bot", "YouTube is asking this network for verification. Switch between Wi-Fi and mobile data, or wait a while."),
    ("http error 429", "YouTube is limiting this network right now. Switch between Wi-Fi and mobile data, or wait a while."),
    ("http error 403", "The site refused this download. Try again in a few minutes. If it keeps happening, close and reopen Skini so it can update."),
    ("private video", "This video is private, so it can't be downloaded."),
    ("confirm your age", "This video is age-restricted and needs a YouTube sign-in."),
    ("members-only", "This video is for channel members only."),
    ("join this channel", "This video is for channel members only."),
    ("in your country", "This video isn't available in your country."),
    ("drm protected", "This video is protected and can't be downloaded."),
    ("has been removed", "This video has been removed."),
    ("video unavailable", "This video isn't available. Check that it opens in your browser."),
    ("no space left", "There isn't enough space on your phone."),
    ("libmp3lame", "MP3 isn't available on this phone. Choose M4A instead."),
    ("command not found", "The converter isn't available. Update a-Shell mini in the App Store."),
    ("filenotfounderror", "The converter isn't available. Update a-Shell mini in the App Store."),
    ("ffmpeg not found", "The converter isn't available. Update a-Shell mini in the App Store."),
    ("getaddrinfo", "You're offline. Check your connection and try again."),
    ("nodename nor servname", "You're offline. Check your connection and try again."),
    ("network is unreachable", "You're offline. Check your connection and try again."),
    ("timed out", "The connection dropped. Try again."),
)


def explain(e):
    if isinstance(e, Problem):
        return str(e)
    text = re.sub(r"\x1b\[[0-9;]*m", "", str(e))
    for key, msg in ERRORS:
        if key in text.lower():
            return msg
    return "Download failed: " + text.removeprefix("ERROR: ").strip()[:180]


class Log:
    def debug(self, m): pass
    def info(self, m): pass
    def warning(self, m): pass
    def error(self, m): print(m)


def options(**kw):
    # Bez spoljnog JavaScript programa yt-dlp sam bira klijenta kom on nije potreban.
    return {"quiet": True, "noprogress": True, "no_warnings": True, "logger": Log(), "noplaylist": True,
            "js_runtimes": {}, "socket_timeout": 20, "retries": 10, "fragment_retries": 10, "cachedir": False, **kw}


class Info:
    def __init__(self):
        self.done, self.at, self.err, self.data = threading.Event(), time.time(), None, None


def read_info(vid, e):
    try:
        while not tools["ready"]:
            if tools["error"]:
                raise Problem(tools["error"])
            time.sleep(0.15)
        with yt_dlp.YoutubeDL(options(format="bv*+ba/b", ignore_no_formats_error=True)) as y:
            d = y.extract_info(watch(vid), download=False)
            d = json.loads(json.dumps(y.sanitize_info(d, True)))
        if d.get("live_status") in ("is_live", "is_upcoming"):
            raise Problem("This stream is still live or hasn't started. Download it once it ends.")
        if not [f for f in d.get("formats") or [] if is_video(f) or is_audio(f)]:
            raise Problem("There's nothing to download in this one right now. Try again later.")
        e.data = d
    except BaseException as x:
        e.err = explain(x)
    finally:
        e.done.set()


def get_info(vid):
    with lock:
        e = infos.get(vid)
        if e and (not e.done.is_set() or (not e.err and time.time() - e.at < 7200)):
            return e
        e = infos[vid] = Info()
    threading.Thread(target=read_info, args=(vid, e), daemon=True).start()
    return e


def is_video(f):
    return f.get("vcodec") not in (None, "none") and bool(f.get("height"))


def is_audio(f):
    return f.get("vcodec") in (None, "none") and f.get("acodec") not in (None, "none")


def short_side(f):
    return min(f.get("width") or f["height"], f["height"])


def step(f):
    long = max(f.get("width") or 0, f["height"])
    return next((s for s in (4320, 2160, 1440, 1080, 720, 480, 360) if short_side(f) >= s * .97 or long >= s * 16 / 9 * .97), 0)


def size_of(f, dur):
    return f.get("filesize") or f.get("filesize_approx") or (f.get("tbr") or 0) * 125 * dur


def phone_formats(d):
    """Photos otvara H.264, pa on ima prednost kad postoji."""
    v = [f for f in d["formats"] if is_video(f)]
    return [f for f in v if f["vcodec"].startswith("avc")] or v


def summary(d):
    dur, best, groups = d.get("duration") or 0, 0, {}
    for f in d["formats"]:
        if is_audio(f) and (f.get("acodec") or "").startswith("mp4a"):
            best = max(best, size_of(f, dur))
    for f in phone_formats(d):
        if step(f):
            groups.setdefault(step(f), []).append(f)
    qs = []
    for s in sorted(groups, reverse=True):
        fps = max(f.get("fps") or 0 for f in groups[s])
        size = max(size_of(f, dur) for f in groups[s])
        qs.append({"value": str(s), "label": f"{s}p" + (str(round(fps)) if fps > 40 else ""), "size": {"mp4": size + best}})
    return {"id": d["id"], "title": d.get("title") or "", "channel": d.get("channel") or "", "duration": dur,
            "qualities": qs, "audio": {"m4a": best}}


# ---------- preuzimanje ----------

def clock(t, sep=":"):
    n = round(t)
    return f"{n // 3600}{sep}{n // 60 % 60:02}{sep}{n % 60:02}" if n >= 3600 else f"{n // 60}{sep}{n % 60:02}"


def clean(s):
    s = " ".join(re.sub(r'[<>:"/\\|?*\x00-\x1f]+', " ", s or "").split())[:110].strip(" .")
    return s or "Video"


def fit(j, d):
    """Prilagodi izbor najvećoj veličini: niži kvalitet ili kraći klip."""
    c, dur = dict(j["choice"]), d.get("duration") or 0
    if not c["limit"] or not dur or c["start"] >= dur:
        return c
    length, room, s, size = min(c["end"] or dur, dur) - c["start"], c["limit"] * 1e6 * .97, summary(d), 0
    if j["mode"] == "audio":
        if c["format"] == "mp3":
            for q in ("320", "256", "192", "128"):
                if int(q) <= int(j["choice"]["quality"]):
                    size, c["quality"] = int(q) * 125 * dur, q
                    if c["fit"] == "length" or size * length / dur <= room:
                        break
        else:
            size = 192000 * dur if c["format"] == "wav" else s["audio"]["m4a"]
    else:
        want, below = int(c["quality"]), j["below"] or 1 << 20
        qs = [q for q in s["qualities"] if int(q["value"]) <= want and int(q["value"]) < below] or s["qualities"][-1:]
        for q in qs:
            size = q["size"]["mp4"]
            if c["fit"] == "quality" and int(q["value"]) <= want:
                c["quality"] = q["value"]
            if c["fit"] == "length" or size * length / dur <= room:
                break
    if size * length / dur > room:
        c["end"] = c["start"] + max(1, math.floor(length * room / (size * length / dur)))
    return c


class TooBig(Exception):
    pass


def keep_under(j, d, src, tmp):
    """Izmeri gotov fajl. Ako je procena omanula, uzmi niži kvalitet ili skrati kraj."""
    c, dur = j["plan"], d.get("duration") or 0
    for n in range(8):
        size, top = os.path.getsize(src), c["limit"] * 1e6
        if not top or size <= top:
            return src
        if j["mode"] == "video" and c["fit"] == "quality" and any(int(q["value"]) < int(c["quality"]) for q in summary(d)["qualities"]):
            j["below"] = int(c["quality"])
            raise TooBig
        length = (min(c["end"], dur) if c["end"] and dur else c["end"] or dur) - c["start"]
        if length <= 1:
            break
        length = max(1, math.floor(length * top / size * .96))
        out = os.path.join(tmp, f"manji{n}" + os.path.splitext(src)[1])
        code, _, err = run_shell("ffmpeg", "-hide_banner", "-loglevel", "error", "-y", "-i", src, "-t", str(length), "-map", "0", "-c", "copy", out, timeout=3600)
        if not os.path.exists(out) or os.path.getsize(out) < 100:
            raise RuntimeError("converter: " + (err.strip() or f"code {code}"))
        os.remove(src)
        src, c["end"] = out, c["start"] + length
    raise Problem("The file came out larger than your limit.")


def detail(j, label=None):
    c = j.get("plan") or j["choice"]
    t = ("MP3 " + c["quality"] + " kbps" if c["format"] == "mp3" else c["format"].upper()) if j["mode"] == "audio" else "MP4 " + (label or c["quality"] + "p")
    return t + (f", {clock(c['start'])}–{clock(c['end'])}" if c["end"] else "")


ACTIVE = ("ceka", "cita", "skida", "obradjuje")


def valid(q):
    c = q.get("choice") or {}
    try:
        out = {"format": c["format"], "quality": c["quality"], "start": float(c.get("start") or 0), "end": float(c.get("end") or 0),
               "limit": int(c.get("limit") or 0), "fit": c.get("fit") or "quality"}
    except (KeyError, TypeError, ValueError):
        return None
    ok = (q.get("mode") == "audio" and out["format"] in ("mp3", "m4a", "wav") and out["quality"] in ("320", "256", "192", "128")
          or q.get("mode") == "video" and out["format"] == "mp4" and out["quality"] in ("1080", "720", "480", "360"))
    ok = ok and out["fit"] in ("quality", "length") and (out["limit"] == 0 or 5 <= out["limit"] <= 100000)
    s, e = out["start"], out["end"]
    return out if ok and math.isfinite(s) and math.isfinite(e) and s >= 0 and (e > s or (e == 0 and s == 0)) else None


next_id = next_order = next_done = 0
MAX_AT_ONCE = 3


def add_job(q):
    global next_id
    vid, c = video_id(q.get("url")), valid(q)
    if not c:
        raise Problem("That request isn't valid.")
    with lock:
        next_id += 1
        j = {"id": next_id, "video": vid, "mode": q["mode"], "title": str(q.get("title") or "")[:300], "detail": "", "state": "ceka",
             "progress": 0, "speed": 0, "eta": 0, "size": 0, "file": "", "folder": "", "error": "", "phone": True, "choice": c, "plan": None, "below": 0, "stop": False, "finished": 0, "order": 0, "running": False}
        j["detail"] = detail(j)
        jobs.insert(0, j)
        enqueue(j)


def enqueue(j):
    global next_order
    with lock:
        next_order += 1
        j.update(plan=None, below=0, order=next_order, state="ceka", stop=False, error="", progress=0, speed=0, eta=0, finished=0)
    threading.Thread(target=do_job, args=(j,), daemon=True).start()


def turn(j):
    """Ko je prvi dodat, prvi i kreće. Sledećem se klip čita unapred."""
    read = False
    while True:
        if j["stop"]:
            raise Cancelled
        with lock:
            running = sum(x["running"] for x in jobs)
            ahead = sum(not x["running"] and x["state"] == "ceka" and x["order"] < j["order"] for x in jobs)
            if ahead < at_once - running:
                j["running"] = True
                return
        if not read and ahead < 1:
            read = True
            get_info(j["video"])
        time.sleep(0.1)


class Meter:
    """Jedna brzina i jedno preostalo vreme za sliku i zvuk zajedno, bez skakanja."""

    def __init__(self):
        self.total = self.rate = self.eta = self.at = self.samples = 0
        self.last = None

    def add(self, done, now=None):
        now = now or time.monotonic()
        if self.last is None:
            self.last, self.at = now, done
            return
        dt = now - self.last
        if dt < 1:
            return
        raw = max(0, done - self.at) / dt
        self.last, self.at, self.samples = now, done, self.samples + 1
        self.rate = raw if self.samples == 1 else self.rate + (raw - self.rate) * (1 - math.exp(-dt / 4))
        if self.rate <= 0 or self.total <= 0:
            return
        left = max(0, self.total - done) / self.rate
        want = max(0, self.eta - dt)
        self.eta = want + (left - want) * (1 - math.exp(-dt / 5)) if self.eta else left


def pump(wait=0):
    """iOS komande (ffmpeg, meni za deljenje, nalepi) idu samo iz glavne niti, jedna po jedna."""
    while True:
        try:
            cmd, out = shell.get(timeout=wait) if wait else shell.get_nowait()
        except queue.Empty:
            return
        try:
            r = subprocess.run(cmd, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
            out.put((r.returncode, (r.stdout or b"").decode("utf-8", "replace"), (r.stderr or b"").decode("utf-8", "replace")))
        except Exception as e:
            out.put((1, "", f"{type(e).__name__}: {e}"))


def run_shell(*cmd, timeout=60):
    out = queue.Queue()
    shell.put((list(cmd), out))
    try:
        return out.get(timeout=timeout)
    except queue.Empty:
        raise Problem("Skini is busy finishing a file. Try again in a moment.") from None


def choose(j, d):
    """Pravila izbora i naziv kvaliteta."""
    c = j["plan"]
    if j["mode"] == "audio":
        return "ba[ext=m4a]/ba[acodec^=mp4a]/ba/b" if c["format"] == "m4a" else "ba/b", ["lang"], None
    fs = phone_formats(d)
    if not fs:
        raise Problem("There's no picture to download in this one. Switch to Audio and download it again.")
    under = [f for f in fs if step(f) <= int(c["quality"])]
    best = max(under, key=lambda f: (step(f), short_side(f))) if under else min(fs, key=lambda f: (step(f), short_side(f)))
    avc = "[vcodec^=avc]" if fs[0]["vcodec"].startswith("avc") else ""
    return (f"bv*{avc}+ba[ext=m4a]/bv*{avc}+ba[acodec^=mp4a]/b{avc}/bv*{avc}+ba/bv*+ba/b",
            ["lang", f"res:{short_side(best)}", "fps", "acodec:aac"], f"{step(best) or short_side(best)}p")


def attempt(j, tmp):
    j.update(state="cita", progress=0, speed=0, eta=0)
    e = get_info(j["video"])
    while not e.done.wait(0.1):
        if j["stop"]:
            raise Cancelled
    if e.err:
        raise Problem(e.err)
    d = e.data
    j["plan"] = c = fit(j, d)
    j["below"] = 0
    rule, sort, label = choose(j, d)
    dur = d.get("duration") or 0
    if c["end"] and dur and c["start"] >= dur:
        raise Problem("The clip starts after the video ends.")
    j.update(title=d.get("title") or j["title"], detail=detail(j, label), state="skida")

    def fresh():
        return json.loads(json.dumps(d))

    with yt_dlp.YoutubeDL(options(format=rule, format_sort=sort)) as y:
        picked = y.process_ie_result(fresh(), download=False)
    parts = picked.get("requested_formats") or [picked]
    shutil.rmtree(tmp, ignore_errors=True)
    os.makedirs(tmp)
    m, sizes, files = Meter(), [size_of(f, dur) for f in parts], []

    for n, f in enumerate(parts):
        def hook(p, n=n):
            if j["stop"]:
                raise Cancelled
            if p["status"] != "downloading":
                return
            got = p.get("downloaded_bytes") or 0
            sizes[n] = max(p.get("total_bytes") or p.get("total_bytes_estimate") or sizes[n], got)
            m.total, done = sum(sizes), sum(sizes[:n]) + got
            if m.total:
                j["progress"] = max(j["progress"], .97 * min(1, done / m.total))
                m.add(done)
                if m.samples >= 2:
                    j.update(speed=m.rate, eta=m.eta)

        path = os.path.join(tmp, f"deo{n}")
        opts = options(format=f["format_id"], outtmpl=path, progress_hooks=[hook], fixup="never", nopart=True, overwrites=True,
                       http_chunk_size=10 << 20, concurrent_fragment_downloads=4, updatetime=False)
        with yt_dlp.YoutubeDL(opts) as y:
            y.process_ie_result(fresh(), download=True)
        if not os.path.exists(path):
            raise Problem("The file wasn't created. Try again.")
        files.append(path)
    j.update(state="obradjuje", progress=max(j["progress"], .97), speed=0, eta=0)
    src = finish(j, parts, files, tmp, None if dur and c["end"] >= math.floor(dur) else c["end"])
    if j["stop"]:
        raise Cancelled
    src = keep_under(j, d, src, tmp)
    name = clean(d.get("title")) + (" " + label if label else "")
    if c["end"]:
        name += f" from {clock(c['start'], '.')} to {clock(c['end'], '.')}"
    j["detail"] = detail(j, label)
    os.makedirs(DONE, exist_ok=True)
    ext, n = os.path.splitext(src)[1], 1
    with lock:  # dva ista imena ne smeju da se pregaze
        while os.path.exists(dst := os.path.join(DONE, name + (f" ({n})" if n > 1 else "") + ext)):
            n += 1
        os.replace(src, dst)
    j.update(file=dst, size=os.path.getsize(dst))


def finish(j, parts, files, tmp, end):
    """Jedan prolaz kroz ffmpeg: spajanje, sečenje i pretvaranje zajedno."""
    c, out = j["plan"], os.path.join(tmp, "gotovo." + j["plan"]["format"])
    cmd = ["ffmpeg", "-hide_banner", "-loglevel", "error", "-y"]
    for f in files:
        if c["end"]:
            cmd += ["-ss", f"{c['start']:.2f}"] + (["-to", f"{end:.2f}"] if end is not None else [])
        cmd += ["-i", f]
    aac = any((f.get("acodec") or "").startswith("mp4a") or f.get("ext") == "m4a" or (f.get("vcodec") == "none" and not f.get("acodec")) for f in parts)
    if j["mode"] == "video":
        cmd += ["-map", "0:v:0", "-map", "1:a:0" if len(files) > 1 else "0:a:0?", "-c:v", "copy"]
    else:
        cmd += ["-map", "0:a:0", "-vn"]
    if c["format"] == "mp3":
        cmd += ["-c:a", "libmp3lame", "-b:a", c["quality"] + "k"]
    elif c["format"] == "wav":
        cmd += ["-c:a", "pcm_s16le"]
    else:
        cmd += (["-c:a", "copy"] + (["-copypriorss", "0"] if c["end"] and j["mode"] == "audio" else [])) if aac else ["-c:a", "aac", "-b:a", "192k"]
        cmd += ["-movflags", "+faststart"]
    code, _, err = run_shell(*cmd, out, timeout=3600)
    if not os.path.exists(out) or os.path.getsize(out) < 100 or (code and err.strip()):
        raise RuntimeError("converter: " + (err.strip() or f"code {code}"))
    return out


def do_job(j):
    global next_done
    tmp = os.path.join(TMP, str(j["id"]))
    try:
        turn(j)
        again = True
        while True:
            try:
                attempt(j, tmp)
                if not j["stop"]:
                    j.update(state="gotovo", progress=1)
                break
            except TooBig:
                continue  # kreni ponovo sa nižim kvalitetom
            except Exception as e:
                if j["stop"] or isinstance(e, Cancelled):
                    raise Cancelled from None
                with lock:
                    infos.pop(j["video"], None)  # linkovi ističu, sledeći put uzmi sveže
                if again and not isinstance(e, Problem) and re.search(r"HTTP Error 403|Requested format|[Ee]xtract", str(e)):
                    again = False
                    continue
                raise
    except Cancelled:
        j["state"] = "otkazano"
    except Exception as e:
        if not isinstance(e, Problem):
            traceback.print_exc()
        j.update(state="greska", error=explain(e))
    finally:
        with lock:
            next_done += 1
            j.update(running=False, speed=0, eta=0, finished=next_done)
        shutil.rmtree(tmp, ignore_errors=True)


def playlist(pid):
    if not re.fullmatch(r"[\w-]{10,80}", pid or "", re.ASCII):
        raise Problem("That playlist link isn't complete. Copy it again from YouTube.")
    while not tools["ready"]:
        if tools["error"]:
            raise Problem(tools["error"])
        time.sleep(0.15)
    try:
        with yt_dlp.YoutubeDL(options(extract_flat=True, playlistend=200) | {"noplaylist": False}) as y:
            p = y.sanitize_info(y.extract_info("https://www.youtube.com/playlist?list=" + pid, download=False))
    except Exception:
        raise Problem("This playlist didn't open. It may be private, or a mix that YouTube makes just for you.") from None
    items = [{"id": e["id"], "title": e.get("title") or "", "channel": e.get("channel") or "", "duration": e.get("duration") or 0}
             for e in p.get("entries") or [] if re.fullmatch(r"[\w-]{11}", e.get("id") or "", re.ASCII) and not (e.get("title") or "").startswith(("[Private", "[Deleted"))]
    if not items:
        raise Problem("There's nothing to download in this playlist.")
    return {"title": p.get("title") or "", "items": items}


# ---------- ekran ----------

def find(q):
    with lock:
        j = next((j for j in jobs if j["id"] == q.get("id")), None)
    if not j:
        raise Problem("That item is no longer on the list.")
    return j


def api(path, q):
    if path == "start":
        return {"phone": True, "local": True}
    if path == "state":
        with lock:
            return {"tools": tools, "jobs": [{k: v for k, v in j.items() if k not in ("choice", "plan", "below", "stop", "file", "order", "running")} for j in jobs]}
    if path == "title":
        vid = video_id(q.get("url"))
        if not is_yt(vid):
            return {"id": vid}
        try:
            with fetch("https://www.youtube.com/oembed?format=json&url=" + urllib.parse.quote("https://www.youtube.com/watch?v=" + vid, safe=""), 6) as r:
                o = json.loads(r.read(1 << 18))
            return {"id": vid, "title": o.get("title", ""), "channel": o.get("author_name", "")}
        except Exception:
            return {"id": vid}
    if path == "info":
        e = get_info(video_id(q.get("url")))
        e.done.wait()
        if e.err:
            raise Problem(e.err)
        return summary(e.data)
    if path == "playlist":
        return playlist(q.get("list"))
    if path == "atonce":
        global at_once
        n = q.get("n")
        if not isinstance(n, int) or not 1 <= n <= MAX_AT_ONCE:
            raise Problem("That request isn't valid.")
        at_once = n
    elif path in ("cancelall", "retryall"):
        with lock:
            for j in reversed(jobs):
                if path == "cancelall" and j["state"] in ACTIVE:
                    j["stop"] = True
                elif path == "retryall" and j["state"] == "greska":
                    enqueue(j)
    elif path == "download":
        add_job(q)
    elif path == "cancel":
        j = find(q)
        j["stop"] = True
    elif path == "retry":
        j = find(q)
        with lock:
            if j["state"] in ("greska", "otkazano"):
                enqueue(j)
    elif path in ("remove", "clear"):
        one = find(q) if path == "remove" else None
        with lock:
            if one and one["state"] in ACTIVE:
                raise Problem("Cancel the download first.")
            jobs[:] = [j for j in jobs if (j is not one if one else j["state"] in ACTIVE)]
    elif path == "share":
        j = find(q)
        if not j["file"] or not os.path.exists(j["file"]):
            raise Problem("This file is no longer on your phone. Download it again.")
        run_shell("open", j["file"])
    elif path == "clipboard":
        return {"text": run_shell("pbpaste")[1][:20000]}
    elif path == "tools":
        if tools["error"]:
            tools["error"] = ""
            threading.Thread(target=prepare, daemon=True).start()
    else:
        return None
    return True


TYPES = {"html": "text/html; charset=utf-8", "js": "text/javascript; charset=utf-8", "css": "text/css; charset=utf-8", "svg": "image/svg+xml", "woff2": "font/woff2"}


def thumb(raw):
    """Instagram i Facebook ne daju da se njihove slike prikazuju drugde, pa je Skini preuzme sam."""
    try:
        vid = video_id(raw)
        if is_yt(vid):
            return None
        e = get_info(vid)
        e.done.wait(90)
        src = (e.data or {}).get("thumbnail") or ""
        if e.err or not src.startswith("https://"):
            return None
        with fetch(src, 15) as r:
            kind = r.headers.get("Content-Type") or ""
            if not kind.startswith("image/") or "svg" in kind:
                return None
            return kind, r.read(4 << 20)
    except Exception:
        return None


class Handler(http.server.BaseHTTPRequestHandler):
    def log_message(self, *a): pass

    def send(self, code, kind, body):
        self.send_response(code)
        self.send_header("Content-Type", kind)
        self.send_header("Content-Length", str(len(body)))
        self.send_header("Cache-Control", "no-store")
        self.send_header("Referrer-Policy", "no-referrer")
        self.send_header("Content-Security-Policy", "default-src 'self'; img-src 'self' data: https://i.ytimg.com; frame-ancestors 'none'")
        self.end_headers()
        self.wfile.write(body)

    def handle_any(self):
        u = urllib.parse.urlsplit(self.path)
        if self.headers.get("Host") != f"127.0.0.1:{PORT}":
            return self.send(403, "text/plain", b"forbidden")
        if not u.path.startswith("/api/"):
            name = u.path.lstrip("/") or "index.html"
            if self.command != "GET" or name not in WEB:
                return self.send(404, "text/plain", b"not found")
            return self.send(200, TYPES[name.rsplit(".", 1)[1]], zlib.decompress(base64.b64decode(WEB[name])))
        given = self.headers.get("X-Token") or (urllib.parse.parse_qs(u.query).get("t", [""])[0] if u.path == "/api/thumb" else "")
        if not secrets.compare_digest(given.encode(), TOKEN.encode()):
            return self.send(403, "text/plain", b"forbidden")
        if u.path == "/api/thumb":
            pic = thumb(urllib.parse.parse_qs(u.query).get("id", [""])[0])
            return self.send(200, pic[0], pic[1]) if pic else self.send(404, "text/plain", b"none")
        code = 200
        try:
            if self.command == "POST":
                q = json.loads(self.rfile.read(min(int(self.headers.get("Content-Length") or 0), 1 << 16)) or b"{}")
            else:
                q = {k: v[0] for k, v in urllib.parse.parse_qs(u.query).items()}
            out = api(u.path[5:], q if isinstance(q, dict) else {})
            if out is None:
                code, out = 404, {"error": "Not found."}
        except Problem as e:
            code, out = 400, {"error": str(e)}
        except Exception as e:
            traceback.print_exc()
            code, out = 400, {"error": f"Something went wrong ({type(e).__name__}). Close and reopen Skini."}
        self.send(code, "application/json; charset=utf-8", json.dumps(out).encode())

    def do_GET(self):
        try:
            self.handle_any()
        except (BrokenPipeError, ConnectionError):
            pass

    do_POST = do_GET


class Server(http.server.ThreadingHTTPServer):
    daemon_threads, allow_reuse_address, request_queue_size = True, True, 32

    def handle_error(self, request, client_address): pass


def alive():
    try:
        with socket.create_connection(("127.0.0.1", PORT), 2) as s:
            s.sendall(f"GET /icon.svg HTTP/1.0\r\nHost: 127.0.0.1:{PORT}\r\n\r\n".encode())
            return s.recv(12).startswith(b"HTTP/1.0 200")
    except OSError:
        return False


def serve(first):
    """iOS ume da ugasi vezu dok je aplikacija u pozadini, pa je ovde podižemo ponovo."""
    srv = first
    while True:
        t = threading.Thread(target=lambda s=srv: quiet(s.serve_forever, 0.3), daemon=True)
        t.start()
        bad = 0
        while bad < 2:
            time.sleep(1.5)
            bad = 0 if alive() else bad + 1
        threading.Thread(target=quiet, args=(srv.shutdown,), daemon=True).start()
        quiet(srv.server_close)
        while True:
            try:
                srv = Server(("127.0.0.1", PORT), Handler)
                break
            except OSError:
                time.sleep(0.5)


def quiet(f, *a):
    try:
        f(*a)
    except Exception:
        pass


def autostart(on):
    p, line = os.path.join(HOME, ".profile"), f'python3 "{os.path.abspath(__file__)}"'
    try:
        with open(p) as f:
            lines = f.read().splitlines()
    except OSError:
        lines = []
    keep = [x for x in lines if not (x.startswith("python3 ") and "skini" in x)]
    if on:
        keep.append(line)
    if keep != lines:
        with open(p, "w") as f:
            f.write("\n".join(keep) + "\n")


def show(url):
    if os.environ.get("SKINI_HOME"):
        print(url, flush=True)
    else:
        subprocess.run(["internalbrowser", url])


def main():
    if "--autostart-off" in sys.argv:
        autostart(False)
        print("Skini no longer opens by itself. Start it with: python3 skini.py")
        return
    os.makedirs(DATA, exist_ok=True)
    note = os.path.join(DATA, "adresa")
    try:
        srv = Server(("127.0.0.1", PORT), Handler)
    except OSError:  # već radi: samo prikaži njegov ekran
        if alive() and os.path.exists(note):
            with open(note) as f:
                show(f.read())
        else:
            print("Skini can't start because another app is using its connection. Close a-Shell mini completely and open it again.")
        return
    shutil.rmtree(TMP, ignore_errors=True)  # tek kad je sigurno da niko drugi ne skida
    url = f"http://127.0.0.1:{PORT}/?t={TOKEN}"
    with open(note, "w") as f:
        f.write(url)
    autostart(True)
    print("Skini is running. Keep this app open while it downloads.")
    threading.Thread(target=serve, args=(srv,), daemon=True).start()
    threading.Thread(target=prepare, daemon=True).start()
    show(url)
    while True:
        pump(0.15)


if __name__ == "__main__":
    try:
        main()
    except KeyboardInterrupt:
        print("\nSkini closed. Start it again with: python3 skini.py")
