package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Pored YouTube-a: TikTok, Instagram i Facebook. Za njih je ključ klipa sam sređen link,
// bez dodataka za praćenje, pa isti klip nalepljen dvaput ostaje jedan.

var errNoVideo = errors.New("There's no video in that link. Open the video and copy its link.")

func otherSite(u *url.URL, h string) (string, error) {
	for _, p := range []string{"m.", "web.", "mobile.", "mbasic."} {
		h = strings.TrimPrefix(h, p)
	}
	seg := strings.Split(strings.Trim(u.Path, "/"), "/")
	path, query := strings.TrimRight(u.EscapedPath(), "/"), ""
	switch h {
	case "tiktok.com":
		h = "www.tiktok.com"
		if !strings.Contains(u.Path, "/video/") && !strings.Contains(u.Path, "/photo/") && seg[0] != "t" {
			return "", errNoVideo
		}
	case "vm.tiktok.com", "vt.tiktok.com":
		if path == "" {
			return "", errNoVideo
		}
	case "instagram.com":
		h = "www.instagram.com"
		ok := len(seg) >= 2 && in(seg[0], "p", "reel", "reels", "tv", "share")
		if !ok && len(seg) >= 3 && in(seg[1], "p", "reel", "tv") { // instagram.com/ime/reel/…
			ok, path = true, "/"+strings.Join(seg[1:3], "/")
		}
		if !ok {
			return "", errNoVideo
		}
	case "facebook.com", "fb.com", "fb.watch":
		if h != "fb.watch" {
			h = "www.facebook.com"
		}
		keep := url.Values{}
		for _, k := range []string{"v", "story_fbid", "id"} {
			if v := u.Query().Get(k); v != "" {
				keep.Set(k, v)
			}
		}
		if query = keep.Encode(); query != "" {
			query = "?" + query
		}
		if path == "" || (path == "/watch" && query == "") {
			return "", errNoVideo
		}
	default:
		return "", errBadLink
	}
	key := "https://" + h + path + query
	if len(key) > 400 {
		return "", errBadLink
	}
	return key, nil
}

func isYT(id string) bool { return idRe.MatchString(id) }

// fileKey je ime za keš na disku, jer link ne može biti ime fajla.
func fileKey(id string) string {
	if isYT(id) {
		return id
	}
	s := sha256.Sum256([]byte(id))
	return hex.EncodeToString(s[:12])
}

// thumb šalje sličicu klipa. Instagram i Facebook ne daju da se njihove slike prikazuju na drugim stranicama,
// pa ih Skini preuzme sam. Adresa slike dolazi isključivo iz podataka o klipu.
func (a *App) thumb(w http.ResponseWriter, r *http.Request) {
	id, err := videoID(r.URL.Query().Get("id"))
	if err != nil || isYT(id) {
		http.NotFound(w, r)
		return
	}
	e := a.info(id)
	select {
	case <-e.done:
	case <-r.Context().Done():
		return
	}
	src, err := url.Parse(e.v.Thumbnail)
	if e.err != nil || err != nil || src.Scheme != "https" {
		http.NotFound(w, r)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	q, _ := http.NewRequestWithContext(ctx, "GET", src.String(), nil)
	q.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0 Safari/537.36")
	res, err := http.DefaultClient.Do(q)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer res.Body.Close()
	kind := res.Header.Get("Content-Type")
	if res.StatusCode != 200 || !strings.HasPrefix(kind, "image/") || strings.Contains(kind, "svg") {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", kind)
	w.Header().Set("Cache-Control", "private, max-age=3600")
	_, _ = io.Copy(w, io.LimitReader(res.Body, 4<<20))
}
