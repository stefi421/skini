package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLinks(t *testing.T) {
	ok := []string{"https://www.youtube.com/watch?v=dQw4w9WgXcQ", "youtu.be/dQw4w9WgXcQ?si=abc&t=10", "https://m.youtube.com/watch?app=desktop&v=dQw4w9WgXcQ&list=PL1", "https://youtube.com/shorts/dQw4w9WgXcQ?feature=share", "https://music.youtube.com/watch?v=dQw4w9WgXcQ", "https://www.youtube.com/live/dQw4w9WgXcQ", "HTTPS://WWW.YOUTUBE.COM/watch?v=dQw4w9WgXcQ#t=1", "https://www.youtube.com/embed/dQw4w9WgXcQ/"}
	for _, u := range ok {
		if id, e := videoID(u); e != nil || id != "dQw4w9WgXcQ" {
			t.Error(u, id, e)
		}
	}
	for _, u := range []string{"", "bla", "https://youtube.com.evil.com/watch?v=dQw4w9WgXcQ", "https://www.youtube.com/@renvo", "https://www.youtube.com/watch?v=kratko", "https://youtu.be/--exec=calc", "file:///etc/passwd", "https://youtu.be/"} {
		if id, e := videoID(u); e == nil {
			t.Error("prosao", u, id)
		}
	}
}
func TestNames(t *testing.T) {
	for in, want := range map[string]string{"CON": "CON_", "nul.": "nul_", "com1.txt": "com1.txt_", "...": "YouTube video", "a/b\\c:d": "a b c d", "🎮 Šta? 100%": "🎮 Šta 100%"} {
		if g := cleanName(in); g != want {
			t.Errorf("%q -> %q, ocekivano %q", in, g, want)
		}
	}
}
func TestQuality(t *testing.T) {
	a := &App{}
	f := func(w, h float64) format { return format{VCodec: "avc1", W: w, H: h} }
	for _, c := range []struct {
		fs            []format
		q, res, label string
	}{
		{[]format{f(1080, 1920), f(720, 1280)}, "1080", "res:1080", "1080p"},
		{[]format{f(1920, 804), f(1280, 536)}, "1080", "res:804", "1080p"},
		{[]format{f(1280, 720), f(640, 360)}, "2160", "res:720", "720p"},
		{[]format{f(426, 240), f(256, 144)}, "best", "res:240", "240p"},
		{[]format{f(3840, 2160), f(1920, 1080)}, "360", "res:1080", "1080p"},
		{[]format{f(1440, 1080), f(960, 720)}, "720", "res:720", "720p"},
	} {
		args, l := a.videoArgs(Choice{Quality: c.q, Format: "mkv"}, videoInfo{Formats: c.fs}, false)
		if l != c.label || args[3] != "lang,"+c.res+",fps" {
			t.Error(c, args, l)
		}
	}
}
func TestExplain(t *testing.T) {
	for in, want := range map[string]string{"ERROR: unable to download video data: HTTP Error 403: Forbidden": "YouTube refused", "ERROR: [youtube] x: Video unavailable": "This video isn't available", "ERROR: [youtube] a: Requested format is not available": "Download failed"} {
		if g := explain(in, os.ErrInvalid).Error(); len(g) < len(want) || g[:len(want)] != want {
			t.Error(in, g)
		}
	}
}
func TestDeliver(t *testing.T) {
	d := t.TempDir()
	tmp := filepath.Join(d, ".skini-[1]")
	os.Mkdir(tmp, 0o700)
	a := &App{}
	for i, w := range []string{"x 1080p.mp4", "x 1080p (2).mp4"} {
		os.WriteFile(filepath.Join(tmp, "klip.mp4"), []byte("a"), 0o600)
		p, _, e := a.deliver(tmp, d, "x 1080p")
		if e != nil || filepath.Base(p) != w {
			t.Error(i, p, e)
		}
	}
}

func TestWebm(t *testing.T) {
	a := &App{}
	fs := []format{{VCodec: "avc1", Ext: "mp4", W: 1920, H: 1080}, {VCodec: "vp9", Ext: "webm", W: 1280, H: 720}}
	if _, l := a.videoArgs(Choice{Quality: "1080", Format: "webm"}, videoInfo{Formats: fs}, false); l != "720p" {
		t.Error(l)
	}
	if _, l := a.videoArgs(Choice{Quality: "1080", Format: "webm"}, videoInfo{Formats: fs[:1]}, false); l != "1080p" {
		t.Error(l)
	}
}

// Kao pravi YouTube: podaci stižu na mahove, pa se proverava da vreme ne skače.
func TestMeterIsCalm(t *testing.T) {
	m := &meter{total: 300e6}
	now, done := time.Unix(0, 0), 0.0
	prev := -1.0
	for i := 0; done < 300e6 && i < 10000; i++ {
		now = now.Add(150 * time.Millisecond)
		if i%20 < 12 {
			done += 2.5e6 // ~10 MB/s u proseku, uz pauze
		}
		if m.add(now, done) && m.ready() {
			if prev >= 0 && (m.eta > prev+2 || m.eta < prev-4) {
				t.Fatalf("skok sa %.1f na %.1f s", prev, m.eta)
			}
			prev = m.eta
		}
	}
	if prev > 2 {
		t.Errorf("na kraju pise jos %.1f s", prev)
	}
}
