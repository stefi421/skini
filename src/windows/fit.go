package main

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
)

// Najveća veličina po klipu. Na osnovu veličina koje YouTube javlja unapred se bira kvalitet
// ili dužina, a gotov fajl se na kraju još jednom izmeri.

var errBig = errors.New("The file came out larger than your limit.")

func validFit(limit int, fit string) bool {
	return limit == 0 && in(fit, "", "quality", "length") || limit >= 5 && limit <= 100000 && in(fit, "quality", "length")
}

// fitChoice menja izbor tako da klip stane u granicu. below > 0: taj kvalitet je već ispao prevelik.
func (e *infoEntry) fitChoice(mode string, c Choice, below int) Choice {
	dur := e.v.Duration
	if c.Limit == 0 || dur <= 0 || c.Start >= dur {
		return c
	}
	to := dur
	if c.End > 0 {
		to = math.Min(c.End, dur)
	}
	length, room := to-c.Start, float64(c.Limit)*1e6*0.97
	s := e.summary()
	size := 0.0 // ceo klip u izabranom kvalitetu
	if mode == "audio" {
		sizes := s["audio"].(map[string]float64)
		switch c.Format {
		case "wav":
			size = 192000 * dur
		case "flac":
			size = 130000 * dur
		case "mp3":
			for _, q := range []string{"320", "256", "192", "128"} {
				k, _ := strconv.ParseFloat(q, 64)
				want, _ := strconv.ParseFloat(c.Quality, 64)
				if k > want {
					continue
				}
				size, c.Quality = k*125*dur, q
				if c.Fit == "length" || size*length/dur <= room {
					break
				}
			}
		default:
			size = sizes[c.Format]
		}
	} else {
		want := 1 << 20
		if c.Quality != "best" {
			want, _ = strconv.Atoi(c.Quality)
		}
		for _, q := range s["qualities"].([]quality) { // od najvišeg ka najnižem
			n, _ := strconv.Atoi(q.Value)
			if size > 0 && (n > want || (below > 0 && n >= below)) {
				continue
			}
			size = q.Size[c.Format]
			if n > want || (below > 0 && n >= below) {
				continue // pamti se samo ako nižeg uopšte nema
			}
			if c.Fit == "quality" {
				c.Quality = q.Value
			}
			if c.Fit == "length" || size == 0 || size*length/dur <= room {
				break
			}
		}
	}
	if part := size * length / dur; part > room {
		c.End = c.Start + math.Max(1, math.Floor(length*room/part))
	}
	return c
}

// lower kaže da li postoji kvalitet niži od ovog.
func (e *infoEntry) lower(q string) int {
	have, _ := strconv.Atoi(q)
	for _, x := range e.summary()["qualities"].([]quality) {
		if n, _ := strconv.Atoi(x.Value); n < have {
			return have
		}
	}
	return 0
}

// keepUnder meri gotov fajl. Ako je procena omanula, traži niži kvalitet ili skraćuje kraj.
func (a *App) keepUnder(ctx context.Context, j *Job, e *infoEntry, dir string) (string, error) {
	c := j.plan
	for n := 0; c.Limit > 0; n++ {
		src, size := biggest(dir)
		max := float64(c.Limit) * 1e6
		if src == "" || float64(size) <= max {
			break
		}
		if j.Mode == "video" && c.Fit == "quality" {
			if b := e.lower(c.Quality); b > 0 {
				j.below = b
				return dir, errBig
			}
		}
		length := e.v.Duration - c.Start
		if c.End > 0 {
			length = math.Min(c.End, e.v.Duration) - c.Start
		}
		if n > 6 || length <= 1 {
			return dir, errBig
		}
		length = math.Max(1, math.Floor(length*max/float64(size)*0.96))
		next := filepath.Join(dir, "manji")
		if err := os.Mkdir(next, 0o755); err != nil {
			return dir, err
		}
		args := []string{"-hide_banner", "-nostdin", "-loglevel", "error", "-y", "-i", src, "-t", fmt.Sprintf("%.0f", length), "-map", "0", "-c", "copy"}
		if filepath.Ext(src) == ".flac" {
			args = args[:len(args)-2]
		}
		if err := a.ffmpeg(ctx, append(args, filepath.Join(next, "klip"+filepath.Ext(src))), nil); err != nil {
			return dir, err
		}
		dir, c.End = next, c.Start+length
	}
	a.set(j, func() { j.plan = c })
	return dir, nil
}
