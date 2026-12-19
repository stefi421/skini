package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"
)

const maxAtOnce = 5

func (a *App) atOnce() int { return max(1, min(maxAtOnce, a.settings.AtOnce)) }

// turn čeka red: ko je prvi dodat prvi i kreće. Sledećima u redu unapred čita klip.
func (a *App) turn(ctx context.Context, j *Job) error {
	read := false
	for {
		a.mu.Lock()
		running, ahead := 0, 0
		for _, x := range a.jobs {
			if x.running {
				running++
			} else if x != j && x.State == "ceka" && x.order < j.order {
				ahead++
			}
		}
		free := a.atOnce() - running
		ok := ahead < free
		if ok {
			j.running = true
		}
		a.mu.Unlock()
		if ok {
			return nil
		}
		if !read && ahead < 2 {
			read = true
			a.info(j.Video)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

var listRe = regexp.MustCompile(`^[A-Za-z0-9_-]{10,80}$`)

type listItem struct {
	ID       string  `json:"id"`
	Title    string  `json:"title"`
	Channel  string  `json:"channel"`
	Duration float64 `json:"duration"`
}

// playlist vraća klipove iz plejliste, bez privatnih i obrisanih.
func (a *App) playlist(ctx context.Context, id string) (map[string]any, error) {
	if !listRe.MatchString(id) {
		return nil, errors.New("That playlist link isn't complete. Copy it again from YouTube.")
	}
	if err := a.waitTools(ctx); err != nil {
		return nil, err
	}
	ctx, c := context.WithTimeout(ctx, 90*time.Second)
	defer c()
	cmd := command(a.ytdlp(), append(a.common(), "--flat-playlist", "--playlist-end", "200", "-J", "--", "https://www.youtube.com/playlist?list="+id)...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := runKillable(ctx, cmd); err != nil {
		if ctx.Err() != nil {
			return nil, errors.New("YouTube isn't responding. Check your internet connection and try again.")
		}
		return nil, errors.New("This playlist didn't open. It may be private, or a mix that YouTube makes just for you.")
	}
	var p struct {
		Title   string     `json:"title"`
		Entries []listItem `json:"entries"`
	}
	if err := json.Unmarshal(out.Bytes(), &p); err != nil {
		return nil, errors.New("YouTube sent an unreadable response. Try again.")
	}
	items := []listItem{}
	for _, e := range p.Entries {
		if idRe.MatchString(e.ID) && !strings.HasPrefix(e.Title, "[Private") && !strings.HasPrefix(e.Title, "[Deleted") {
			items = append(items, e)
		}
	}
	if len(items) == 0 {
		return nil, errors.New("There's nothing to download in this playlist.")
	}
	return map[string]any{"title": p.Title, "items": items}, nil
}
