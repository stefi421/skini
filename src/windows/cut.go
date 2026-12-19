package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// Isečci. ffmpeg nikad ne ide sam na YouTube: jednu dugu vezu YouTube uspori ili odbije,
// pa skidanje izgleda kao da nikad nije krenulo. Kratki klipovi se skinu celi (isti put kao i obično)
// i iseku ovde. Iz dugih se čita samo traženi deo, kroz sectionServer, u komadima kakve YouTube prihvata.

const (
	sectionFrom  = 20 * 60 // od ove dužine (u sekundama) vredi čitati samo deo
	sectionChunk = 8 << 20
	sectionStall = 15 * time.Second
)

// cutArgs pravi ffmpeg komandu koja iz jednog ili dva ulaza (slika, zvuk) vadi isečak.
func cutArgs(inputs []string, mode string, c Choice, end float64, copyAudio bool, out string) []string {
	args := []string{"-hide_banner", "-nostdin", "-loglevel", "error", "-stats", "-y"}
	for _, in := range inputs {
		args = append(args, "-ss", fmt.Sprintf("%.2f", c.Start))
		if end > 0 {
			args = append(args, "-to", fmt.Sprintf("%.2f", end))
		}
		args = append(args, "-i", in)
	}
	if mode == "video" {
		args = append(args, "-map", "0:v:0", "-map", fmt.Sprintf("%d:a:0?", len(inputs)-1), "-c", "copy")
	} else {
		args = append(args, "-map", "0:a:0", "-vn")
		switch {
		case c.Format == "mp3":
			args = append(args, "-c:a", "libmp3lame", "-b:a", c.Quality+"k")
		case c.Format == "m4a" && !copyAudio:
			args = append(args, "-c:a", "aac", "-b:a", "192k")
		case c.Format == "opus" && !copyAudio:
			args = append(args, "-c:a", "libopus", "-b:a", "160k")
		case copyAudio && in(c.Format, "m4a", "opus"):
			args = append(args, "-c:a", "copy", "-copypriorss", "0")
		}
	}
	if in(c.Format, "mp4", "m4a") {
		args = append(args, "-movflags", "+faststart")
	}
	return append(args, out)
}

func (a *App) ffmpeg(ctx context.Context, args []string, onTime func(float64)) error {
	cmd := command(filepath.Join(a.ffmpegDir(), exe("ffmpeg")), args...)
	errb := &errSink{onTime: onTime}
	cmd.Stderr = errb
	if err := runKillable(ctx, cmd); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		t := strings.TrimSpace(errb.String())
		if strings.Contains(strings.ToLower(t), "no space left") {
			return errors.New("There isn't enough disk space.")
		}
		if i := strings.LastIndexAny(t, "\r\n"); i >= 0 {
			t = t[i+1:]
		}
		return errors.New("The clip couldn't be cut: " + t)
	}
	return nil
}

// cutLocal seče već skinut fajl.
func (a *App) cutLocal(ctx context.Context, j *Job, src, dir string, end float64) error {
	a.set(j, func() { j.State, j.Speed, j.ETA = "obradjuje", 0, 0; j.Progress = math.Max(j.Progress, 0.97) })
	ext := strings.ToLower(filepath.Ext(src))
	same := (j.choice.Format == "m4a" && ext == ".m4a") || (j.choice.Format == "opus" && in(ext, ".webm", ".opus"))
	out := "." + j.choice.Format
	if j.Mode == "video" {
		out = ext // webm ume da završi kao mkv
	}
	return a.ffmpeg(ctx, cutArgs([]string{src}, j.Mode, j.choice, end, same, filepath.Join(dir, "klip"+out)), nil)
}

type source struct {
	URL      string            `json:"url"`
	Protocol string            `json:"protocol"`
	ACodec   string            `json:"acodec"`
	Headers  map[string]string `json:"http_headers"`
}

// section skida samo traženi deo. Na svaku grešku pozivalac skida ceo klip.
func (a *App) section(ctx context.Context, j *Job, infoFile string, pick []string, dir string, end float64) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	cmd := command(a.ytdlp(), append(append(a.common(), pick...), "--load-info-json", infoFile, "-j")...)
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := runKillable(ctx, cmd); err != nil {
		return err
	}
	var v struct {
		source
		Parts []source `json:"requested_formats"`
	}
	if err := json.Unmarshal(out.Bytes(), &v); err != nil {
		return err
	}
	if len(v.Parts) == 0 {
		v.Parts = []source{v.source}
	}
	var got atomic.Int64
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	mux, inputs, key := http.NewServeMux(), []string{}, newToken()
	for i, p := range v.Parts {
		if !in(p.Protocol, "https", "http") {
			return errors.New("not a plain file")
		}
		path := fmt.Sprintf("/%s/%d", key, i)
		mux.Handle(path, &ranged{src: p, got: &got})
		inputs = append(inputs, "http://"+ln.Addr().String()+path)
	}
	srv := &http.Server{Handler: mux, BaseContext: func(net.Listener) context.Context { return ctx }}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	codec := v.Parts[len(v.Parts)-1].ACodec
	same := (j.choice.Format == "m4a" && strings.HasPrefix(codec, "mp4a")) || (j.choice.Format == "opus" && codec == "opus")
	length := j.choice.End - j.choice.Start
	m := &meter{total: length}
	var at atomic.Uint64
	done := make(chan struct{})
	defer close(done)
	go func() { // brzina, preostalo vreme i prekid ako ništa ne stiže
		last, moved, speed := int64(0), time.Now(), 0.0
		for {
			select {
			case <-done:
				return
			case <-time.After(time.Second):
			}
			n := got.Load()
			if n != last {
				moved = time.Now()
			} else if time.Since(moved) > sectionStall {
				cancel(errors.New("stalled"))
				return
			}
			speed += (float64(n-last) - speed) / 3
			last = n
			t := math.Float64frombits(at.Load())
			a.set(j, func() {
				j.Progress, j.Speed = math.Max(j.Progress, math.Min(0.96, t/length)), speed
				if m.add(time.Now(), t) && m.ready() {
					j.ETA = m.eta
				}
			})
		}
	}()
	return a.ffmpeg(ctx, cutArgs(inputs, j.Mode, j.choice, end, same, filepath.Join(dir, "klip."+j.choice.Format)), func(t float64) { at.Store(math.Float64bits(t)) })
}

// ranged čita udaljeni fajl u komadima i predaje ga ffmpeg-u kao običan fajl sa premotavanjem.
type ranged struct {
	src source
	got *atomic.Int64
}

func (r *ranged) fetch(ctx context.Context, from int64) (*http.Response, int64, error) {
	var last error
	for try := 0; try < 4; try++ {
		if try > 0 {
			select {
			case <-ctx.Done():
				return nil, 0, ctx.Err()
			case <-time.After(time.Duration(try) * 400 * time.Millisecond):
			}
		}
		q, err := http.NewRequestWithContext(ctx, "GET", r.src.URL, nil)
		if err != nil {
			return nil, 0, err
		}
		for k, v := range r.src.Headers {
			if !strings.EqualFold(k, "Accept-Encoding") {
				q.Header.Set(k, v)
			}
		}
		q.Header.Set("Accept-Encoding", "identity")
		q.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", from, from+sectionChunk-1))
		res, err := http.DefaultClient.Do(q)
		if err != nil {
			last = err
			continue
		}
		_, t, _ := strings.Cut(res.Header.Get("Content-Range"), "/")
		size, _ := strconv.ParseInt(t, 10, 64)
		if res.StatusCode == http.StatusPartialContent && size > 0 {
			return res, size, nil
		}
		res.Body.Close()
		last = errors.New(res.Status)
	}
	return nil, 0, last
}

func (r *ranged) ServeHTTP(w http.ResponseWriter, q *http.Request) {
	s, e, _ := strings.Cut(strings.TrimPrefix(q.Header.Get("Range"), "bytes="), "-")
	from, _ := strconv.ParseInt(s, 10, 64)
	res, size, err := r.fetch(q.Context(), from)
	if err != nil {
		http.Error(w, "upstream", http.StatusBadGateway)
		return
	}
	to := size - 1
	if x, err := strconv.ParseInt(e, 10, 64); err == nil && x < to {
		to = x
	}
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Accept-Ranges", "bytes")
	h.Set("Content-Length", strconv.FormatInt(to-from+1, 10))
	h.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, to, size))
	w.WriteHeader(http.StatusPartialContent)
	for bad := 0; ; {
		n, err := io.Copy(w, io.TeeReader(io.LimitReader(res.Body, to-from+1), tally{r.got}))
		res.Body.Close()
		from += n
		if from > to || q.Context().Err() != nil {
			return
		}
		if bad++; n > 0 && err == nil {
			bad = 0
		}
		if bad > 4 {
			return
		}
		if res, _, err = r.fetch(q.Context(), from); err != nil {
			return
		}
	}
}

type tally struct{ n *atomic.Int64 }

func (c tally) Write(p []byte) (int, error) { c.n.Add(int64(len(p))); return len(p), nil }
