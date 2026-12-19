package main

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
)

// Tools su tri besplatna programa koja rade težak posao: yt-dlp, ffmpeg i deno.
type Tools struct {
	Ready   bool
	Err     string
	running bool
	done    int64
	total   int64
	tag     string
}

func (t Tools) public() map[string]any {
	p := 0.0
	if t.total > 0 {
		p = float64(t.done) / float64(t.total)
	}
	return map[string]any{"ready": t.Ready, "error": t.Err, "progress": p, "doneMB": t.done >> 20, "totalMB": t.total >> 20}
}

const (
	ytRepo  = "https://github.com/yt-dlp/yt-dlp/releases/"
	ffRepo  = "https://github.com/yt-dlp/FFmpeg-Builds/releases/latest/download/"
	denoURL = "https://github.com/denoland/deno/releases/latest/download/deno-x86_64-pc-windows-msvc.zip"
	ffName  = "ffmpeg-master-latest-win64-gpl-shared.zip"
)

func exe(n string) string {
	if runtime.GOOS == "windows" {
		return n + ".exe"
	}
	return n
}

func (a *App) toolDir() string { return filepath.Join(a.dir, "alati") }
func (a *App) ytdlp() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return filepath.Join(a.toolDir(), "yt-dlp-"+a.tools.tag, exe("yt-dlp"))
}
func (a *App) ffmpegDir() string { return filepath.Join(a.toolDir(), "ffmpeg") }
func (a *App) deno() string      { return filepath.Join(a.toolDir(), "deno", exe("deno")) }

type toolState struct {
	Tag     string    `json:"tag"`
	Checked time.Time `json:"checked"`
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func (a *App) stateFile() string { return filepath.Join(a.toolDir(), "verzija.json") }
func (a *App) readState() (s toolState) {
	if b, err := os.ReadFile(a.stateFile()); err == nil {
		_ = json.Unmarshal(b, &s)
	}
	return
}
func (a *App) writeState(s toolState) {
	b, _ := json.Marshal(s)
	_ = os.WriteFile(a.stateFile(), b, 0o600)
}

func (a *App) prepareTools() {
	a.mu.Lock()
	if a.tools.running || a.tools.Ready {
		a.mu.Unlock()
		return
	}
	a.tools = Tools{running: true}
	a.mu.Unlock()
	a.changed()
	_ = os.MkdirAll(a.toolDir(), 0o700)
	for _, p := range []string{"preuzimanje-*.zip", "novo-*"} { // prekinuta priprema
		old, _ := filepath.Glob(filepath.Join(escapeGlob(a.toolDir()), p))
		for _, f := range old {
			_ = os.RemoveAll(f)
		}
	}

	st := a.readState()
	if st.Tag != "" && !exists(filepath.Join(a.toolDir(), "yt-dlp-"+st.Tag, exe("yt-dlp"))) {
		st.Tag = ""
	}
	var wg sync.WaitGroup
	errs := make([]error, 3)
	run := func(i int, f func() error) {
		wg.Add(1)
		go func() { defer wg.Done(); errs[i] = f() }()
	}
	if st.Tag == "" {
		run(0, func() error {
			tag, err := latestTag()
			if err == nil {
				err = a.getYtdlp(tag, true)
			}
			if err == nil {
				st = toolState{tag, time.Now()}
				a.writeState(st)
			}
			return err
		})
	}
	if !exists(filepath.Join(a.ffmpegDir(), exe("ffmpeg"))) || !exists(filepath.Join(a.ffmpegDir(), exe("ffprobe"))) {
		run(1, func() error {
			return a.install(ffRepo+ffName, ffRepo+"checksums.sha256", ffName, a.ffmpegDir(), true, func(n string) string {
				if path.Base(path.Dir(n)) != "bin" || path.Base(n) == "ffplay.exe" {
					return ""
				}
				return path.Base(n)
			})
		})
	}
	if !exists(a.deno()) {
		run(2, func() error {
			return a.install(denoURL, denoURL+".sha256sum", "", filepath.Dir(a.deno()), true, func(n string) string { return path.Base(n) })
		})
	}
	wg.Wait()
	err := errors.Join(errs...)
	a.mu.Lock()
	a.tools.running = false
	a.tools.tag = st.Tag
	a.tools.Ready = err == nil
	if err != nil {
		a.tools.Err = "Setup didn't finish. Check your internet connection and try again."
		var offline *net.OpError
		if !errors.As(err, &offline) {
			a.tools.Err += " (" + strings.SplitN(err.Error(), "\n", 2)[0] + ")"
		}
	}
	a.mu.Unlock()
	a.changed()
	if err == nil && time.Since(st.Checked) > 20*time.Hour {
		a.refreshTool()
	}
}

// refreshTool traži noviju verziju odmah posle neuspeha, najviše jednom na 10 minuta.
func (a *App) refreshTool() {
	a.refresh.Lock()
	defer a.refresh.Unlock()
	if time.Since(a.refreshed) < 10*time.Minute {
		return
	}
	a.refreshed = time.Now()
	a.updateYtdlp(a.readState())
}

// YouTube se često menja, pa se yt-dlp jednom dnevno tiho osvežava.
func (a *App) updateYtdlp(st toolState) {
	tag, err := latestTag()
	if err != nil {
		return
	}
	if tag != st.Tag {
		if a.getYtdlp(tag, false) != nil {
			return
		}
		a.mu.Lock()
		a.tools.tag = tag
		a.mu.Unlock()
	}
	a.writeState(toolState{tag, time.Now()})
	// Starije verzije brišemo, osim prethodne koja je možda još u upotrebi.
	dirs, _ := filepath.Glob(filepath.Join(a.toolDir(), "yt-dlp-*"))
	for _, d := range dirs {
		if b := filepath.Base(d); b != "yt-dlp-"+tag && b != "yt-dlp-"+st.Tag {
			_ = os.RemoveAll(d)
		}
	}
}

var tagRe = regexp.MustCompile(`^[0-9][0-9.]{6,20}$`)

func latestTag() (string, error) {
	c := http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := c.Get(ytRepo + "latest/download/SHA2-256SUMS")
	if err != nil {
		return "", err
	}
	res.Body.Close()
	tag := path.Base(path.Dir(res.Header.Get("Location")))
	if !tagRe.MatchString(tag) {
		return "", fmt.Errorf("unknown tool version (%d)", res.StatusCode)
	}
	return tag, nil
}

func (a *App) getYtdlp(tag string, show bool) error {
	b := ytRepo + "download/" + tag + "/"
	return a.install(b+"yt-dlp_win.zip", b+"SHA2-256SUMS", "yt-dlp_win.zip", filepath.Join(a.toolDir(), "yt-dlp-"+tag), show, func(n string) string { return n })
}

type counter struct {
	a    *App
	show bool
}

func (c counter) Write(p []byte) (int, error) {
	if c.show {
		c.a.mu.Lock()
		c.a.tools.done += int64(len(p))
		c.a.mu.Unlock()
		c.a.changed()
	}
	return len(p), nil
}

// install preuzme zip, proveri SHA-256 i raspakuje ga tek kad je sve ispravno.
func (a *App) install(url, sumURL, name, dst string, show bool, pick func(string) string) error {
	want, err := checksum(sumURL, name)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return fmt.Errorf("the server answered %d", res.StatusCode)
	}
	if show && res.ContentLength > 0 {
		a.mu.Lock()
		a.tools.total += res.ContentLength
		a.mu.Unlock()
	}
	tmp, err := os.CreateTemp(a.toolDir(), "preuzimanje-*.zip")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	h := sha256.New()
	if _, err = io.Copy(io.MultiWriter(tmp, h, counter{a, show}), res.Body); err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); !strings.EqualFold(got, want) {
		return fmt.Errorf("%s failed its integrity check", path.Base(url))
	}
	fi, _ := tmp.Stat()
	z, err := zip.NewReader(tmp, fi.Size())
	if err != nil {
		return err
	}
	stage, err := os.MkdirTemp(a.toolDir(), "novo-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	for _, f := range z.File {
		n := pick(f.Name)
		if n == "" || f.FileInfo().IsDir() {
			continue
		}
		if !filepath.IsLocal(filepath.FromSlash(n)) {
			return fmt.Errorf("invalid archive")
		}
		p := filepath.Join(stage, filepath.FromSlash(n))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			return err
		}
		if err := extract(f, p); err != nil {
			return err
		}
	}
	_ = os.RemoveAll(dst)
	// Antivirus ume kratko da drži nove fajlove, pa preimenovanje ponavljamo.
	for i := 0; ; i++ {
		if err = os.Rename(stage, dst); err == nil || i == 20 {
			return err
		}
		time.Sleep(300 * time.Millisecond)
	}
}

func extract(f *zip.File, p string) error {
	r, err := f.Open()
	if err != nil {
		return err
	}
	defer r.Close()
	w, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o700)
	if err != nil {
		return err
	}
	if _, err = io.Copy(w, r); err != nil {
		w.Close()
		return err
	}
	return w.Close()
}

var shaRe = regexp.MustCompile(`(?i)\b[0-9a-f]{64}\b`)

func checksum(url, name string) (string, error) {
	c := http.Client{Timeout: 30 * time.Second}
	res, err := c.Get(url)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return "", err
	}
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Fields(l)
		if name != "" && (len(f) < 2 || strings.TrimPrefix(f[len(f)-1], "*") != name) {
			continue
		}
		if m := shaRe.FindString(l); m != "" {
			return m, nil
		}
	}
	return "", fmt.Errorf("no checksum for %s", path.Base(url))
}
