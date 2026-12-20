package main

import (
	"math"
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
	for in, want := range map[string]string{"CON": "CON_", "nul.": "nul_", "com1.txt": "com1.txt_", "...": "Video", "a/b\\c:d": "a b c d", "🎮 Šta? 100%": "🎮 Šta 100%"} {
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
	for in, want := range map[string]string{"ERROR: unable to download video data: HTTP Error 403: Forbidden": "The site refused", "ERROR: [Instagram] C1: Requested content is not available, rate-limit reached or login required": "This post isn't public", "ERROR: [youtube] x: Video unavailable": "This video isn't available", "ERROR: [youtube] a: Requested format is not available": "Download failed"} {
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

func TestFitChoice(t *testing.T) {
	f := func(h, mb float64) format {
		return format{VCodec: "avc1", Ext: "mp4", W: h * 16 / 9, H: h, FPS: 30, Size: mb * 1e6}
	}
	e := &infoEntry{v: videoInfo{Duration: 1000, Formats: []format{f(1080, 1800), f(720, 800), f(480, 300), f(360, 100),
		{VCodec: "none", ACodec: "mp4a.40.2", Ext: "m4a", Size: 16e6}}}}
	base := Choice{Quality: "1080", Format: "mp4", Limit: 400, Fit: "quality"}
	for _, c := range []struct {
		name  string
		edit  func(*Choice)
		mode  string
		below int
		q     string
		end   float64
	}{
		{"niži kvalitet", func(c *Choice) {}, "video", 0, "480", 0},
		{"i taj je bio prevelik", func(c *Choice) {}, "video", 480, "360", 0},
		{"isečak stane u 1080p", func(c *Choice) { c.Start, c.End = 100, 200 }, "video", 0, "1080", 200},
		{"skrati", func(c *Choice) { c.Fit = "length" }, "video", 0, "1080", 213},
		{"skrati od početka isečka", func(c *Choice) { c.Fit, c.Start, c.End = "length", 100, 900 }, "video", 0, "1080", 313},
		{"ni najniži ne staje", func(c *Choice) { c.Limit = 50 }, "video", 0, "360", 418},
		{"best", func(c *Choice) { c.Quality = "best" }, "video", 0, "480", 0},
		{"bez granice", func(c *Choice) { c.Limit = 0 }, "video", 0, "1080", 0},
		{"mp3", func(c *Choice) { c.Format, c.Quality, c.Limit = "mp3", "320", 30 }, "audio", 0, "192", 0},
		{"wav", func(c *Choice) { c.Format, c.Quality, c.Limit = "wav", "320", 96 }, "audio", 0, "320", 485},
	} {
		x := base
		c.edit(&x)
		if g := e.fitChoice(c.mode, x, c.below); g.Quality != c.q || math.Abs(g.End-c.end) > 1 {
			t.Errorf("%s: %s do %.0f, očekivano %s do %.0f", c.name, g.Quality, g.End, c.q, c.end)
		}
	}
}

func TestOtherSites(t *testing.T) {
	for in, want := range map[string]string{
		"https://www.tiktok.com/@renvo/video/7312345678901234567?is_from_webapp=1&sender_device=pc": "https://www.tiktok.com/@renvo/video/7312345678901234567",
		"tiktok.com/@renvo/video/7312345678901234567/":                                              "https://www.tiktok.com/@renvo/video/7312345678901234567",
		"https://vm.tiktok.com/ZMabcdEF/":                                                           "https://vm.tiktok.com/ZMabcdEF",
		"https://www.instagram.com/reel/C1a2B3c4D5e/?igsh=MWx2eXo=":                                 "https://www.instagram.com/reel/C1a2B3c4D5e",
		"https://instagram.com/renvo/reel/C1a2B3c4D5e/":                                             "https://www.instagram.com/reel/C1a2B3c4D5e",
		"https://www.instagram.com/p/C1a2B3c4D5e/":                                                  "https://www.instagram.com/p/C1a2B3c4D5e",
		"https://m.facebook.com/watch/?v=123456789&mibextid=abc":                                    "https://www.facebook.com/watch?v=123456789",
		"https://www.facebook.com/renvo/videos/987654321/":                                          "https://www.facebook.com/renvo/videos/987654321",
		"https://www.facebook.com/share/v/1AbCdEf/":                                                 "https://www.facebook.com/share/v/1AbCdEf",
		"https://fb.watch/abcDEF123/":                                                               "https://fb.watch/abcDEF123",
		"https://youtu.be/dQw4w9WgXcQ":                                                              "dQw4w9WgXcQ",
	} {
		if got, err := videoID(in); err != nil || got != want {
			t.Errorf("%s: %q %v", in, got, err)
		}
	}
	for _, bad := range []string{"https://www.tiktok.com/@renvo", "https://www.instagram.com/renvo/", "https://www.facebook.com/watch/", "https://www.facebook.com/", "https://tiktok.com.evil.io/@a/video/1", "javascript:alert(1)//tiktok.com/@a/video/1", "file:///C:/x", "https://vm.tiktok.com/"} {
		if got, err := videoID(bad); err == nil {
			t.Errorf("prošao %s: %s", bad, got)
		}
	}
}
