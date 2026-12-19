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
jobs, infos, work, shell = [], {}, queue.Queue(), queue.Queue()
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


BAD_LINK = "That isn't a YouTube link. Paste a video link, such as youtube.com/watch?v=…"


def video_id(raw):
    raw = (raw or "").strip()
    if "://" not in raw:
        raw = "https://" + raw
    try:
        u = urllib.parse.urlsplit(raw)
        host = (u.hostname or "").lower().removeprefix("www.")
    except ValueError:
        raise Problem(BAD_LINK) from None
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
        raise Problem(BAD_LINK)
    if not re.fullmatch(r"[\w-]{11}", vid, re.ASCII):
        raise Problem("There's no video in that link. Open the video on YouTube and copy its link.")
    return vid


ERRORS = (
    ("not a bot", "YouTube is asking this network for verification. Switch between Wi-Fi and mobile data, or wait a while."),
    ("http error 429", "YouTube is limiting this network right now. Switch between Wi-Fi and mobile data, or wait a while."),
    ("http error 403", "YouTube refused this download. Try again in a few minutes. If it keeps happening, close and reopen Skini so it can update."),
    ("private video", "This video is private, so it can't be downloaded."),
    ("confirm your age", "This video is age-restricted and needs a YouTube sign-in."),
    ("members-only", "This video is for channel members only."),
    ("join this channel", "This video is for channel members only."),
    ("in your country", "This video isn't available in your country."),
    ("drm protected", "This video is protected and can't be downloaded."),
    ("has been removed", "This video has been removed from YouTube."),
    ("video unavailable", "This video isn't available. Check that it opens on YouTube."),
    ("no space left", "There isn't enough space on your phone."),
    ("libmp3lame", "MP3 isn't available on this phone. Choose M4A instead."),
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
            d = y.extract_info("https://www.youtube.com/watch?v=" + vid, download=False)
            d = json.loads(json.dumps(y.sanitize_info(d, True)))
        if d.get("live_status") in ("is_live", "is_upcoming"):
            raise Problem("This stream is still live or hasn't started. Download it once it ends.")
        if not [f for f in d.get("formats") or [] if is_video(f) or is_audio(f)]:
            raise Problem("YouTube offers nothing to download for this video right now. Try again later.")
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
    return s or "YouTube video"


def detail(j, label=None):
    c = j["choice"]
    t = ("MP3 " + c["quality"] + " kbps" if c["format"] == "mp3" else c["format"].upper()) if j["mode"] == "audio" else "MP4 " + (label or c["quality"] + "p")
    return t + (f", {clock(c['start'])}–{clock(c['end'])}" if c["end"] else "")


ACTIVE = ("ceka", "cita", "skida", "obradjuje")


def valid(q):
    c = q.get("choice") or {}
    try:
        out = {"format": c["format"], "quality": c["quality"], "start": float(c.get("start") or 0), "end": float(c.get("end") or 0)}
    except (KeyError, TypeError, ValueError):
        return None
    ok = (q.get("mode") == "audio" and out["format"] in ("mp3", "m4a", "wav") and out["quality"] in ("320", "256", "192", "128")
          or q.get("mode") == "video" and out["format"] == "mp4" and out["quality"] in ("1080", "720", "480", "360"))
    s, e = out["start"], out["end"]
    return out if ok and math.isfinite(s) and math.isfinite(e) and s >= 0 and (e > s or (e == 0 and s == 0)) else None


next_id = 0


def add_job(q):
    global next_id
    vid, c = video_id(q.get("url")), valid(q)
    if not c:
        raise Problem("That request isn't valid.")
    with lock:
        next_id += 1
        j = {"id": next_id, "video": vid, "mode": q["mode"], "title": str(q.get("title") or "")[:300], "detail": "", "state": "ceka",
             "progress": 0, "speed": 0, "eta": 0, "size": 0, "file": "", "folder": "", "error": "", "phone": True, "choice": c, "stop": False}
        j["detail"] = detail(j)
        jobs.insert(0, j)
    work.put(j)


def pump():
    """iOS komande (meni za deljenje, nalepi) idu samo iz glavne niti."""
    if threading.current_thread() is not threading.main_thread():
        return
    while True:
        try:
            cmd, out = shell.get_nowait()
        except queue.Empty:
            return
        try:
            r = subprocess.run(cmd, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
            out.put((r.returncode, (r.stdout or b"").decode("utf-8", "replace")))
        except Exception as e:
            out.put((1, str(e)))


def run_shell(*cmd, timeout=60):
    out = queue.Queue()
    shell.put((list(cmd), out))
    try:
        return out.get(timeout=timeout)
    except queue.Empty:
        raise Problem("Skini is busy finishing a file. Try again in a moment.") from None


def choose(j, d):
    c = j["choice"]
    if j["mode"] == "audio":
        fmt = {"m4a": "ba[ext=m4a]/ba[acodec^=mp4a]/ba/b"}.get(c["format"], "ba/b")
        pp = {"key": "FFmpegExtractAudio", "preferredcodec": c["format"]}
        if c["format"] == "mp3":
            pp["preferredquality"] = c["quality"]
        return {"format": fmt, "format_sort": ["lang"], "postprocessors": [pp]}, None
    fs = phone_formats(d)
    if not fs:
        raise Problem("YouTube offers no picture for this one. Switch to Audio and download it again.")
    under = [f for f in fs if step(f) <= int(c["quality"])]
    best = max(under, key=lambda f: (step(f), short_side(f))) if under else min(fs, key=lambda f: (step(f), short_side(f)))
    avc = "[vcodec^=avc]" if fs[0]["vcodec"].startswith("avc") else ""
    return {"format": f"bv*{avc}+ba[ext=m4a]/bv*{avc}+ba[acodec^=mp4a]/b{avc}/bv*{avc}+ba/bv*+ba/b", "merge_output_format": "mp4",
            "format_sort": ["lang", f"res:{short_side(best)}", "fps", "acodec:aac"],
            "postprocessors": [{"key": "FFmpegVideoRemuxer", "preferedformat": "mp4"}]}, f"{step(best) or short_side(best)}p"


def attempt(j):
    j.update(state="cita", progress=0, speed=0, eta=0)
    e = get_info(j["video"])
    while not e.done.wait(0.1):
        pump()
        if j["stop"]:
            raise Cancelled
    if e.err:
        raise Problem(e.err)
    d = e.data
    opts, label = choose(j, d)
    c, name = j["choice"], clean(d.get("title"))
    if label:
        name += " " + label
    dur = d.get("duration") or 0
    if c["end"]:
        if dur and c["start"] >= dur:
            raise Problem("The clip starts after the video ends.")
        name += f" from {clock(c['start'], '.')} to {clock(c['end'], '.')}"
    j.update(title=d.get("title") or j["title"], detail=detail(j, label), state="skida")
    stage = {"n": 0, "fmt": None}

    def hook(p):
        pump()
        if j["stop"]:
            raise Cancelled
        if p["status"] != "downloading":
            return
        f = (p.get("info_dict") or {}).get("format_id")
        if f != stage["fmt"]:
            stage.update(n=stage["n"] + 1, fmt=f)
        total = p.get("total_bytes") or p.get("total_bytes_estimate") or 0
        lo, hi = (0, .9) if stage["n"] < 2 else (.9, .97)
        if total:
            j["progress"] = max(j["progress"], lo + (hi - lo) * min(1, (p.get("downloaded_bytes") or 0) / total))
        j.update(speed=p.get("speed") or 0, eta=p.get("eta") or 0)

    def after(p):
        pump()
        if j["stop"]:
            raise Cancelled
        j.update(state="obradjuje", progress=max(j["progress"], .97), speed=0, eta=0)

    shutil.rmtree(TMP, ignore_errors=True)
    os.makedirs(TMP)
    opts = options(outtmpl=os.path.join(TMP, "klip.%(ext)s"), progress_hooks=[hook], postprocessor_hooks=[after], nopart=True, overwrites=True,
                   http_chunk_size=10 << 20, concurrent_fragment_downloads=4, updatetime=False, **opts)
    with yt_dlp.YoutubeDL(opts) as y:
        res = y.process_ie_result(json.loads(json.dumps(d)), download=True)
    src = res["requested_downloads"][0]["filepath"]
    if c["end"]:
        src = trim(j, src, c["start"], None if dur and c["end"] >= math.floor(dur) else c["end"])
    if j["stop"]:
        raise Cancelled
    os.makedirs(DONE, exist_ok=True)
    ext, n = os.path.splitext(src)[1], 1
    while os.path.exists(dst := os.path.join(DONE, name + (f" ({n})" if n > 1 else "") + ext)):
        n += 1
    os.replace(src, dst)
    j.update(file=dst, size=os.path.getsize(dst))


def trim(j, src, start, end):
    j.update(state="obradjuje", progress=max(j["progress"], .97), speed=0, eta=0)
    out = os.path.join(TMP, "isecak" + os.path.splitext(src)[1])
    cmd = ["ffmpeg", "-hide_banner", "-loglevel", "error", "-y", "-ss", f"{start:.2f}"]
    if end is not None:
        cmd += ["-to", f"{end:.2f}"]
    r = subprocess.run([*cmd, "-i", src, "-map", "0", "-c", "copy", out], stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
    if not os.path.exists(out) or os.path.getsize(out) < 100:
        raise Problem("The clip couldn't be cut. Download the full video instead.") from RuntimeError((r.stderr or b"").decode("utf-8", "replace"))
    return out


def do_job(j):
    if j["stop"]:
        j["state"] = "otkazano"
        return
    for again in (True, False):
        try:
            attempt(j)
            j.update(state="gotovo", progress=1)
        except BaseException as e:
            if j["stop"] or isinstance(e, Cancelled):
                j["state"] = "otkazano"
            elif again and not isinstance(e, Problem) and re.search(r"HTTP Error 403|Requested format|[Ee]xtract", str(e)):
                with lock:
                    infos.pop(j["video"], None)  # linkovi ističu, uzmi sveže
                continue
            else:
                if not isinstance(e, Problem):
                    traceback.print_exc()
                with lock:
                    infos.pop(j["video"], None)
                j.update(state="greska", error=explain(e))
            if isinstance(e, KeyboardInterrupt):
                raise
        break
    j.update(speed=0, eta=0)
    shutil.rmtree(TMP, ignore_errors=True)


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
            return {"tools": tools, "jobs": [{k: v for k, v in j.items() if k not in ("choice", "stop", "file")} for j in jobs]}
    if path == "title":
        vid = video_id(q.get("url"))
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
    if path == "download":
        add_job(q)
    elif path == "cancel":
        j = find(q)
        j["stop"] = True
        if j["state"] == "ceka":
            j["state"] = "otkazano"
    elif path == "retry":
        j = find(q)
        with lock:
            if j["state"] in ("greska", "otkazano"):
                j.update(state="ceka", stop=False, error="", progress=0)
                work.put(j)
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
        if not secrets.compare_digest(self.headers.get("X-Token", "").encode(), TOKEN.encode()):
            return self.send(403, "text/plain", b"forbidden")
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
        pump()
        try:
            j = work.get(timeout=0.15)
        except queue.Empty:
            continue
        do_job(j)


if __name__ == "__main__":
    try:
        main()
    except KeyboardInterrupt:
        print("\nSkini closed. Start it again with: python3 skini.py")
