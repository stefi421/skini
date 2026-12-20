package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

var idRe = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)

var errBadLink = errors.New("That link isn't from YouTube, TikTok, Instagram or Facebook. Copy the video's link and paste it here.")

// videoID prihvata sve uobičajene oblike YouTube linka i vraća samo ID klipa; za druge sajtove sređen link.
func videoID(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	bad := errBadLink
	if err != nil || !in(strings.ToLower(u.Scheme), "http", "https") {
		return "", bad
	}
	h := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	id := ""
	switch h {
	case "youtu.be":
		id = parts[0]
	case "youtube.com", "m.youtube.com", "music.youtube.com", "youtube-nocookie.com":
		if id = u.Query().Get("v"); id == "" && len(parts) == 2 && in(parts[0], "shorts", "live", "embed", "v") {
			id = parts[1]
		}
		if id == "" && u.Query().Get("list") != "" {
			return "", errors.New("That link is a whole playlist. Open one video from it and paste that link.")
		}
	default:
		return otherSite(u, h)
	}
	if !idRe.MatchString(id) {
		return "", errors.New("There's no video in that link. Open the video on YouTube and copy its link.")
	}
	return id, nil
}

func quickTitle(ctx context.Context, id string) map[string]string {
	out := map[string]string{"id": id}
	if !isYT(id) {
		return out // naslov stiže sa ostalim podacima
	}
	ctx, c := context.WithTimeout(ctx, 6*time.Second)
	defer c()
	req, _ := http.NewRequestWithContext(ctx, "GET", "https://www.youtube.com/oembed?format=json&url="+url.QueryEscape(watch(id)), nil)
	if res, err := http.DefaultClient.Do(req); err == nil {
		defer res.Body.Close()
		var o struct {
			Title  string `json:"title"`
			Author string `json:"author_name"`
		}
		if res.StatusCode == 200 && json.NewDecoder(io.LimitReader(res.Body, 1<<18)).Decode(&o) == nil {
			out["title"], out["channel"] = o.Title, o.Author
		}
	}
	return out
}

func watch(id string) string {
	if !isYT(id) {
		return id
	}
	return "https://www.youtube.com/watch?v=" + id
}

type format struct {
	VCodec string  `json:"vcodec"`
	ACodec string  `json:"acodec"`
	Ext    string  `json:"ext"`
	Note   string  `json:"format_note"`
	W      float64 `json:"width"`
	H      float64 `json:"height"`
	FPS    float64 `json:"fps"`
	Size   float64 `json:"filesize"`
	Approx float64 `json:"filesize_approx"`
	TBR    float64 `json:"tbr"`
}
type videoInfo struct {
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	Channel   string   `json:"channel"`
	Duration  float64  `json:"duration"`
	Thumbnail string   `json:"thumbnail"`
	Live      string   `json:"live_status"`
	Formats   []format `json:"formats"`
}
type infoEntry struct {
	done chan struct{}
	at   time.Time
	file string
	v    videoInfo
	err  error
	raw  string // sirova greška
}

func (f format) video() bool { return f.VCodec != "" && f.VCodec != "none" && f.H > 0 }
func (f format) audioOnly() bool {
	return (f.VCodec == "" || f.VCodec == "none") && f.ACodec != "" && f.ACodec != "none"
}
func (f format) bytes(dur float64) float64 {
	if f.Size > 0 {
		return f.Size
	}
	if f.Approx > 0 {
		return f.Approx
	}
	return f.TBR * 125 * dur
}

type quality struct {
	Value string             `json:"value"`
	Label string             `json:"label"`
	Size  map[string]float64 `json:"size"`
}

// Standardni nazivi, i za uspravne i za široke klipove.
func step(f format) int {
	side := math.Min(f.W, f.H)
	if f.W == 0 {
		side = f.H
	}
	long := math.Max(f.W, f.H)
	for _, s := range []int{4320, 2160, 1440, 1080, 720, 480, 360} {
		if side >= float64(s)*0.97 || long >= float64(s)*16/9*0.97 {
			return s
		}
	}
	return 0
}

func (e *infoEntry) summary() map[string]any {
	v := e.v
	best := map[string]float64{} // najveći zvuk po ekstenziji
	for _, f := range v.Formats {
		if f.audioOnly() {
			best[f.Ext] = math.Max(best[f.Ext], f.bytes(v.Duration))
			best[""] = math.Max(best[""], f.bytes(v.Duration))
		}
	}
	type pickT struct {
		f  format
		ok bool
	}
	groups := map[int][]format{}
	for _, f := range v.Formats {
		if f.video() {
			if s := step(f); s > 0 {
				groups[s] = append(groups[s], f)
			}
		}
	}
	var steps []int
	for s := range groups {
		steps = append(steps, s)
	}
	sort.Sort(sort.Reverse(sort.IntSlice(steps)))
	qs := []quality{}
	for _, s := range steps {
		fps := 0.0
		var h264, webm, any pickT
		for _, f := range groups[s] {
			fps = math.Max(fps, f.FPS)
			take := func(p *pickT) {
				if !p.ok || f.FPS > p.f.FPS || (f.FPS == p.f.FPS && f.bytes(v.Duration) > p.f.bytes(v.Duration)) {
					*p = pickT{f, true}
				}
			}
			take(&any)
			if strings.HasPrefix(f.VCodec, "avc") {
				take(&h264)
			}
			if f.Ext == "webm" {
				take(&webm)
			}
		}
		if !h264.ok || h264.f.FPS < any.f.FPS {
			h264 = any
		}
		if !webm.ok {
			webm = any
		}
		label := fmt.Sprintf("%dp", s)
		if fps > 40 {
			label += strconv.Itoa(int(math.Round(fps)))
		}
		qs = append(qs, quality{strconv.Itoa(s), label, map[string]float64{
			"mp4": h264.f.bytes(v.Duration) + best["m4a"], "webm": webm.f.bytes(v.Duration) + best["webm"], "mkv": any.f.bytes(v.Duration) + best[""]}})
	}
	return map[string]any{"id": v.ID, "title": v.Title, "channel": v.Channel, "duration": v.Duration, "qualities": qs,
		"audio": map[string]float64{"m4a": best["m4a"], "opus": best["webm"]}}
}

func (a *App) waitTools(ctx context.Context) error {
	for {
		a.mu.Lock()
		t := a.tools
		a.mu.Unlock()
		if t.Ready {
			return nil
		}
		if t.Err != "" {
			return errors.New(t.Err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
}

func (a *App) common() []string {
	return []string{"--ignore-config", "--no-playlist", "--no-warnings", "--no-colors", "--encoding", "utf-8",
		"--js-runtimes", "deno:" + a.deno(), "--ffmpeg-location", a.ffmpegDir(), "--socket-timeout", "20"}
}

// info čita podatke o klipu jednom; pregled i preuzimanje dele isti rezultat.
func (a *App) info(id string) *infoEntry {
	a.mu.Lock()
	defer a.mu.Unlock()
	if e := a.infos[id]; e != nil {
		select {
		case <-e.done:
			if e.err == nil && time.Since(e.at) < 2*time.Hour {
				return e
			}
		default:
			return e
		}
	}
	e := &infoEntry{done: make(chan struct{}), at: time.Now()}
	a.infos[id] = e
	go func() {
		defer close(e.done)
		ctx, c := context.WithTimeout(context.Background(), 45*time.Minute)
		defer c()
		if e.err = a.waitTools(ctx); e.err != nil {
			return
		}
		ctx, c2 := context.WithTimeout(ctx, 90*time.Second)
		defer c2()
		cmd := command(a.ytdlp(), append(a.common(), "-J", "--", watch(id))...)
		var out, errb bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &errb
		if err := runKillable(ctx, cmd); err != nil {
			if ctx.Err() != nil {
				e.err = errors.New("The site isn't responding. Check your internet connection and try again.")
			} else {
				e.raw, e.err = errb.String(), explain(errb.String(), err)
			}
			return
		}
		if err := json.Unmarshal(out.Bytes(), &e.v); err != nil {
			e.err = errors.New("The site sent an unreadable response. Try again.")
			return
		}
		if in(e.v.Live, "is_live", "is_upcoming") {
			e.err = errors.New("This stream is still live or hasn't started. Download it once it ends.")
			return
		}
		e.file = filepath.Join(a.dir, "info", fileKey(id)+".json")
		if err := os.WriteFile(e.file, out.Bytes(), 0o600); err != nil {
			e.err = err
		}
	}()
	return e
}

func runKillable(ctx context.Context, cmd *exec.Cmd) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { killTree(cmd.Process.Pid) })
	defer stop()
	return cmd.Wait()
}

func explain(text string, err error) error {
	// Gledaj samo redove sa greškom, da naslov klipa ne bi ličio na grešku.
	var lines []string
	for _, l := range strings.Split(text, "\n") {
		if strings.HasPrefix(l, "ERROR:") {
			lines = append(lines, l)
		}
	}
	t := strings.ToLower(strings.Join(lines, "\n"))
	if t == "" {
		t = strings.ToLower(text)
	}
	for _, p := range [][2]string{
		{"login required", "This post isn't public, or the site wants a sign-in for it. Only public videos can be downloaded."},
		{"use --cookies", "This post isn't public, or the site wants a sign-in for it. Only public videos can be downloaded."},
		{"logged-in", "This post isn't public, or the site wants a sign-in for it. Only public videos can be downloaded."},
		{"ip address is blocked", "TikTok is blocking this network right now. Try again later or on another network."},
		{"unsupported url", "There's no video Skini can download in that link."},
		{"no video formats", "There's no video in that post. It may be photos only."},
		{"not a bot", "YouTube is asking this network for verification. Wait a while, then try again."},
		{"http error 429", "YouTube is limiting this network right now. Wait a while, then try again."},
		{"http error 403", "The site refused this download. Try again in a few minutes. If it keeps happening, restart Skini so it can update."},
		{"private video", "This video is private, so it can't be downloaded."},
		{"confirm your age", "This video is age-restricted and needs a YouTube sign-in."},
		{"members-only", "This video is for channel members only."},
		{"join this channel", "This video is for channel members only."},
		{"in your country", "This video isn't available in your country."},
		{"drm protected", "This video is protected and can't be downloaded."},
		{"has been removed", "This video has been removed."},
		{"video unavailable", "This video isn't available. Check that it opens in your browser."},
		{"no space left", "There isn't enough disk space."},
		{"not enough space", "There isn't enough disk space."},
		{"permission denied", "Skini can't save to that folder. Choose another one."},
		{"getaddrinfo", "You're offline. Check your connection and try again."},
		{"timed out", "The connection dropped. Try again."},
	} {
		if strings.Contains(t, p[0]) {
			return errors.New(p[1])
		}
	}
	last := ""
	for _, l := range strings.Split(text, "\n") {
		if strings.HasPrefix(l, "ERROR:") {
			last = strings.TrimSpace(strings.TrimPrefix(l, "ERROR:"))
		}
	}
	if last == "" {
		last = err.Error()
	}
	if r := []rune(last); len(r) > 180 {
		last = string(r[:180]) + "…"
	}
	return errors.New("Download failed: " + last)
}

// Job je jedna stavka na listi.
type Job struct {
	ID       int     `json:"id"`
	Video    string  `json:"video"`
	Mode     string  `json:"mode"`
	Title    string  `json:"title"`
	Detail   string  `json:"detail"`
	State    string  `json:"state"` // ceka, cita, skida, obradjuje, gotovo, greska, otkazano
	Progress float64 `json:"progress"`
	Speed    float64 `json:"speed"`
	ETA      float64 `json:"eta"`
	Size     int64   `json:"size"`
	File     string  `json:"file"`
	Folder   string  `json:"folder"`
	Error    string  `json:"error"`
	Phone    bool    `json:"phone"`
	// Finished raste sa svakim završenim, da najnoviji bude prvi na listi.
	Finished int `json:"finished"`
	order    int
	running  bool
	choice   Choice
	plan     Choice // izbor prilagođen najvećoj veličini
	below    int    // ovaj kvalitet je već ispao prevelik
	cancel   context.CancelFunc
}

func (j *Job) active() bool { return in(j.State, "ceka", "cita", "skida", "obradjuje") }

// dropPhoneFile briše privremenu kopiju; fajlove na računaru nikad ne dira.
func (j *Job) dropPhoneFile() {
	if j.Phone && j.File != "" {
		_ = os.Remove(j.File)
	}
}

func (a *App) addJob(id, mode, title string, c Choice, phone bool) {
	a.mu.Lock()
	a.nextID++
	j := &Job{ID: a.nextID, Video: id, Mode: mode, Title: title, choice: c, Phone: phone, Folder: c.Folder, Detail: detail(mode, c, "")}
	a.jobs = append([]*Job{j}, a.jobs...)
	a.mu.Unlock()
	a.start(j)
}

func detail(mode string, c Choice, q string) string {
	if c.End > 0 {
		t := clock(c.Start, ":") + "–" + clock(c.End, ":")
		c.Start, c.End = 0, 0
		return detail(mode, c, q) + ", " + t
	}
	if mode == "audio" {
		if c.Format == "mp3" {
			return "MP3 " + c.Quality + " kbps"
		}
		return strings.ToUpper(c.Format)
	}
	if q == "" {
		if q = c.Quality + "p"; c.Quality == "best" {
			q = "best"
		}
	}
	return strings.ToUpper(c.Format) + " " + q
}

func (a *App) start(j *Job) {
	ctx, cancel := context.WithCancel(context.Background())
	a.mu.Lock()
	j.cancel = cancel
	a.nextOrder++
	j.order, j.Finished, j.below = a.nextOrder, 0, 0
	j.State, j.Error, j.Progress, j.Speed, j.ETA = "ceka", "", 0, 0, 0
	a.mu.Unlock()
	a.changed()
	go func() {
		defer cancel()
		err := a.run(ctx, j)
		a.mu.Lock()
		j.Speed, j.ETA, j.running = 0, 0, false
		a.nextDone++
		j.Finished = a.nextDone
		if ctx.Err() != nil && err != nil {
			j.State = "otkazano"
		} else if err != nil {
			j.State, j.Error = "greska", err.Error()
		} else {
			j.State, j.Progress = "gotovo", 1
		}
		a.mu.Unlock()
		a.changed()
	}()
}

func (a *App) retry(j *Job) error {
	a.mu.Lock()
	ok := !j.active() && j.State != "gotovo"
	if ok {
		j.State = "ceka" // odmah, da dupli klik ne pokrene dva skidanja
	}
	a.mu.Unlock()
	if ok {
		a.start(j)
	}
	return nil
}

func (a *App) remove(j *Job) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if j.active() {
		return errors.New("Cancel the download first.")
	}
	for i, x := range a.jobs {
		if x == j {
			j.dropPhoneFile()
			a.jobs = append(a.jobs[:i:i], a.jobs[i+1:]...)
			break
		}
	}
	a.changed()
	return nil
}

func (a *App) set(j *Job, f func()) { a.mu.Lock(); f(); a.mu.Unlock(); a.changed() }

var badChars = regexp.MustCompile(`[<>:"/\\|?*\x00-\x1f]+`)

var reserved = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com[0-9]|lpt[0-9])(\..*)?$`)

func cleanName(s string) string {
	s = strings.Join(strings.Fields(badChars.ReplaceAllString(s, " ")), " ")
	if r := []rune(s); len(r) > 110 {
		s = string(r[:110])
	}
	if s = strings.Trim(s, " ."); s == "" {
		s = "Video"
	}
	if reserved.MatchString(s) { // Windows ne dozvoljava ova imena
		s += "_"
	}
	return s
}

// args bira najbrži put: gde može, samo prepakuje bez ponovnog kodiranja.
func formatArgs(mode string, c Choice) []string {
	if mode == "audio" {
		switch c.Format {
		case "m4a":
			return []string{"-f", "ba[ext=m4a]/ba/b", "-S", "lang", "-x", "--audio-format", "m4a"}
		case "opus":
			return []string{"-f", "ba[acodec=opus]/ba/b", "-S", "lang", "-x", "--audio-format", "opus"}
		case "mp3":
			return []string{"-f", "ba/b", "-S", "lang", "-x", "--audio-format", "mp3", "--audio-quality", c.Quality + "K"}
		}
		return []string{"-f", "ba/b", "-S", "lang", "-x", "--audio-format", c.Format}
	}
	return nil
}

func (a *App) videoArgs(c Choice, v videoInfo, phone bool) ([]string, string) {
	// Nađi najviši dostupan stepen koji ne prelazi traženi.
	want := 1 << 20
	if c.Quality != "best" {
		want, _ = strconv.Atoi(c.Quality)
	}
	got, res, low, lowRes := 0, 0.0, 1<<20, 0.0
	// WEBM ume da postoji samo u nižim rezolucijama; naziv mora da prati stvarni fajl.
	webm := c.Format == "webm" && slices.ContainsFunc(v.Formats, func(f format) bool { return f.video() && f.Ext == "webm" })
	// iPhone u Photos otvara H.264, pa je telefonu kodek važniji od rezolucije.
	h264 := phone && slices.ContainsFunc(v.Formats, func(f format) bool { return f.video() && strings.HasPrefix(f.VCodec, "avc") })
	for _, f := range v.Formats {
		if !f.video() || (webm && f.Ext != "webm") || (h264 && !strings.HasPrefix(f.VCodec, "avc")) {
			continue
		}
		s, side := step(f), f.H
		if f.W > 0 {
			side = math.Min(f.W, f.H)
		}
		if s <= want && (s > got || (s == got && side > res)) {
			got, res = s, side
		}
		if s < low {
			low, lowRes = s, side
		}
	}
	if res == 0 {
		got, res = low, lowRes
	}
	r := "res:" + strconv.Itoa(int(res))
	label := strconv.Itoa(got) + "p"
	if got == 0 {
		label = strconv.Itoa(int(res)) + "p"
	}
	switch c.Format {
	case "webm":
		return []string{"-f", "bv*[ext=webm]+ba[ext=webm]/bv*+ba/b", "-S", "lang," + r + ",fps", "--merge-output-format", "webm/mkv"}, label
	case "mkv":
		return []string{"-f", "bv*+ba/b", "-S", "lang," + r + ",fps", "--merge-output-format", "mkv", "--remux-video", "mkv"}, label
	}
	if h264 {
		return []string{"-f", "bv*[vcodec^=avc]+ba[ext=m4a]/bv*+ba/b", "-S", "lang," + r + ",fps,acodec:aac", "--merge-output-format", "mp4", "--remux-video", "mp4"}, label
	}
	// MP4: H.264 + AAC kad postoje, jer ih otvara svaki program za montažu.
	return []string{"-f", "bv*+ba/b", "-S", "lang," + r + ",fps,hdr:sdr,vcodec:h264,acodec:aac", "--merge-output-format", "mp4", "--remux-video", "mp4"}, label
}

func (a *App) run(ctx context.Context, j *Job) error {
	if err := a.turn(ctx, j); err != nil {
		return err
	}
	for try := 0; ; try++ {
		text, err := a.attempt(ctx, j)
		if err == errBig && j.below > 0 && ctx.Err() == nil { // nađen niži kvalitet
			try--
			a.set(j, func() { j.Progress, j.Speed, j.ETA = 0, 0, 0 })
			continue
		}
		if err == nil || ctx.Err() != nil || try > 0 || !stale.MatchString(text) {
			return err
		}
		// YouTube je nešto promenio ili su linkovi istekli: osveži alat i probaj još jednom.
		a.refreshTool()
		a.set(j, func() { j.Progress, j.Speed, j.ETA = 0, 0, 0 })
	}
}

var stale = regexp.MustCompile(`(?i)HTTP Error 403|Requested format is not available|Unable to extract|Failed to extract|challenge`)

// attempt vraća i sirov tekst greške, da run odluči da li vredi ponoviti.
func (a *App) attempt(ctx context.Context, j *Job) (string, error) {
	a.set(j, func() { j.State = "cita" })
	e := a.info(j.Video)
	select {
	case <-e.done:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	if e.err != nil {
		return e.raw, e.err
	}
	if err := os.MkdirAll(j.choice.Folder, 0o755); err != nil {
		return "", errors.New("That folder isn't available. Choose another one and download again.")
	}
	below := j.below
	j.below = 0
	c := e.fitChoice(j.Mode, j.choice, below)
	a.set(j, func() { j.plan = c })
	args := formatArgs(j.Mode, c)
	label := ""
	if j.Mode == "video" {
		if !slices.ContainsFunc(e.v.Formats, format.video) {
			return "", errors.New("There's no picture to download in this one. Switch to Audio and download it again.")
		}
		args, label = a.videoArgs(c, e.v, j.Phone)
	}
	cut, end := c.End-c.Start, 0.0
	if cut > 0 {
		if e.v.Duration > 0 && c.Start >= e.v.Duration {
			return "", errors.New("The clip starts after the video ends.")
		}
		if end = c.End; e.v.Duration > 0 && end >= math.Floor(e.v.Duration) {
			end = 0 // do samog kraja, bez gubitka poslednjeg dela sekunde
		}
		if j.Mode == "audio" {
			args = args[:4] // samo izbor zvuka; pretvaranje ide zajedno sa sečenjem
		}
	}
	// Naziv se pravi na kraju, jer kraj isečka može da se pomeri zbog veličine.
	done := func(dir string) (string, error) {
		dir, err := a.keepUnder(ctx, j, e, dir)
		if err != nil {
			return "", err
		}
		p, name := j.plan, cleanName(e.v.Title)
		if label != "" {
			name += " " + label
		}
		if p.End > 0 {
			name += fmt.Sprintf(" from %s to %s", clock(p.Start, "."), clock(p.End, "."))
		}
		a.set(j, func() { j.Detail = detail(j.Mode, p, label) })
		return "", a.finish(j, dir, name)
	}
	// Privremeni fajlovi idu u skrivenu podfasciklu na istom disku, pa je kraj trenutan.
	tmp, err := os.MkdirTemp(j.choice.Folder, ".skini-")
	if err != nil {
		return "", errors.New("Skini can't save to that folder. Choose another one.")
	}
	hide(tmp)
	defer func() {
		for i := 0; i < 20 && os.RemoveAll(tmp) != nil; i++ {
			time.Sleep(200 * time.Millisecond)
		}
	}()
	a.set(j, func() { j.State, j.Title, j.Detail = "skida", e.v.Title, detail(j.Mode, c, label) })

	if cut > 0 && e.v.Duration >= sectionFrom && cut < e.v.Duration/2 {
		part := filepath.Join(tmp, "deo")
		if err := os.Mkdir(part, 0o755); err != nil {
			return "", err
		}
		err := a.section(ctx, j, e.file, args[:4], part, end)
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if err == nil {
			return done(part)
		}
		_ = os.RemoveAll(part)
		a.set(j, func() { j.Progress, j.Speed, j.ETA = 0, 0, 0 })
	}

	full := append(a.common(), args...)
	full = append(full, "--load-info-json", e.file, "--newline", "--progress", "--progress-delta", "0.15", "-N", "8",
		"--no-mtime", "--embed-metadata", "--no-part", "--retries", "10",
		"-P", "home:"+tmp, "-o", "klip.%(ext)s",
		"--progress-template", "download:@D|%(progress.downloaded_bytes)s|%(progress.total_bytes)s|%(progress.total_bytes_estimate)s|%(progress.speed)s|%(progress.eta)s|%(info.format_id)s",
		"--progress-template", "postprocess:@P|%(progress.postprocessor)s")
	cmd := command(a.ytdlp(), full...)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	errb := &errSink{}
	m := &meter{}
	cmd.Stderr = errb
	if err := cmd.Start(); err != nil {
		return "", errors.New("The downloader didn't start. Check that your antivirus isn't blocking it.")
	}
	stop := context.AfterFunc(ctx, func() { killTree(cmd.Process.Pid) })
	defer stop()
	extra := 0.0 // zvuk koji stiže posle slike
	if j.Mode == "video" {
		extra = audioSize(e.v, c.Format)
	}
	a.follow(j, out, m, extra)
	err = cmd.Wait()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		a.mu.Lock()
		delete(a.infos, j.Video) // sledeći pokušaj čita sveže linkove
		a.mu.Unlock()
		return errb.String(), explain(errb.String(), err)
	}
	if cut > 0 {
		src, _ := biggest(tmp)
		if src == "" {
			return "", errors.New("The file wasn't created. Try again.")
		}
		part := filepath.Join(tmp, "deo")
		if err := os.Mkdir(part, 0o755); err != nil {
			return "", err
		}
		if err := a.cutLocal(ctx, j, src, part, end); err != nil {
			return "", err
		}
		return done(part)
	}
	return done(tmp)
}

func (a *App) finish(j *Job, dir, name string) error {
	final, size, err := a.deliver(dir, j.choice.Folder, name)
	if err == nil {
		a.set(j, func() { j.File, j.Size = final, size })
	}
	return err
}

func biggest(dir string) (src string, size int64) {
	files, _ := filepath.Glob(filepath.Join(escapeGlob(dir), "klip.*"))
	for _, f := range files {
		if fi, err := os.Stat(f); err == nil && fi.Size() > size {
			src, size = f, fi.Size()
		}
	}
	return
}

// errSink čuva kraj poruka o greškama i usput čita ffmpeg napredak.
type errSink struct {
	bytes.Buffer
	onTime func(float64)
}

var timeRe = regexp.MustCompile(`time=(\d+):(\d+):(\d+(?:\.\d+)?)`)

func (s *errSink) Write(p []byte) (int, error) {
	if s.onTime != nil {
		if m := timeRe.FindSubmatch(p); m != nil {
			h, _ := strconv.ParseFloat(string(m[1]), 64)
			mi, _ := strconv.ParseFloat(string(m[2]), 64)
			se, _ := strconv.ParseFloat(string(m[3]), 64)
			s.onTime(h*3600 + mi*60 + se)
		}
	}
	if s.Len() > 1<<18 {
		s.Reset()
	}
	return s.Buffer.Write(p)
}

func clock(t float64, sep string) string {
	n := int(math.Round(t))
	if n >= 3600 {
		return fmt.Sprintf("%d%s%02d%s%02d", n/3600, sep, n/60%60, sep, n%60)
	}
	return fmt.Sprintf("%d%s%02d", n/60, sep, n%60)
}

func (a *App) deliver(tmp, folder, name string) (string, int64, error) {
	src, size := biggest(tmp)
	if src == "" {
		return "", 0, errors.New("The file wasn't created. Try again.")
	}
	a.mu.Lock() // dva ista imena ne smeju da se pregaze
	defer a.mu.Unlock()
	for i := 1; ; i++ {
		n := name
		if i > 1 {
			n = fmt.Sprintf("%s (%d)", name, i)
		}
		dst := filepath.Join(folder, n+filepath.Ext(src))
		if exists(dst) {
			continue
		}
		if os.Rename(src, dst) != nil {
			return "", 0, errors.New("The file couldn't be saved to that folder. Choose another one and download again.")
		}
		return dst, size, nil
	}
}

func escapeGlob(s string) string {
	if os.PathSeparator == '\\' {
		return s
	}
	return regexp.MustCompile(`[\[*?\\]`).ReplaceAllString(s, `\$0`)
}

func audioSize(v videoInfo, container string) float64 {
	best, same := 0.0, 0.0
	want := map[string]string{"mp4": "m4a", "webm": "webm"}[container]
	for _, f := range v.Formats {
		if f.audioOnly() {
			best = math.Max(best, f.bytes(v.Duration))
			if f.Ext == want {
				same = math.Max(same, f.bytes(v.Duration))
			}
		}
	}
	if same > 0 {
		return same
	}
	return best
}

// follow spaja oba fajla (sliku i zvuk) u jednu traku, jednu brzinu i jedno preostalo vreme.
func (a *App) follow(j *Job, r io.Reader, m *meter, extra float64) {
	num := func(s string) float64 { f, _ := strconv.ParseFloat(s, 64); return f }
	stage, lastFmt := 0, ""
	before, size := 0.0, 0.0 // ranije završeni fajlovi i tekući
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		p := strings.Split(strings.TrimSpace(sc.Text()), "|")
		switch {
		case p[0] == "@D" && len(p) >= 7:
			got, total := num(p[1]), num(p[2])
			if total == 0 {
				total = num(p[3])
			}
			if p[6] != lastFmt {
				lastFmt = p[6]
				stage++
				before += size
			}
			size = math.Max(total, got)
			all := before + size
			if stage == 1 {
				all += extra
			}
			now := time.Now()
			a.set(j, func() {
				j.State = "skida"
				if total == 0 {
					return
				}
				m.total = all
				j.Progress = math.Max(j.Progress, 0.97*math.Min(1, (before+got)/all))
				if m.add(now, before+got) && m.ready() {
					j.Speed, j.ETA = m.rate, m.eta
				}
			})
		case p[0] == "@P":
			a.set(j, func() { j.State, j.Speed, j.ETA = "obradjuje", 0, 0; j.Progress = math.Max(j.Progress, 0.97) })
		}
	}
}
