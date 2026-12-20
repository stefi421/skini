// Skini: mala lokalna aplikacija za preuzimanje klipova i zvuka sa YouTube-a, TikToka, Instagrama i Facebooka.
package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

//go:embed web
var webFS embed.FS

type Choice struct {
	Quality string `json:"quality"`
	Format  string `json:"format"`
	Folder  string `json:"folder"`
	// Isečak u sekundama; nula u End znači ceo klip.
	Start float64 `json:"start,omitempty"`
	End   float64 `json:"end,omitempty"`
	// Limit je najveća veličina u MB (nula: bez granice), a Fit šta da popusti: quality ili length.
	Limit int    `json:"limit,omitempty"`
	Fit   string `json:"fit,omitempty"`
}
type Settings struct {
	Mode  string `json:"mode"`
	Video Choice `json:"video"`
	Audio Choice `json:"audio"`
	// AtOnce je koliko se klipova skida istovremeno.
	AtOnce int    `json:"atOnce"`
	Full   bool   `json:"full"` // svi izbori; inače samo dva dugmeta
	Limit  int    `json:"limit"`
	Fit    string `json:"fit"`
}

type App struct {
	mu        sync.Mutex
	dir       string
	token     string
	settings  Settings
	tools     Tools
	jobs      []*Job
	infos     map[string]*infoEntry
	nextOrder int
	nextDone  int
	version   atomic.Int64
	clients   atomic.Int32
	nextID    int
	phoneMu   sync.Mutex
	phone     phoneLink
	sending   atomic.Int32 // fajlovi koji upravo idu na telefon
	refresh   sync.Mutex
	refreshed time.Time
	window    atomic.Int32 // koliko prozora pregledača još radi
}

func (a *App) changed() { a.version.Add(1) }

func (a *App) saveSettings() {
	b, _ := json.MarshalIndent(a.settings, "", "  ")
	_ = os.WriteFile(filepath.Join(a.dir, "podesavanja.json"), b, 0o600)
}

func validChoice(c Choice, audio bool) bool {
	if !filepath.IsAbs(c.Folder) || c.Start < 0 || (c.End != 0 && c.End <= c.Start) || (c.End == 0 && c.Start != 0) || !validFit(c.Limit, c.Fit) {
		return false
	}
	if audio {
		return in(c.Format, "mp3", "m4a", "wav", "flac", "opus") && in(c.Quality, "320", "256", "192", "128")
	}
	return in(c.Format, "mp4", "mkv", "webm") && in(c.Quality, "best", "4320", "2160", "1440", "1080", "720", "480", "360")
}
func in(s string, opts ...string) bool {
	for _, o := range opts {
		if s == o {
			return true
		}
	}
	return false
}

func (a *App) loadSettings() {
	def := Settings{Mode: "video", AtOnce: 3, Fit: "quality",
		Video: Choice{Quality: "1080", Format: "mp4", Folder: knownFolder("downloads")},
		Audio: Choice{Quality: "320", Format: "mp3", Folder: knownFolder("downloads")}}
	s := def
	if b, err := os.ReadFile(filepath.Join(a.dir, "podesavanja.json")); err == nil {
		_ = json.Unmarshal(b, &s)
	}
	if !in(s.Mode, "video", "audio") {
		s.Mode = "video"
	}
	if s.AtOnce < 1 || s.AtOnce > maxAtOnce {
		s.AtOnce = 3
	}
	if !validFit(s.Limit, s.Fit) || s.Fit == "" {
		s.Limit, s.Fit = 0, "quality"
	}
	if !validChoice(s.Video, false) {
		s.Video = def.Video
	}
	if !validChoice(s.Audio, true) {
		s.Audio = def.Audio
	}
	a.settings = s
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(v)
}
func fail(w http.ResponseWriter, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(400)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func (a *App) snapshot(phone bool) []byte {
	a.mu.Lock()
	defer a.mu.Unlock()
	jobs := a.jobs
	if phone {
		jobs = []*Job{}
		for _, j := range a.jobs {
			if j.Phone {
				jobs = append(jobs, j)
			}
		}
	}
	b, _ := json.Marshal(map[string]any{"tools": a.tools.public(), "jobs": jobs})
	return b
}

// routes pravi ili pun pristup za prozor na računaru, ili sužen za telefon (phoneKey).
func (a *App) routes(port int, phoneKey string) http.Handler {
	phone, token := phoneKey != "", a.token
	if phone {
		token = phoneKey
	}
	mux := http.NewServeMux()
	sub, _ := fs.Sub(webFS, "web")
	mux.Handle("/", http.FileServer(http.FS(sub)))

	// Samo prozor aplikacije zna token, pa druge stranice u pregledaču ne mogu da je koriste.
	api := func(path string, h http.HandlerFunc) {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			t := r.Header.Get("X-Token")
			if t == "" {
				t = r.URL.Query().Get("t")
			}
			if subtle.ConstantTimeCompare([]byte(t), []byte(token)) != 1 {
				http.Error(w, "forbidden", 403)
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, 1<<16)
			h(w, r)
		})
	}
	api("GET /api/start", func(w http.ResponseWriter, r *http.Request) {
		if phone {
			reply(w, map[string]any{"phone": true})
			return
		}
		a.mu.Lock()
		s := a.settings
		a.mu.Unlock()
		reply(w, map[string]any{"settings": s, "folders": []map[string]string{
			{"name": "Downloads", "path": knownFolder("downloads")},
			{"name": "Desktop", "path": knownFolder("desktop")},
			{"name": "Videos", "path": knownFolder("videos")},
			{"name": "Music", "path": knownFolder("music")},
		}})
	})
	api("GET /api/events", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-store")
		if !phone { // aplikaciju drži otvorenom samo prozor na računaru
			a.clients.Add(1)
			defer a.clients.Add(-1)
		}
		f := w.(http.Flusher)
		last := int64(-1)
		tick := time.NewTicker(120 * time.Millisecond)
		defer tick.Stop()
		beat := time.Now()
		for {
			if v := a.version.Load(); v != last {
				last = v
				if _, err := fmt.Fprintf(w, "data: %s\n\n", a.snapshot(phone)); err != nil {
					return
				}
				f.Flush()
			} else if time.Since(beat) > 10*time.Second {
				beat = time.Now()
				if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
					return
				}
				f.Flush()
			}
			select {
			case <-r.Context().Done():
				return
			case <-tick.C:
			}
		}
	})
	api("GET /api/title", func(w http.ResponseWriter, r *http.Request) {
		id, err := videoID(r.URL.Query().Get("url"))
		if err != nil {
			fail(w, err.Error())
			return
		}
		reply(w, quickTitle(r.Context(), id))
	})
	api("GET /api/thumb", a.thumb)
	api("GET /api/info", func(w http.ResponseWriter, r *http.Request) {
		id, err := videoID(r.URL.Query().Get("url"))
		if err != nil {
			fail(w, err.Error())
			return
		}
		e := a.info(id)
		select {
		case <-e.done:
		case <-r.Context().Done():
			return
		}
		if e.err != nil {
			fail(w, e.err.Error())
			return
		}
		reply(w, e.summary())
	})
	api("GET /api/playlist", func(w http.ResponseWriter, r *http.Request) {
		p, err := a.playlist(r.Context(), r.URL.Query().Get("list"))
		if err != nil {
			fail(w, err.Error())
			return
		}
		reply(w, p)
	})
	// Otkaži sve ili ponovi sve neuspele, samo u okviru liste koju taj ekran vidi.
	each := func(path string, fn func(*Job)) {
		api(path, func(w http.ResponseWriter, r *http.Request) {
			a.mu.Lock()
			list := append([]*Job{}, a.jobs...)
			a.mu.Unlock()
			for i := len(list) - 1; i >= 0; i-- {
				if !phone || list[i].Phone {
					fn(list[i])
				}
			}
			reply(w, true)
		})
	}
	each("POST /api/cancelall", func(j *Job) {
		a.mu.Lock()
		stop, on := j.cancel, j.active()
		a.mu.Unlock()
		if on && stop != nil {
			stop()
		}
	})
	each("POST /api/retryall", func(j *Job) {
		a.mu.Lock()
		failed := j.State == "greska"
		a.mu.Unlock()
		if failed {
			_ = a.retry(j)
		}
	})
	api("POST /api/download", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			URL, Mode, Title string
			Choice           Choice
		}
		bad := json.NewDecoder(r.Body).Decode(&q) != nil || !in(q.Mode, "video", "audio")
		if phone { // telefon nikad ne bira fasciklu na računaru
			q.Choice.Folder = a.phoneDir()
			bad = bad || !validPhoneChoice(q.Mode, q.Choice)
		}
		if bad || !validChoice(q.Choice, q.Mode == "audio") {
			fail(w, "That request isn't valid.")
			return
		}
		id, err := videoID(q.URL)
		if err != nil {
			fail(w, err.Error())
			return
		}
		a.addJob(id, q.Mode, q.Title, q.Choice, phone)
		reply(w, true)
	})
	job := func(path string, fn func(*Job) error) {
		api(path, func(w http.ResponseWriter, r *http.Request) {
			var q struct{ ID int }
			_ = json.NewDecoder(r.Body).Decode(&q)
			a.mu.Lock()
			var j *Job
			for _, x := range a.jobs {
				if x.ID == q.ID && (!phone || x.Phone) {
					j = x
				}
			}
			a.mu.Unlock()
			if j == nil {
				fail(w, "That item is no longer on the list.")
				return
			}
			if err := fn(j); err != nil {
				fail(w, err.Error())
				return
			}
			reply(w, true)
		})
	}
	job("POST /api/cancel", func(j *Job) error { j.cancel(); return nil })
	job("POST /api/retry", a.retry)
	job("POST /api/remove", a.remove)
	api("POST /api/clear", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		keep := []*Job{}
		for _, j := range a.jobs {
			if j.active() || (phone && !j.Phone) {
				keep = append(keep, j)
			} else {
				j.dropPhoneFile()
			}
		}
		a.jobs = keep
		a.mu.Unlock()
		a.changed()
		reply(w, true)
	})
	api("POST /api/tools", func(w http.ResponseWriter, r *http.Request) { go a.prepareTools(); reply(w, true) })
	if phone {
		api("GET /api/file", func(w http.ResponseWriter, r *http.Request) {
			a.mu.Lock()
			var j *Job
			for _, x := range a.jobs {
				if x.Phone && strconv.Itoa(x.ID) == r.URL.Query().Get("id") {
					j = x
				}
			}
			a.mu.Unlock()
			if j == nil {
				http.Error(w, "This file is no longer on your PC. Download it again.", 404)
				return
			}
			a.sendFile(w, r, j)
		})
	} else {
		api("POST /api/settings", func(w http.ResponseWriter, r *http.Request) {
			var s Settings
			if json.NewDecoder(r.Body).Decode(&s) != nil || !in(s.Mode, "video", "audio") || s.AtOnce < 1 || s.AtOnce > maxAtOnce || !validFit(s.Limit, s.Fit) || !validChoice(s.Video, false) || !validChoice(s.Audio, true) {
				fail(w, "Those settings aren't valid.")
				return
			}
			a.mu.Lock()
			a.settings = s
			a.saveSettings()
			a.mu.Unlock()
			reply(w, true)
		})
		withFile := func(fn func(string) error) func(*Job) error {
			return func(j *Job) error {
				a.mu.Lock()
				p := j.File
				a.mu.Unlock()
				if _, err := os.Stat(p); p == "" || err != nil {
					return fmt.Errorf("The file is no longer in that folder.")
				}
				return fn(p)
			}
		}
		job("POST /api/show", withFile(showInFolder))
		job("POST /api/open", withFile(openFile))
		api("POST /api/pick", func(w http.ResponseWriter, r *http.Request) {
			p, err := pickFolder()
			if err != nil {
				fail(w, "Couldn't open the folder picker: "+err.Error())
				return
			}
			reply(w, map[string]string{"path": p})
		})
		api("POST /api/clipboard", func(w http.ResponseWriter, r *http.Request) {
			reply(w, map[string]string{"text": clipboardText()})
		})
		api("POST /api/window", func(w http.ResponseWriter, r *http.Request) { go a.openWindow(port); reply(w, true) })

		api("GET /api/phone", func(w http.ResponseWriter, r *http.Request) { reply(w, a.phoneState()) })
		api("POST /api/phone", func(w http.ResponseWriter, r *http.Request) {
			var q struct{ On bool }
			if json.NewDecoder(r.Body).Decode(&q) != nil {
				fail(w, "That request isn't valid.")
				return
			}
			if err := a.setPhone(q.On); err != nil {
				fail(w, err.Error())
				return
			}
			reply(w, a.phoneState())
		})
	}

	host := fmt.Sprintf("127.0.0.1:%d", port)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if (!phone && r.Host != host) || (phone && !localOnly(r.RemoteAddr)) {
			http.Error(w, "forbidden", 403)
			return
		}
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data: https://i.ytimg.com; frame-ancestors 'none'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-cache")
		mux.ServeHTTP(w, r)
	})
}

func (a *App) url(port int) string { return fmt.Sprintf("http://127.0.0.1:%d/?t=%s", port, a.token) }

// Prati prozor, da uspavan ili zamrznut prozor ne bi ugasio aplikaciju ispod sebe.
func (a *App) openWindow(port int) error {
	cmd, err := openWindow(a.url(port), a.dir)
	if err == nil && cmd != nil {
		a.window.Add(1)
		go func() { _ = cmd.Wait(); a.window.Add(-1) }()
	}
	return err
}

func (a *App) busy() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.sending.Load() > 0 {
		return true
	}
	for _, j := range a.jobs {
		if j.active() {
			return true
		}
	}
	return false
}

// Ako je aplikacija već pokrenuta, samo otvori njen prozor.
func alreadyRunning(lock string) bool {
	b, err := os.ReadFile(lock)
	if err != nil {
		return false
	}
	p := strings.Fields(string(b))
	if len(p) != 2 {
		return false
	}
	req, err := http.NewRequest("POST", "http://127.0.0.1:"+p[0]+"/api/window", nil)
	if err != nil {
		return false
	}
	req.Header.Set("X-Token", p[1])
	c := http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{}}
	res, err := c.Do(req)
	if err != nil {
		return false
	}
	res.Body.Close()
	return res.StatusCode == 200
}

func main() {
	base, err := os.UserConfigDir()
	if d := os.Getenv("LOCALAPPDATA"); d != "" {
		base = d
	} else if err != nil {
		base = os.TempDir()
	}
	dir := filepath.Join(base, "Skini")
	_ = os.MkdirAll(filepath.Join(dir, "info"), 0o700)
	lock := filepath.Join(dir, "instanca")
	if alreadyRunning(lock) {
		return
	}
	buf := make([]byte, 24)
	_, _ = rand.Read(buf)
	a := &App{dir: dir, token: hex.EncodeToString(buf), infos: map[string]*infoEntry{}, jobs: []*Job{}}
	a.loadSettings()
	first := a.settings

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		alert("Skini couldn't start: " + err.Error())
		return
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = os.WriteFile(lock, []byte(fmt.Sprintf("%d %s", port, a.token)), 0o600)
	srv := &http.Server{Handler: a.routes(port, ""), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	go a.prepareTools()
	a.loadPhone()
	// Ostaci ako je računar ugašen usred skidanja.
	for _, f := range []string{first.Video.Folder, first.Audio.Folder} {
		old, _ := filepath.Glob(filepath.Join(escapeGlob(f), ".skini-*"))
		for _, d := range old {
			_ = os.RemoveAll(d)
		}
	}

	if os.Getenv("SKINI_BEZ_PROZORA") != "" {
		fmt.Println(a.url(port))
	} else if err := a.openWindow(port); err != nil {
		alert("Couldn't open the window: " + err.Error())
		return
	}

	// Kad se prozor zatvori, sačekaj započeta preuzimanja pa se ugasi.
	idle := 0
	seen := false
	for start := time.Now(); ; time.Sleep(time.Second) {
		if a.clients.Load() > 0 {
			seen, idle = true, 0
			continue
		}
		if a.busy() || (!seen && time.Since(start) < 90*time.Second) {
			idle = 0
			continue
		}
		limit := 5
		if a.window.Load() > 0 {
			limit = 600
		}
		if idle++; idle > limit {
			break
		}
	}
	a.stopPhone()
	_ = os.Remove(lock)
	_ = os.RemoveAll(filepath.Join(dir, "info"))
	ctx, c := context.WithTimeout(context.Background(), time.Second)
	defer c()
	_ = srv.Shutdown(ctx)
}
