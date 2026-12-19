package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// phoneLink je pristup sa telefona preko kućne mreže. Isključen je dok ga korisnik ne uključi.
type phoneLink struct {
	On   bool   `json:"on"`
	Key  string `json:"key"`
	Port int    `json:"port"`
	srv  *http.Server
}

func newToken() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (a *App) phoneDir() string  { return filepath.Join(a.dir, "telefon") }
func (a *App) phoneFile() string { return filepath.Join(a.dir, "telefon.json") }

func (a *App) loadPhone() {
	_ = os.RemoveAll(a.phoneDir()) // fajlovi za telefon su privremeni
	if b, err := os.ReadFile(a.phoneFile()); err == nil {
		_ = json.Unmarshal(b, &a.phone)
	}
	if a.phone.On && len(a.phone.Key) == 48 {
		_ = a.setPhone(true)
	}
}

// setPhone uključuje ili gasi pristup. Gašenje poništava stari kod.
func (a *App) setPhone(on bool) error {
	a.phoneMu.Lock()
	defer a.phoneMu.Unlock()
	if !on {
		if a.phone.srv != nil {
			_ = a.phone.srv.Close()
		}
		a.phone = phoneLink{Port: a.phone.Port}
	} else if a.phone.srv == nil {
		if len(a.phone.Key) != 48 {
			a.phone.Key = newToken()
		}
		// Isti port svaki put, da sačuvan link na telefonu nastavi da radi.
		var ln net.Listener
		var err error
		ports := []int{8765, 8766, 8777, 0}
		if a.phone.Port > 0 {
			ports = append([]int{a.phone.Port}, ports...)
		}
		for _, p := range ports {
			if ln, err = net.Listen("tcp4", fmt.Sprintf("0.0.0.0:%d", p)); err == nil {
				break
			}
		}
		if err != nil {
			return errors.New("Couldn't open a connection for your phone. Restart Skini and try again.")
		}
		a.phone.Port, a.phone.On = ln.Addr().(*net.TCPAddr).Port, true
		srv := &http.Server{Handler: a.routes(0, a.phone.Key), ReadHeaderTimeout: 10 * time.Second}
		a.phone.srv = srv
		go func() { _ = srv.Serve(ln) }()
	}
	b, _ := json.Marshal(a.phone)
	return os.WriteFile(a.phoneFile(), b, 0o600)
}

func (a *App) phoneState() map[string]any {
	a.phoneMu.Lock()
	defer a.phoneMu.Unlock()
	out := map[string]any{"on": a.phone.srv != nil}
	if a.phone.srv != nil {
		if ip := lanIP(); ip != "" {
			out["url"] = fmt.Sprintf("http://%s:%d/?t=%s", ip, a.phone.Port, a.phone.Key)
		}
	}
	return out
}

func (a *App) stopPhone() {
	a.phoneMu.Lock()
	defer a.phoneMu.Unlock()
	if a.phone.srv != nil {
		ctx, c := context.WithTimeout(context.Background(), time.Second)
		defer c()
		_ = a.phone.srv.Shutdown(ctx)
	}
	_ = os.RemoveAll(a.phoneDir())
}

// lanIP vraća adresu računara u kućnoj mreži, bez virtuelnih i VPN adaptera.
func lanIP() string {
	ok := func(ip net.IP) bool { ip = ip.To4(); return ip != nil && ip.IsPrivate() }
	found := []string{}
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		n := strings.ToLower(i.Name)
		if i.Flags&net.FlagUp == 0 || i.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 {
			continue
		}
		skip := false
		for _, v := range []string{"vethernet", "virtualbox", "vmware", "wsl", "docker", "tailscale", "zerotier", "hamachi", "vpn", "tap-", "wintun", "wireguard"} {
			skip = skip || strings.Contains(n, v)
		}
		if skip {
			continue
		}
		addrs, _ := i.Addrs()
		for _, x := range addrs {
			if p, is := x.(*net.IPNet); is && ok(p.IP) {
				found = append(found, p.IP.String())
			}
		}
	}
	// Ako ih ima više, uzmi onu kojom računar ide na internet.
	if c, err := net.Dial("udp4", "8.8.8.8:53"); err == nil {
		ip := c.LocalAddr().(*net.UDPAddr).IP
		c.Close()
		if in(ip.String(), found...) || (len(found) == 0 && ok(ip)) {
			return ip.String()
		}
	}
	if len(found) > 0 {
		return found[0]
	}
	return ""
}

// localOnly pušta samo uređaje iz iste mreže.
func localOnly(remote string) bool {
	h, _, err := net.SplitHostPort(remote)
	ip := net.ParseIP(h)
	return err == nil && ip != nil && (ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast())
}

func validPhoneChoice(mode string, c Choice) bool {
	if mode == "audio" {
		return in(c.Format, "mp3", "m4a", "wav")
	}
	return c.Format == "mp4" && in(c.Quality, "1080", "720", "480", "360")
}

func (a *App) sendFile(w http.ResponseWriter, r *http.Request, j *Job) {
	a.mu.Lock()
	p, done := j.File, j.State == "gotovo"
	a.mu.Unlock()
	f, err := os.Open(p)
	if !done || err != nil {
		http.Error(w, "This file is no longer on your PC. Download it again.", 404)
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		http.Error(w, "This file can't be read.", 500)
		return
	}
	a.sending.Add(1)
	defer a.sending.Add(-1)
	ext := strings.ToLower(filepath.Ext(p))
	w.Header().Set("Content-Type", map[string]string{".mp4": "video/mp4", ".m4a": "audio/mp4", ".mp3": "audio/mpeg", ".wav": "audio/wav"}[ext])
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filepath.Base(p)}))
	http.ServeContent(w, r, "", fi.ModTime(), f)
}
